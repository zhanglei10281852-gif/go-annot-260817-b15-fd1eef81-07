package goldprice

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPrice(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "price.json")
	data := `{"date":"2026-08-17","benchmark_per_gram":750.0,"previous_per_gram":745.0}`
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	pr, err := Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if pr.BenchmarkPerGram != 750 {
		t.Fatalf("bench = %v", pr.BenchmarkPerGram)
	}
	want := (750.0 - 745.0) / 745.0
	if math.Abs(pr.MutationRate()-want) > 1e-9 {
		t.Fatalf("mutation = %v want %v", pr.MutationRate(), want)
	}
	if got := pr.EffectivePerGram(0.75); math.Abs(got-562.5) > 1e-9 {
		t.Fatalf("effective = %v want 562.5", got)
	}
}

func TestLoadPriceRejectsNonPositive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "price.json")
	data := `{"date":"2026-08-17","benchmark_per_gram":0,"previous_per_gram":745.0}`
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected error for non-positive benchmark")
	}
}

func TestMutationRateNoPrevious(t *testing.T) {
	pr := Price{Date: "d", BenchmarkPerGram: 750, PreviousPerGram: 0}
	if pr.MutationRate() != 0 {
		t.Fatalf("expected 0 mutation, got %v", pr.MutationRate())
	}
}
