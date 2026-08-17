package ledger

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSales(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "store-001.json")
	data := `{"store_id":"store-001","date":"2026-08-16","transactions":[{"id":"S1","item_sku":"necklace","purity":"足金999","weight_gram":10,"sale_price":7600,"tag_price_per_gram":755}]}`
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSales(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if s.StoreID != "store-001" || len(s.Transactions) != 1 {
		t.Fatalf("unexpected sales: %+v", s)
	}
}

func TestLoadInventoryRejectsEmptyStore(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.json")
	if err := os.WriteFile(p, []byte(`{"store_id":"","date":"d","items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadInventory(p); err == nil {
		t.Fatal("expected error for empty store_id")
	}
}

func TestDiscoverStoresUnion(t *testing.T) {
	salesDir := t.TempDir()
	invDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(salesDir, "store-001.json"), []byte(`{"store_id":"store-001"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(salesDir, "store-002.json"), []byte(`{"store_id":"store-002"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invDir, "store-001.json"), []byte(`{"store_id":"store-001"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := DiscoverStores(salesDir, invDir)
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 stores, got %d", len(files))
	}
	byID := map[string]StoreFile{}
	for _, f := range files {
		byID[f.StoreID] = f
	}
	if byID["store-002"].InventoryPath != "" {
		t.Fatalf("expected empty inventory path for store-002, got %q", byID["store-002"].InventoryPath)
	}
	// results are sorted
	if files[0].StoreID != "store-001" {
		t.Fatalf("expected sorted order, got %q first", files[0].StoreID)
	}
}
