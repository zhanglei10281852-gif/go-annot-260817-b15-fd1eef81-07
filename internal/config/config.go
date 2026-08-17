// Package config loads and validates the reconciliation tool configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Config is the full runtime configuration for a reconciliation run.
type Config struct {
	GoldPriceSource        string             `json:"gold_price_source"`
	SalesDir               string             `json:"sales_dir"`
	InventoryDir           string             `json:"inventory_dir"`
	OutputDir              string             `json:"output_dir"`
	StateDir               string             `json:"state_dir"`
	AuditLog               string             `json:"audit_log"`
	TaxRate                float64            `json:"tax_rate"`
	PurityFactors          map[string]float64 `json:"purity_factors"`
	TradeInDiscount        float64            `json:"trade_in_discount"`
	PriceTagTolerance      float64            `json:"price_tag_tolerance"`
	PriceMutationThreshold float64            `json:"price_mutation_threshold"`
	RetryMax               int                `json:"retry_max"`
	RetryBackoffMs         int                `json:"retry_backoff_ms"`
	DryRun                 bool               `json:"dry_run"`
	Concurrency            int                `json:"concurrency"`
}

// Load reads a JSON config from path, applies defaults and validates it.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	c := defaults()
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// defaults returns a Config seeded with sensible defaults; any field present
// in the JSON file overrides these.
func defaults() Config {
	return Config{
		TaxRate:                0.13,
		TradeInDiscount:        0.02,
		PriceTagTolerance:      5.0,
		PriceMutationThreshold: 0.03,
		RetryMax:               3,
		RetryBackoffMs:         100,
		DryRun:                 true,
		Concurrency:            4,
		PurityFactors: map[string]float64{
			"足金999.9": 0.9999,
			"足金999":   0.999,
			"18K":     0.75,
		},
	}
}

// PurityFactor resolves the purity factor for a given purity label,
// returning (factor, ok). Unknown purities yield ok=false.
func (c *Config) PurityFactor(purity string) (float64, bool) {
	f, ok := c.PurityFactors[purity]
	return f, ok
}

// Validate ensures the configuration is usable for a reconciliation run.
func (c *Config) Validate() error {
	var errs []error
	if c.GoldPriceSource == "" {
		errs = append(errs, fmt.Errorf("gold_price_source must be set"))
	}
	if c.SalesDir == "" {
		errs = append(errs, fmt.Errorf("sales_dir must be set"))
	}
	if c.InventoryDir == "" {
		errs = append(errs, fmt.Errorf("inventory_dir must be set"))
	}
	if c.OutputDir == "" {
		errs = append(errs, fmt.Errorf("output_dir must be set"))
	}
	if c.StateDir == "" {
		errs = append(errs, fmt.Errorf("state_dir must be set"))
	}
	if c.AuditLog == "" {
		errs = append(errs, fmt.Errorf("audit_log must be set"))
	}
	if c.TaxRate < 0 || c.TaxRate > 1 {
		errs = append(errs, fmt.Errorf("tax_rate must be in [0,1], got %v", c.TaxRate))
	}
	if c.PriceTagTolerance < 0 {
		errs = append(errs, fmt.Errorf("price_tag_tolerance must be >= 0"))
	}
	if c.PriceMutationThreshold < 0 {
		errs = append(errs, fmt.Errorf("price_mutation_threshold must be >= 0"))
	}
	if c.RetryMax < 1 {
		errs = append(errs, fmt.Errorf("retry_max must be >= 1"))
	}
	if c.RetryBackoffMs < 0 {
		errs = append(errs, fmt.Errorf("retry_backoff_ms must be >= 0"))
	}
	if c.Concurrency < 1 {
		errs = append(errs, fmt.Errorf("concurrency must be >= 1"))
	}
	if len(c.PurityFactors) == 0 {
		errs = append(errs, fmt.Errorf("purity_factors must contain at least one entry"))
	}
	for label, factor := range c.PurityFactors {
		if factor <= 0 || factor > 1 {
			errs = append(errs, fmt.Errorf("purity_factors[%q] must be in (0,1], got %v", label, factor))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid config: %w", errors.Join(errs...))
	}
	return nil
}
