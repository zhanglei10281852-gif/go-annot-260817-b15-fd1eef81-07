package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"sync"
	"time"

	"goldrecon/internal/alert"
	"goldrecon/internal/audit"
	"goldrecon/internal/config"
	"goldrecon/internal/goldprice"
	"goldrecon/internal/ledger"
	"goldrecon/internal/retry"
	"goldrecon/internal/state"
)

// Mode selects dry-run vs commit behaviour.
type Mode string

const (
	ModeDryRun Mode = "dry-run"
	ModeCommit Mode = "commit"
)

// Summary aggregates run-wide statistics.
type Summary struct {
	Stores                int     `json:"stores"`
	StoresOK              int     `json:"stores_ok"`
	StoresFailed          int     `json:"stores_failed"`
	PriceTagDeviations    int     `json:"price_tag_deviations"`
	InventoryRevaluations int     `json:"inventory_revaluations"`
	TradeInDifferences    int     `json:"trade_in_differences"`
	CriticalAlerts        int     `json:"critical_alerts"`
	WarningAlerts         int     `json:"warning_alerts"`
	PriceMutationRate     float64 `json:"price_mutation_rate"`
	PriceMutationAlert    bool    `json:"price_mutation_alert"`
}

// Report is the full reconciliation output.
type Report struct {
	RunID            string          `json:"run_id"`
	Mode             Mode            `json:"mode"`
	GeneratedAt      time.Time       `json:"generated_at"`
	Benchmark        goldprice.Price `json:"benchmark"`
	GlobalAlerts     []alert.Alert   `json:"global_alerts,omitempty"`
	Stores           []StoreResult   `json:"stores"`
	Summary          Summary         `json:"summary"`
	AlreadyCommitted bool            `json:"already_committed,omitempty"`
}

// Engine orchestrates a full reconciliation run.
type Engine struct {
	cfg   *config.Config
	audit *audit.Logger
	state *state.Manager
}

// NewEngine builds an engine. state may be nil when only dry-run is used.
func NewEngine(cfg *config.Config, lg *audit.Logger, mgr *state.Manager) *Engine {
	return &Engine{cfg: cfg, audit: lg, state: mgr}
}

