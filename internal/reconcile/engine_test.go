package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"goldrecon/internal/audit"
	"goldrecon/internal/config"
	"goldrecon/internal/goldprice"
	"goldrecon/internal/ledger"
	"goldrecon/internal/state"
)

func newTestConfig(t *testing.T) *config.Config {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{
		GoldPriceSource:        filepath.Join(root, "price.json"),
		SalesDir:               filepath.Join(root, "sales"),
		InventoryDir:           filepath.Join(root, "inventory"),
		OutputDir:              filepath.Join(root, "out"),
		StateDir:               filepath.Join(root, "state"),
		AuditLog:               filepath.Join(root, "audit.log"),
		TaxRate:                0.13,
		PurityFactors:          map[string]float64{"足金999": 0.999},
		TradeInDiscount:        0.02,
		PriceTagTolerance:      5.0,
		PriceMutationThreshold: 0.03,
		RetryMax:               3,
		RetryBackoffMs:         1,
		DryRun:                 true,
		Concurrency:            4,
	}
	for _, d := range []string{cfg.SalesDir, cfg.InventoryDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func byStore(rep *Report, id string) StoreResult {
	for _, s := range rep.Stores {
		if s.StoreID == id {
			return s
		}
	}
	return StoreResult{}
}

// writeHappyPath lays down two clean stores with known deviations.
func writeHappyPath(t *testing.T, cfg *config.Config) {
	t.Helper()
	writeJSON(t, cfg.GoldPriceSource, goldprice.Price{Date: "2026-08-17", BenchmarkPerGram: 750, PreviousPerGram: 745})
	writeJSON(t, filepath.Join(cfg.SalesDir, "store-001.json"), ledger.Sales{
		StoreID: "store-001", Date: "2026-08-16",
		Transactions: []ledger.Sale{
			{ID: "S1", ItemSKU: "necklace", Purity: "足金999", WeightGram: 10, SalePrice: 7600, TagPricePerGram: 760},
			{ID: "S2", ItemSKU: "ring", Purity: "足金999", WeightGram: 5, SalePrice: 3800, TagPricePerGram: 749.25, TradeIn: &ledger.TradeIn{OldWeightGram: 3, ConversionPricePerGram: 720}},
		},
	})
	writeJSON(t, filepath.Join(cfg.InventoryDir, "store-001.json"), ledger.Inventory{
		StoreID: "store-001", Date: "2026-08-16",
		Items: []ledger.Item{
			{SKU: "necklace", Purity: "足金999", WeightGram: 50, BookValue: 37000},
			{SKU: "ring", Purity: "足金999", WeightGram: 20, BookValue: 15000},
		},
	})
	writeJSON(t, filepath.Join(cfg.SalesDir, "store-002.json"), ledger.Sales{
		StoreID: "store-002", Date: "2026-08-16",
		Transactions: []ledger.Sale{
			{ID: "S3", ItemSKU: "bar", Purity: "足金999", WeightGram: 8, SalePrice: 5994, TagPricePerGram: 749.25},
		},
	})
	writeJSON(t, filepath.Join(cfg.InventoryDir, "store-002.json"), ledger.Inventory{
		StoreID: "store-002", Date: "2026-08-16",
		Items: []ledger.Item{
			{SKU: "bar", Purity: "足金999", WeightGram: 100, BookValue: 74925},
		},
	})
}

func TestDryRunHappyPath(t *testing.T) {
	cfg := newTestConfig(t)
	writeHappyPath(t, cfg)
	mgr, err := state.New(cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(cfg, nil, mgr)
	rep, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if rep.Mode != ModeDryRun {
		t.Fatalf("mode = %s", rep.Mode)
	}
	s := rep.Summary
	if s.Stores != 2 || s.StoresOK != 2 || s.StoresFailed != 0 {
		t.Fatalf("store summary = %+v", s)
	}
	if s.PriceTagDeviations != 1 {
		t.Fatalf("price tag deviations = %d", s.PriceTagDeviations)
	}
	if s.InventoryRevaluations != 3 {
		t.Fatalf("inventory revaluations = %d", s.InventoryRevaluations)
	}
	if s.TradeInDifferences != 1 {
		t.Fatalf("trade in differences = %d", s.TradeInDifferences)
	}
	if s.CriticalAlerts != 0 || s.WarningAlerts != 0 {
		t.Fatalf("alerts = %+v", s)
	}
	if s.PriceMutationAlert {
		t.Fatal("did not expect price mutation alert")
	}

	// Spot-check the deviation and trade-in math.
	s1 := byStore(rep, "store-001")
	if len(s1.PriceTagDeviations) != 1 || !approx(s1.PriceTagDeviations[0].Deviation, 10.75) {
		t.Fatalf("deviation = %+v", s1.PriceTagDeviations)
	}
	if len(s1.TradeInDifferences) != 1 || !approx(s1.TradeInDifferences[0].TotalDifference, -42.795) {
		t.Fatalf("trade in = %+v", s1.TradeInDifferences)
	}
	// necklace revaluation delta = 50*749.25 - 37000 = 462.5
	var necklace InventoryRevaluation
	for _, r := range s1.InventoryRevaluations {
		if r.SKU == "necklace" {
			necklace = r
		}
	}
	if !approx(necklace.Delta, 462.5) {
		t.Fatalf("necklace delta = %v", necklace.Delta)
	}

	// report file written
	path := filepath.Join(cfg.OutputDir, "report-"+rep.RunID+".json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("report not written: %v", err)
	}
}

func TestDryRunIsIdempotent(t *testing.T) {
	cfg := newTestConfig(t)
	writeHappyPath(t, cfg)
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep1, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run1: %v", err)
	}
	rep2, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run2: %v", err)
	}
	if rep1.RunID != rep2.RunID {
		t.Fatalf("run ids differ: %s vs %s", rep1.RunID, rep2.RunID)
	}
	if !reflect.DeepEqual(*rep1, *rep2) {
		t.Fatalf("dry-run not idempotent:\n%+v\n%+v", *rep1, *rep2)
	}
}

func TestCommitIsIdempotent(t *testing.T) {
	cfg := newTestConfig(t)
	writeHappyPath(t, cfg)
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep1, err := eng.Run(context.Background(), ModeCommit)
	if err != nil {
		t.Fatalf("commit1: %v", err)
	}
	if rep1.AlreadyCommitted {
		t.Fatal("first commit should not be already-committed")
	}
	rep2, err := eng.Run(context.Background(), ModeCommit)
	if err != nil {
		t.Fatalf("commit2: %v", err)
	}
	if !rep2.AlreadyCommitted {
		t.Fatal("second commit should be a no-op (already committed)")
	}
	if rep1.RunID != rep2.RunID {
		t.Fatal("run ids differ across commits")
	}
}

func TestPriceMutationAlert(t *testing.T) {
	cfg := newTestConfig(t)
	writeJSON(t, cfg.GoldPriceSource, goldprice.Price{Date: "2026-08-17", BenchmarkPerGram: 800, PreviousPerGram: 750})
	writeJSON(t, filepath.Join(cfg.SalesDir, "store-001.json"), ledger.Sales{StoreID: "store-001", Transactions: []ledger.Sale{}})
	writeJSON(t, filepath.Join(cfg.InventoryDir, "store-001.json"), ledger.Inventory{StoreID: "store-001", Items: []ledger.Item{}})
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !rep.Summary.PriceMutationAlert {
		t.Fatal("expected price mutation alert")
	}
	if rep.Summary.CriticalAlerts < 1 {
		t.Fatalf("expected >=1 critical alert, got %d", rep.Summary.CriticalAlerts)
	}
	found := false
	for _, a := range rep.GlobalAlerts {
		if a.Code == "PRICE_MUTATION" {
			found = true
		}
	}
	if !found {
		t.Fatal("PRICE_MUTATION alert not in global alerts")
	}
}

func TestNegativeInventoryAlert(t *testing.T) {
	cfg := newTestConfig(t)
	writeJSON(t, cfg.GoldPriceSource, goldprice.Price{Date: "2026-08-17", BenchmarkPerGram: 750, PreviousPerGram: 745})
	writeJSON(t, filepath.Join(cfg.SalesDir, "store-001.json"), ledger.Sales{StoreID: "store-001", Transactions: []ledger.Sale{}})
	writeJSON(t, filepath.Join(cfg.InventoryDir, "store-001.json"), ledger.Inventory{
		StoreID: "store-001",
		Items: []ledger.Item{
			{SKU: "bad", Purity: "足金999", WeightGram: -5, BookValue: 100},
			{SKU: "good", Purity: "足金999", WeightGram: 10, BookValue: 7400},
		},
	})
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	s1 := byStore(rep, "store-001")
	if s1.Status != "degraded" {
		t.Fatalf("expected degraded store, got %s", s1.Status)
	}
	var negAlert bool
	for _, a := range s1.Alerts {
		if a.Code == "NEG_INVENTORY" {
			negAlert = true
		}
	}
	if !negAlert {
		t.Fatal("expected NEG_INVENTORY alert")
	}
	// the negative line must be excluded from revaluation
	if len(s1.InventoryRevaluations) != 1 {
		t.Fatalf("expected 1 revaluation, got %d", len(s1.InventoryRevaluations))
	}
}

func TestMissingLedgerFilePartialFailure(t *testing.T) {
	cfg := newTestConfig(t)
	writeHappyPath(t, cfg)
	// remove store-002 inventory file to simulate a missing台账
	if err := os.Remove(filepath.Join(cfg.InventoryDir, "store-002.json")); err != nil {
		t.Fatal(err)
	}
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run should complete despite partial failure: %v", err)
	}
	s1 := byStore(rep, "store-001")
	if s1.Status != "ok" {
		t.Fatalf("store-001 should be ok, got %s", s1.Status)
	}
	s2 := byStore(rep, "store-002")
	if s2.Status != "degraded" {
		t.Fatalf("store-002 should be degraded, got %s", s2.Status)
	}
	var missing bool
	for _, a := range s2.Alerts {
		if a.Code == "MISSING_LEDGER_FILE" {
			missing = true
		}
	}
	if !missing {
		t.Fatal("expected MISSING_LEDGER_FILE alert for store-002")
	}
	if rep.Summary.StoresOK != 1 || rep.Summary.StoresFailed != 1 {
		t.Fatalf("partial summary = %+v", rep.Summary)
	}
}

