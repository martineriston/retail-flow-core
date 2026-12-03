package handler

import (
	"net/http"
	"strings"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
	"github.com/martineriston/retail-flow-core/backend/internal/service"
)

// SaleHandler melayani endpoint transaksi kasir dan riwayat penjualan.
type SaleHandler struct {
	service *service.SaleService
}

// NewSaleHandler membuat handler penjualan baru.
func NewSaleHandler(svc *service.SaleService) *SaleHandler {
	return &SaleHandler{service: svc}
}

// HandleSales merutekan /api/sales berdasarkan method HTTP:
// POST untuk checkout, GET untuk riwayat penjualan.
func (h *SaleHandler) HandleSales(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.checkout(w, r)
	case http.MethodGet:
		h.list(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		WriteError(w, model.NewError(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED",
			"method "+r.Method+" tidak didukung pada endpoint ini"))
	}
}

func (h *SaleHandler) checkout(w http.ResponseWriter, r *http.Request) {
	var input model.CheckoutInput
	if !decodeJSONBody(w, r, &input) {
		return
	}

	result, err := h.service.Checkout(r.Context(), input)
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, result)
}

func (h *SaleHandler) list(w http.ResponseWriter, r *http.Request) {
	sales, err := h.service.List(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, sales)
}

// HandleSaleByID melayani GET /api/sales/{id}.
func (h *SaleHandler) HandleSaleByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, "GET")
		return
	}

	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/sales/"))
	if id == "" || strings.Contains(id, "/") {
		WriteError(w, model.NotFound("NOT_FOUND",
			"endpoint "+strings.TrimSpace(r.URL.Path)+" tidak ditemukan"))
		return
	}

	sale, err := h.service.Get(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, sale)
}
