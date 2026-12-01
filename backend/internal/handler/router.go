package handler

import (
	"net/http"
)

// NewRouter merangkai seluruh route aplikasi.
func NewRouter(products *ProductHandler, stock *StockHandler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/products", products.HandleProducts)
	mux.HandleFunc("/api/stock/purchase", stock.HandlePurchase)
	mux.HandleFunc("/api/stock/opname", stock.HandleOpname)
	mux.HandleFunc("/api/stock/mutations", stock.HandleMutations)
	mux.HandleFunc("/", HandleNotFound)

	return mux
}