// ComputeRunID deterministically derives a run id from the config and all
// input file contents so that repeated runs over the same inputs produce the
// same id (idempotency).
func ComputeRunID(cfg *config.Config) (string, error) {
	h := sha256.New()
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal config: %w", err)
	}
	h.Write(cfgBytes)
	if err := hashFile(h, cfg.GoldPriceSource); err != nil {
		return "", err
	}
	files, err := ledger.DiscoverStores(cfg.SalesDir, cfg.InventoryDir)
	if err != nil {
		return "", fmt.Errorf("discover: %w", err)
	}
	for _, sf := range files {
		if sf.SalesPath != "" {
			if err := hashFile(h, sf.SalesPath); err != nil {
				return "", err
			}
		}
		if sf.InventoryPath != "" {
			if err := hashFile(h, sf.InventoryPath); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

func hashFile(h hash.Hash, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("hash %s: %w", path, err)
	}
	h.Write([]byte("\n## " + path + "\n"))
	h.Write(raw)
	return nil
}

// Run executes the full reconciliation. It loads inputs (with retry), runs the
// rules per store concurrently, performs boundary checks, and writes the
// report. In commit mode it is idempotent: a repeated commit for the same
// run id is a no-op.
func (e *Engine) Run(ctx context.Context, mode Mode) (*Report, error) {
	runID, err := ComputeRunID(e.cfg)
	if err != nil {
		return nil, fmt.Errorf("compute run id: %w", err)
	}
	if e.audit != nil {
		_ = e.audit.Log("run", audit.StatusStart, string(mode), map[string]any{"run_id": runID})
	}

	// In commit mode, short-circuit if already committed.
	if mode == ModeCommit && e.state != nil {
		rec, ok, err := e.state.Committed(runID)
		if err != nil {
			return nil, fmt.Errorf("check committed: %w", err)
		}
		if ok {
			if e.audit != nil {
				_ = e.audit.Log("commit", audit.StatusSuccess, "already committed", map[string]any{"run_id": runID, "report_path": rec.ReportPath})
			}
			return &Report{RunID: runID, Mode: mode, AlreadyCommitted: true, GeneratedAt: time.Now().UTC()}, nil
		}
	}

	// Load benchmark price with retry.
	var price *goldprice.Price
	if err := e.withRetry(ctx, "load_price", func(ctx context.Context) error {
		p, err := goldprice.Load(e.cfg.GoldPriceSource)
		if err != nil {
			return err
		}
		price = p
		return nil
	}); err != nil {
		return nil, fmt.Errorf("load price: %w", err)
	}

	// Boundary: gold price mutation.
	var globalAlerts []alert.Alert
	if priceAlert := e.checkPriceMutation(price); priceAlert.Code != "" {
		globalAlerts = append(globalAlerts, priceAlert)
	}

	// Discover stores.
	files, err := ledger.DiscoverStores(e.cfg.SalesDir, e.cfg.InventoryDir)
	if err != nil {
		return nil, fmt.Errorf("discover stores: %w", err)
	}

	// Reconcile each store concurrently.
	results := make([]StoreResult, len(files))
	limiter := make(chan struct{}, e.cfg.Concurrency)
	var wg sync.WaitGroup
	var firstCtxErr error
	var errMu sync.Mutex
	for i, sf := range files {
		wg.Add(1)
		go func(idx int, sf ledger.StoreFile) {
			defer wg.Done()
			select {
			case limiter <- struct{}{}:
				defer func() { <-limiter }()
			case <-ctx.Done():
				errMu.Lock()
				if firstCtxErr == nil {
					firstCtxErr = ctx.Err()
				}
				errMu.Unlock()
				return
			}
			results[idx] = e.reconcileStore(ctx, sf, price)
		}(i, sf)
	}
	wg.Wait()
	if firstCtxErr != nil {
		return nil, fmt.Errorf("reconcile cancelled: %w", firstCtxErr)
	}

	genAt, _ := time.Parse("2006-01-02", price.Date)
	report := &Report{
		RunID:        runID,
		Mode:         mode,
		GeneratedAt:  genAt,
		Benchmark:    *price,
		GlobalAlerts: globalAlerts,
		Stores:       results,
	}
	report.Summary = e.summarize(results, price, globalAlerts)

	reportPath := filepath.Join(e.cfg.OutputDir, fmt.Sprintf("report-%s.json", runID))
	if err := e.writeReport(report, reportPath); err != nil {
		return nil, fmt.Errorf("write report: %w", err)
	}
	if e.audit != nil {
		_ = e.audit.Log("write_report", audit.StatusSuccess, reportPath, map[string]any{"run_id": runID})
	}

	if mode == ModeCommit {
		if e.state == nil {
			return nil, fmt.Errorf("commit requested but state manager is nil")
		}
		rec, created, err := e.state.Commit(runID, reportPath, string(mode))
		if err != nil {
			return nil, fmt.Errorf("commit: %w", err)
		}
		if e.audit != nil {
			msg := "committed"
			if !created {
				msg = "already committed"
			}
			_ = e.audit.Log("commit", audit.StatusSuccess, msg, map[string]any{"run_id": runID, "report_path": rec.ReportPath})
		}
		report.AlreadyCommitted = !created
	}

	if e.audit != nil {
		_ = e.audit.Log("run", audit.StatusSuccess, "done", map[string]any{"run_id": runID, "critical_alerts": report.Summary.CriticalAlerts})
	}
	return report, nil
}

// reconcileStore loads a store's sales/inventory (with retry) and applies the
// rules. Missing files yield critical alerts but do not abort the whole run.
func (e *Engine) reconcileStore(ctx context.Context, sf ledger.StoreFile, price *goldprice.Price) StoreResult {
	res := StoreResult{StoreID: sf.StoreID, Status: "ok"}
	alerts := &alert.Set{}
	rule := NewRuleEngine(e.cfg, price)

	var sales *ledger.Sales
	var inv *ledger.Inventory
	var loadErrs []string

	if sf.SalesPath == "" {
		alerts.Add(alert.New("MISSING_SALES_FILE", alert.Critical, sf.StoreID,
			"no sales流水 file for store", nil))
	} else if err := e.withRetry(ctx, "load_sales", func(ctx context.Context) error {
		s, err := ledger.LoadSales(sf.SalesPath)
		if err != nil {
			return err
		}
		sales = s
		return nil
	}); err != nil {
		loadErrs = append(loadErrs, err.Error())
		alerts.Add(alert.New("SALES_LOAD_FAILED", alert.Critical, sf.StoreID,
			"failed to load sales流水", map[string]any{"error": err.Error()}))
	}

	if sf.InventoryPath == "" {
		alerts.Add(alert.New("MISSING_LEDGER_FILE", alert.Critical, sf.StoreID,
			"no inventory台账 file for store", nil))
	} else if err := e.withRetry(ctx, "load_inventory", func(ctx context.Context) error {
		iv, err := ledger.LoadInventory(sf.InventoryPath)
		if err != nil {
			return err
		}
		inv = iv
		return nil
	}); err != nil {
		loadErrs = append(loadErrs, err.Error())
		alerts.Add(alert.New("INVENTORY_LOAD_FAILED", alert.Critical, sf.StoreID,
			"failed to load inventory台账", map[string]any{"error": err.Error()}))
	}

	if sales != nil {
		res.PriceTagDeviations = rule.reconcilePriceTags(sf.StoreID, sales, alerts)
		res.TradeInDifferences = rule.reconcileTradeIns(sf.StoreID, sales, alerts)
		if inv != nil {
			alerts.Add(missingLedgerSKUs(sf.StoreID, sales, inv)...)
		}
	}
	if inv != nil {
		res.InventoryRevaluations = rule.revalueInventory(sf.StoreID, inv, alerts)
	}

	res.Alerts = alerts.Items()
	if len(loadErrs) > 0 {
		res.Status = "degraded"
		res.Error = joinErrs(loadErrs)
	} else if alerts.HasCritical() {
		res.Status = "degraded"
	}
	if e.audit != nil {
		_ = e.audit.Log("reconcile_store", audit.StatusSuccess, sf.StoreID, map[string]any{
			"deviations":     len(res.PriceTagDeviations),
			"revaluations":   len(res.InventoryRevaluations),
			"trade_in_diffs": len(res.TradeInDifferences),
			"alerts":         len(res.Alerts),
			"status":         res.Status,
		})
	}
	return res
}

// checkPriceMutation raises a critical alert when the day-over-day gold price
// change exceeds the configured threshold.
func (e *Engine) checkPriceMutation(price *goldprice.Price) alert.Alert {
	mut := price.MutationRate()
	if abs(mut) > e.cfg.PriceMutationThreshold {
		a := alert.New("PRICE_MUTATION", alert.Critical, "",
			fmt.Sprintf("gold price mutation %g exceeds threshold %g", mut, e.cfg.PriceMutationThreshold),
			map[string]any{"mutation": mut, "threshold": e.cfg.PriceMutationThreshold})
		if e.audit != nil {
			_ = e.audit.Log("boundary", audit.StatusFailed, a.Message, map[string]any{"code": a.Code})
		}
		return a
	}
	return alert.Alert{}
}

func (e *Engine) summarize(results []StoreResult, price *goldprice.Price, globalAlerts []alert.Alert) Summary {
	s := Summary{Stores: len(results)}
	for _, r := range results {
		if r.Status == "ok" {
			s.StoresOK++
		} else {
			s.StoresFailed++
		}
		s.PriceTagDeviations += len(r.PriceTagDeviations)
		s.InventoryRevaluations += len(r.InventoryRevaluations)
		s.TradeInDifferences += len(r.TradeInDifferences)
		for _, a := range r.Alerts {
			switch a.Severity {
			case alert.Critical:
				s.CriticalAlerts++
			case alert.Warning:
				s.WarningAlerts++
			}
		}
	}
	s.PriceMutationRate = price.MutationRate()
	for _, a := range globalAlerts {
		if a.Severity == alert.Critical {
			s.CriticalAlerts++
		}
		if a.Severity == alert.Warning {
			s.WarningAlerts++
		}
	}
	if len(globalAlerts) > 0 {
		s.PriceMutationAlert = true
	}
	return s
}

// withRetry wraps retry.Do using the config's retry settings and logs each retry.
func (e *Engine) withRetry(ctx context.Context, step string, fn func(context.Context) error) error {
	attempt := 0
	return retry.Do(ctx, e.cfg.RetryMax, time.Duration(e.cfg.RetryBackoffMs)*time.Millisecond, func(ctx context.Context) error {
		attempt++
		err := fn(ctx)
		if err != nil && attempt < e.cfg.RetryMax && e.audit != nil {
			_ = e.audit.Log(step, audit.StatusRetry, err.Error(), map[string]any{"attempt": attempt})
		}
		return err
	})
}

func (e *Engine) writeReport(r *Report, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func joinErrs(errs []string) string {
	out := ""
	for i, msg := range errs {
		if i > 0 {
			out += "; "
		}
		out += msg
	}
	return out
}
