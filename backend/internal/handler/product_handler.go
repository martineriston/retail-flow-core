package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
	"github.com/martineriston/retail-flow-core/backend/internal/service"
)

const maxRequestBody = 1 << 20 // 1 MB

// ProductHandler melayani endpoint master barang.
type ProductHandler struct {
	service *service.ProductService
}

// NewProductHandler membuat handler produk baru.
func NewProductHandler(svc *service.ProductService) *ProductHandler {
	return &ProductHandler{service: svc}
}

// HandleProducts merutekan /api/products berdasarkan method HTTP.
func (h *ProductHandler) HandleProducts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.create(w, r)
	case http.MethodGet:
		h.list(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		WriteError(w, model.NewError(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED",
			"method "+r.Method+" tidak didukung pada endpoint ini"))
	}
}

func (h *ProductHandler) create(w http.ResponseWriter, r *http.Request) {
	var input model.CreateProductInput

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err := decoder.Decode(&input); err != nil {
		WriteError(w, model.BadRequest("INVALID_REQUEST", "body JSON tidak valid: "+err.Error()))
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		WriteError(w, model.BadRequest("INVALID_REQUEST", "body JSON hanya boleh berisi satu objek"))
		return
	}

	product, err := h.service.Create(r.Context(), input)
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, product)
}

func (h *ProductHandler) list(w http.ResponseWriter, r *http.Request) {
	products, err := h.service.List(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, products)
}

// HandleNotFound mengembalikan 404 dalam format error JSON yang seragam.
func HandleNotFound(w http.ResponseWriter, r *http.Request) {
	WriteError(w, model.NotFound("NOT_FOUND", "endpoint "+strings.TrimSpace(r.URL.Path)+" tidak ditemukan"))
}
