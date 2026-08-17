// Package reconcile implements the core reconciliation: price-tag deviation
// checks, inventory revaluation,以旧换新 price-difference detection, and the
// orchestration engine that ties everything together with retries, partial
// failure handling and an audit trail.
package reconcile

import (
	"fmt"

	"goldrecon/internal/alert"
	"goldrecon/internal/config"
	"goldrecon/internal/goldprice"
	"goldrecon/internal/ledger"
)

// PriceTagDeviation records a single售价签 that drifted beyond tolerance.
type PriceTagDeviation struct {
	StoreID         string  `json:"store_id"`
	SaleID          string  `json:"sale_id"`
	SKU             string  `json:"sku"`
	Purity          string  `json:"purity"`
	TagPricePerGram float64 `json:"tag_price_per_gram"`
	ExpectedPerGram float64 `json:"expected_per_gram"`
	Deviation       float64 `json:"deviation"`
}

// InventoryRevaluation records the revalued book value of an inventory line.
type InventoryRevaluation struct {
	StoreID    string  `json:"store_id"`
	SKU        string  `json:"sku"`
	Purity     string  `json:"purity"`
	WeightGram float64 `json:"weight_gram"`
	BookValue  float64 `json:"book_value"`
	NewValue   float64 `json:"new_value"`
	Delta      float64 `json:"delta"`
}

// TradeInDifference records a以旧换新 order where the折算价 differs from the
// day's effective牌价.
type TradeInDifference struct {
	StoreID                string  `json:"store_id"`
	SaleID                 string  `json:"sale_id"`
	OldWeightGram          float64 `json:"old_weight_gram"`
	ConversionPricePerGram float64 `json:"conversion_price_per_gram"`
	BenchmarkPerGram       float64 `json:"benchmark_per_gram"`
	DifferencePerGram      float64 `json:"difference_per_gram"`
	TotalDifference        float64 `json:"total_difference"`
}

// StoreResult holds the reconciliation output for one store.
type StoreResult struct {
	StoreID               string                 `json:"store_id"`
	Status                string                 `json:"status"`
	Error                 string                 `json:"error,omitempty"`
	PriceTagDeviations    []PriceTagDeviation    `json:"price_tag_deviations,omitempty"`
	InventoryRevaluations []InventoryRevaluation `json:"inventory_revaluations,omitempty"`
	TradeInDifferences    []TradeInDifference    `json:"trade_in_differences,omitempty"`
	Alerts                []alert.Alert          `json:"alerts,omitempty"`
}

// RuleEngine applies the three reconciliation rules using config + price.
type RuleEngine struct {
	cfg   *config.Config
	price *goldprice.Price
}

// NewRuleEngine builds a rule engine.
func NewRuleEngine(cfg *config.Config, price *goldprice.Price) *RuleEngine {
	return &RuleEngine{cfg: cfg, price: price}
}

// reconcilePriceTags compares each sale's tag price/gram against the expected
// price (benchmark * purity factor) and returns deviations beyond tolerance.
func (r *RuleEngine) reconcilePriceTags(storeID string, sales *ledger.Sales, alerts *alert.Set) []PriceTagDeviation {
	var out []PriceTagDeviation
	for _, tx := range sales.Transactions {
		factor, ok := r.cfg.PurityFactor(tx.Purity)
		if !ok {
			alerts.Add(alert.New("UNKNOWN_PURITY", alert.Warning, storeID,
				fmt.Sprintf("sale %s uses unknown purity %q", tx.ID, tx.Purity),
				map[string]any{"sale_id": tx.ID, "purity": tx.Purity}))
			continue
		}
		expected := r.price.EffectivePerGram(factor)
		dev := tx.TagPricePerGram - expected
		if abs(dev) > r.cfg.PriceTagTolerance {
			out = append(out, PriceTagDeviation{
				StoreID:         storeID,
				SaleID:          tx.ID,
				SKU:             tx.ItemSKU,
				Purity:          tx.Purity,
				TagPricePerGram: tx.TagPricePerGram,
				ExpectedPerGram: expected,
				Deviation:       dev,
			})
		}
	}
	return out
}