func TestMalformedSalesFileRecoveredToAlert(t *testing.T) {
	cfg := newTestConfig(t)
	writeJSON(t, cfg.GoldPriceSource, goldprice.Price{Date: "2026-08-17", BenchmarkPerGram: 750, PreviousPerGram: 745})
	// store-001: clean inventory, malformed sales
	if err := os.WriteFile(filepath.Join(cfg.SalesDir, "store-001.json"), []byte(`{not valid json`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(cfg.InventoryDir, "store-001.json"), ledger.Inventory{StoreID: "store-001", Items: []ledger.Item{}})
	// store-002: clean, to prove the run continues after a failed store
	writeJSON(t, filepath.Join(cfg.SalesDir, "store-002.json"), ledger.Sales{StoreID: "store-002", Transactions: []ledger.Sale{}})
	writeJSON(t, filepath.Join(cfg.InventoryDir, "store-002.json"), ledger.Inventory{StoreID: "store-002", Items: []ledger.Item{}})
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run should not abort on a malformed store: %v", err)
	}
	s1 := byStore(rep, "store-001")
	if s1.Status != "degraded" {
		t.Fatalf("store-001 should be degraded, got %s", s1.Status)
	}
	var loadFailed bool
	for _, a := range s1.Alerts {
		if a.Code == "SALES_LOAD_FAILED" {
			loadFailed = true
		}
	}
	if !loadFailed {
		t.Fatal("expected SALES_LOAD_FAILED alert")
	}
	s2 := byStore(rep, "store-002")
	if s2.Status != "ok" {
		t.Fatalf("store-002 should still be ok, got %s", s2.Status)
	}
}

