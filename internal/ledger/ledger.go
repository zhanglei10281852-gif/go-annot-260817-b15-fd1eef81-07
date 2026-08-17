// Package ledger reads the per-store sales流水 and inventory台账 inputs.
package ledger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TradeIn describes a以旧换新 component attached to a sale.
type TradeIn struct {
	OldWeightGram          float64 `json:"old_weight_gram"`
	ConversionPricePerGram float64 `json:"conversion_price_per_gram"`
}

// Sale is a single sales流水 record.
type Sale struct {
	ID              string   `json:"id"`
	ItemSKU         string   `json:"item_sku"`
	Purity          string   `json:"purity"`
	WeightGram      float64  `json:"weight_gram"`
	SalePrice       float64  `json:"sale_price"`
	TagPricePerGram float64  `json:"tag_price_per_gram"`
	TradeIn         *TradeIn `json:"trade_in,omitempty"`
}

// Sales is the per-store sales流水 set.
type Sales struct {
	StoreID      string `json:"store_id"`
	Date         string `json:"date"`
	Transactions []Sale `json:"transactions"`
}

// Item is a single inventory台账 line.
type Item struct {
	SKU        string  `json:"sku"`
	Purity     string  `json:"purity"`
	WeightGram float64 `json:"weight_gram"`
	BookValue  float64 `json:"book_value"`
}

// Inventory is the per-store inventory台账.
type Inventory struct {
	StoreID string `json:"store_id"`
	Date    string `json:"date"`
	Items   []Item `json:"items"`
}

// LoadSales reads a sales JSON file.
func LoadSales(path string) (*Sales, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read sales %q: %w", path, err)
	}
	var s Sales
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse sales %q: %w", path, err)
	}
	if s.StoreID == "" {
		return nil, fmt.Errorf("sales %q: store_id must be set", path)
	}
	return &s, nil
}

// LoadInventory reads an inventory JSON file.
func LoadInventory(path string) (*Inventory, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read inventory %q: %w", path, err)
	}
	var inv Inventory
	if err := json.Unmarshal(raw, &inv); err != nil {
		return nil, fmt.Errorf("parse inventory %q: %w", path, err)
	}
	if inv.StoreID == "" {
		return nil, fmt.Errorf("inventory %q: store_id must be set", path)
	}
	return &inv, nil
}

// StoreFile pairs a store id with its sales and inventory file paths.
type StoreFile struct {
	StoreID       string
	SalesPath     string
	InventoryPath string
}

// DiscoverStores scans the sales and inventory directories and returns the
// union of store ids found, each paired with the file paths in those
// directories. A store present in one directory but not the other yields an
// empty path for the missing side; callers detect missing台账 via the path
// being "".
func DiscoverStores(salesDir, inventoryDir string) ([]StoreFile, error) {
	salesIDs, err := listStores(salesDir)
	if err != nil {
		return nil, err
	}
	invIDs, err := listStores(inventoryDir)
	if err != nil {
		return nil, err
	}
	ids := map[string]struct{}{}
	for _, id := range salesIDs {
		ids[id] = struct{}{}
	}
	for _, id := range invIDs {
		ids[id] = struct{}{}
	}
	out := make([]StoreFile, 0, len(ids))
	for id := range ids {
		sf := StoreFile{StoreID: id}
		if sp := storePath(salesDir, id); fileExists(sp) {
			sf.SalesPath = sp
		}
		if ip := storePath(inventoryDir, id); fileExists(ip) {
			sf.InventoryPath = ip
		}
		out = append(out, sf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StoreID < out[j].StoreID })
	return out, nil
}

// listStores returns the store ids derived from "<storeid>.json" files in dir.
func listStores(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list stores in %q: %w", dir, err)
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(name, ".json"))
	}
	return ids, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func storePath(dir, id string) string {
	return filepath.Join(dir, id+".json")
}
