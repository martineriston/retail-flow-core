package model

// SaleItemInput adalah satu baris keranjang pada payload POST /api/sales.
type SaleItemInput struct {
	ProductID string `json:"product_id"`
	UnitName  string `json:"unit_name"`
	Qty       int64  `json:"qty"`
}

// CheckoutInput adalah payload POST /api/sales.
type CheckoutInput struct {
	PaidAmount int64           `json:"paid_amount"`
	Items      []SaleItemInput `json:"items"`
}

// CheckoutResult adalah response POST /api/sales.
type CheckoutResult struct {
	SaleID        string `json:"sale_id"`
	InvoiceNumber string `json:"invoice_number"`
	TotalAmount   int64  `json:"total_amount"`
	TotalProfit   int64  `json:"total_profit"`
	PaidAmount    int64  `json:"paid_amount"`
	ChangeAmount  int64  `json:"change_amount"`
}

// SaleItem adalah satu baris detail penjualan (tabel sale_items).
type SaleItem struct {
	ID              string `json:"id"`
	ProductID       string `json:"product_id"`
	UnitName        string `json:"unit_name"`
	QtySold         int64  `json:"qty_sold"`
	BaseQtyDeducted int64  `json:"base_qty_deducted"`
	UnitPrice       int64  `json:"unit_price"`
	Subtotal        int64  `json:"subtotal"`
}

// Sale adalah satu transaksi penjualan (tabel sales) beserta detail itemnya.
type Sale struct {
	ID            string     `json:"id"`
	InvoiceNumber string     `json:"invoice_number"`
	TotalAmount   int64      `json:"total_amount"`
	TotalProfit   int64      `json:"total_profit"`
	PaidAmount    int64      `json:"paid_amount"`
	ChangeAmount  int64      `json:"change_amount"`
	CreatedAt     string     `json:"created_at,omitempty"`
	Items         []SaleItem `json:"items"`
}