func TestRunCancelled(t *testing.T) {
	cfg := newTestConfig(t)
	writeHappyPath(t, cfg)
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := eng.Run(ctx, ModeDryRun)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestConcurrentStoresAllProcessed(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Concurrency = 2
	writeJSON(t, cfg.GoldPriceSource, goldprice.Price{Date: "2026-08-17", BenchmarkPerGram: 750, PreviousPerGram: 745})
	for i := 0; i < 5; i++ {
		id := "store-00" + string(rune('1'+i))
		writeJSON(t, filepath.Join(cfg.SalesDir, id+".json"), ledger.Sales{StoreID: id, Transactions: []ledger.Sale{}})
		writeJSON(t, filepath.Join(cfg.InventoryDir, id+".json"), ledger.Inventory{StoreID: id, Items: []ledger.Item{}})
	}
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, nil, mgr)
	rep, err := eng.Run(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if rep.Summary.Stores != 5 {
		t.Fatalf("expected 5 stores, got %d", rep.Summary.Stores)
	}
	if rep.Summary.StoresOK != 5 || rep.Summary.StoresFailed != 0 {
		t.Fatalf("expected all ok, got %+v", rep.Summary)
	}
}

func TestEngineWritesAuditLog(t *testing.T) {
	cfg := newTestConfig(t)
	writeHappyPath(t, cfg)
	runID, err := ComputeRunID(cfg)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := audit.New(cfg.AuditLog, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	mgr, _ := state.New(cfg.StateDir)
	eng := NewEngine(cfg, lg, mgr)
	if _, err := eng.Run(context.Background(), ModeDryRun); err != nil {
		t.Fatalf("run: %v", err)
	}
	data, err := os.ReadFile(cfg.AuditLog)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("audit log empty")
	}
	// every run emits a "run" start and a "run" success line
	auditLines := 0
	for _, line := range splitLines(string(data)) {
		if contains(line, "\"step\":\"run\"") {
			auditLines++
		}
	}
	if auditLines < 2 {
		t.Fatalf("expected at least 2 run audit lines, got %d", auditLines)
	}
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
