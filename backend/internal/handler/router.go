package handler

import (
	"net/http"
)

// NewRouter merangkai seluruh route aplikasi.
func NewRouter(products *ProductHandler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/products", products.HandleProducts)
	mux.HandleFunc("/", HandleNotFound)

	return mux
}
