// Package goldprice reads the headquarters-distributed benchmark gold price
// and exposes helpers to compute effective per-gram prices and mutation rates.
package goldprice

import (
	"encoding/json"
	"fmt"
	"os"
)

// Price is the daily benchmark gold price distributed by headquarters.
type Price struct {
	Date             string  `json:"date"`
	BenchmarkPerGram float64 `json:"benchmark_per_gram"`
	PreviousPerGram  float64 `json:"previous_per_gram"`
}

// Load reads a benchmark price JSON file.
func Load(path string) (*Price, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read gold price %q: %w", path, err)
	}
	var p Price
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("parse gold price %q: %w", path, err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Validate checks the price record is well-formed.
func (p *Price) Validate() error {
	if p.Date == "" {
		return fmt.Errorf("gold price: date must be set")
	}
	if p.BenchmarkPerGram <= 0 {
		return fmt.Errorf("gold price: benchmark_per_gram must be > 0, got %v", p.BenchmarkPerGram)
	}
	if p.PreviousPerGram < 0 {
		return fmt.Errorf("gold price: previous_per_gram must be >= 0, got %v", p.PreviousPerGram)
	}
	return nil
}

// MutationRate returns the day-over-day change ratio
// (benchmark-previous)/previous. When there is no previous price it
// returns 0 (no mutation baseline).
func (p *Price) MutationRate() float64 {
	if p.PreviousPerGram <= 0 {
		return 0
	}
	return (p.BenchmarkPerGram - p.PreviousPerGram) / p.PreviousPerGram
}

// EffectivePerGram returns the per-gram value for an item of the given purity
// factor: benchmark * factor. A factor of 1 (fine gold) reproduces the
// benchmark directly.
func (p *Price) EffectivePerGram(purityFactor float64) float64 {
	return p.BenchmarkPerGram * purityFactor
}
