package model

// Tipe mutasi stok sesuai CHECK constraint di specs/schema.sql.
const (
	MutationPurchase         = "PURCHASE"
	MutationSale             = "SALE"
	MutationOpnameAdjustment = "OPNAME_ADJUSTMENT"
)

// StockMutation adalah satu baris buku besar mutasi stok (immutable ledger).
// Setiap baris selalu memenuhi stock_before + qty_change == stock_after.
type StockMutation struct {
	ID           string `json:"id"`
	ProductID    string `json:"product_id"`
	MutationType string `json:"mutation_type"`
	ReferenceID  string `json:"reference_id"`
	QtyChange    int64  `json:"qty_change"`
	StockBefore  int64  `json:"stock_before"`
	StockAfter   int64  `json:"stock_after"`
	Note         string `json:"note"`
	CreatedAt    string `json:"created_at,omitempty"`
}

// PurchaseInput adalah payload POST /api/stock/purchase.
type PurchaseInput struct {
	ProductID           string `json:"product_id"`
	UnitName            string `json:"unit_name"`
	Qty                 int64  `json:"qty"`
	NewCostPricePerBase int64  `json:"new_cost_price_per_base"`
	Note                string `json:"note"`
}

// PurchaseResult adalah response POST /api/stock/purchase.
type PurchaseResult struct {
	ProductID    string `json:"product_id"`
	BaseQtyAdded int64  `json:"base_qty_added"`
	StockBefore  int64  `json:"stock_before"`
	StockAfter   int64  `json:"stock_after"`
}

// OpnameInput adalah payload POST /api/stock/opname.
type OpnameInput struct {
	ProductID       string `json:"product_id"`
	PhysicalBaseQty int64  `json:"physical_base_qty"`
	Note            string `json:"note"`
}

// OpnameResult adalah response POST /api/stock/opname.
type OpnameResult struct {
	ProductID        string `json:"product_id"`
	StockBefore      int64  `json:"stock_before"`
	StockAfter       int64  `json:"stock_after"`
	DiscrepancyQty   int64  `json:"discrepancy_qty"`
	DiscrepancyValue int64  `json:"discrepancy_value"`
}
