package model

// Unit adalah satu opsi satuan jual untuk sebuah produk.
// ConversionRate menyatakan berapa satuan dasar yang setara dengan 1 unit ini.
type Unit struct {
	ID             string `json:"id"`
	ProductID      string `json:"product_id"`
	UnitName       string `json:"unit_name"`
	ConversionRate int64  `json:"conversion_rate"`
	SellingPrice   int64  `json:"selling_price"`
}

// Product merepresentasikan master barang.
// CurrentStock selalu dalam satuan dasar (base unit).
type Product struct {
	ID               string `json:"id"`
	SKU              string `json:"sku"`
	Name             string `json:"name"`
	BaseUnitName     string `json:"base_unit_name"`
	CostPricePerBase int64  `json:"cost_price_per_base"`
	CurrentStock     int64  `json:"current_stock"`
	Units            []Unit `json:"units"`
	CreatedAt        string `json:"created_at,omitempty"`
}

// CreateProductUnitInput adalah payload satuan pada pembuatan produk.
type CreateProductUnitInput struct {
	UnitName       string `json:"unit_name"`
	ConversionRate int64  `json:"conversion_rate"`
	SellingPrice   int64  `json:"selling_price"`
}

// CreateProductInput adalah payload POST /api/products.
type CreateProductInput struct {
	SKU              string                   `json:"sku"`
	Name             string                   `json:"name"`
	BaseUnitName     string                   `json:"base_unit_name"`
	CostPricePerBase int64                    `json:"cost_price_per_base"`
	Units            []CreateProductUnitInput `json:"units"`
}