// revalueInventory recomputes each inventory line's value at the day's price
// and flags negative weights and missing purity factors.
func (r *RuleEngine) revalueInventory(storeID string, inv *ledger.Inventory, alerts *alert.Set) []InventoryRevaluation {
	var out []InventoryRevaluation
	for _, it := range inv.Items {
		if it.WeightGram < 0 {
			alerts.Add(alert.New("NEG_INVENTORY", alert.Critical, storeID,
				fmt.Sprintf("SKU %s has negative weight %g", it.SKU, it.WeightGram),
				map[string]any{"sku": it.SKU, "weight": it.WeightGram}))
			continue
		}
		if it.BookValue < 0 {
			alerts.Add(alert.New("NEG_BOOKVALUE", alert.Critical, storeID,
				fmt.Sprintf("SKU %s has negative book value %g", it.SKU, it.BookValue),
				map[string]any{"sku": it.SKU, "book_value": it.BookValue}))
			continue
		}
		factor, ok := r.cfg.PurityFactor(it.Purity)
		if !ok {
			alerts.Add(alert.New("UNKNOWN_PURITY", alert.Warning, storeID,
				fmt.Sprintf("inventory SKU %s uses unknown purity %q", it.SKU, it.Purity),
				map[string]any{"sku": it.SKU, "purity": it.Purity}))
			continue
		}
		newValue := it.WeightGram * r.price.EffectivePerGram(factor)
		out = append(out, InventoryRevaluation{
			StoreID:    storeID,
			SKU:        it.SKU,
			Purity:     it.Purity,
			WeightGram: it.WeightGram,
			BookValue:  it.BookValue,
			NewValue:   newValue,
			Delta:      newValue - it.BookValue,
		})
	}
	return out
}

// reconcileTradeIns detects以旧换新 orders whose折算价 differs from the day's
// effective benchmark for the purity, scaled by the trade-in discount.
func (r *RuleEngine) reconcileTradeIns(storeID string, sales *ledger.Sales, alerts *alert.Set) []TradeInDifference {
	var out []TradeInDifference
	for _, tx := range sales.Transactions {
		if tx.TradeIn == nil {
			continue
		}
		factor, ok := r.cfg.PurityFactor(tx.Purity)
		if !ok {
			// already flagged in price-tag pass; skip here
			continue
		}
		// The expected折算价 for旧金 of the same purity is benchmark*factor,
		// reduced by the configured trade-in discount (旧金回收折让).
		benchmark := r.price.EffectivePerGram(factor) * (1 - r.cfg.TradeInDiscount)
		diffPerGram := tx.TradeIn.ConversionPricePerGram - benchmark
		out = append(out, TradeInDifference{
			StoreID:                storeID,
			SaleID:                 tx.ID,
			OldWeightGram:          tx.TradeIn.OldWeightGram,
			ConversionPricePerGram: tx.TradeIn.ConversionPricePerGram,
			BenchmarkPerGram:       benchmark,
			DifferencePerGram:      diffPerGram,
			TotalDifference:        diffPerGram * tx.TradeIn.OldWeightGram,
		})
	}
	return out
}

// missingLedgerSKUs returns sale SKUs that have no corresponding inventory
// line, signalling a台账缺行.
func missingLedgerSKUs(storeID string, sales *ledger.Sales, inv *ledger.Inventory) []alert.Alert {
	if inv == nil {
		return nil
	}
	known := map[string]struct{}{}
	for _, it := range inv.Items {
		known[it.SKU] = struct{}{}
	}
	var alerts []alert.Alert
	seen := map[string]struct{}{}
	for _, tx := range sales.Transactions {
		if _, dup := seen[tx.ItemSKU]; dup {
			continue
		}
		seen[tx.ItemSKU] = struct{}{}
		if _, ok := known[tx.ItemSKU]; !ok {
			alerts = append(alerts, alert.New("MISSING_LEDGER_ROW", alert.Warning, storeID,
				fmt.Sprintf("sale SKU %q not found in inventory台账", tx.ItemSKU),
				map[string]any{"sku": tx.ItemSKU, "sale_id": tx.ID}))
		}
	}
	return alerts
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
