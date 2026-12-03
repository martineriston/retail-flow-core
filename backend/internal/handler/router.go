package handler

import (
	"net/http"
)

// NewRouter merangkai seluruh route aplikasi.
func NewRouter(products *ProductHandler, stock *StockHandler, sales *SaleHandler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/products", products.HandleProducts)
	mux.HandleFunc("/api/stock/purchase", stock.HandlePurchase)
	mux.HandleFunc("/api/stock/opname", stock.HandleOpname)
	mux.HandleFunc("/api/stock/mutations", stock.HandleMutations)
	mux.HandleFunc("/api/sales", sales.HandleSales)
	mux.HandleFunc("/api/sales/", sales.HandleSaleByID)
	mux.HandleFunc("/", HandleNotFound)

	return mux
}
