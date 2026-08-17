package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndValidate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	minimal := `{"gold_price_source":"p.json","sales_dir":"s","inventory_dir":"i","output_dir":"o","state_dir":"st","audit_log":"a.log"}`
	if err := os.WriteFile(cfgPath, []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !c.DryRun {
		t.Fatal("expected dry_run default true")
	}
	if c.TaxRate != 0.13 {
		t.Fatalf("tax rate default = %v", c.TaxRate)
	}
	if c.Concurrency != 4 {
		t.Fatalf("concurrency default = %v", c.Concurrency)
	}
	if f, ok := c.PurityFactor("足金999"); !ok || f != 0.999 {
		t.Fatalf("purity factor lookup = %v ok=%v", f, ok)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	bad := `{"tax_rate":2}`
	if err := os.WriteFile(cfgPath, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(cfgPath)
	if err == nil {
		t.Fatal("expected validation error")
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err == nil {
		t.Fatal("expected error for missing config")
	}
}
