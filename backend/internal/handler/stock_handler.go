package handler

import (
	"net/http"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
	"github.com/martineriston/retail-flow-core/backend/internal/service"
)

// StockHandler melayani endpoint mutasi stok dan buku besar mutasi.
type StockHandler struct {
	service *service.StockService
}

// NewStockHandler membuat handler stok baru.
func NewStockHandler(svc *service.StockService) *StockHandler {
	return &StockHandler{service: svc}
}

// HandlePurchase melayani POST /api/stock/purchase.
func (h *StockHandler) HandlePurchase(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, "POST")
		return
	}

	var input model.PurchaseInput
	if !decodeJSONBody(w, r, &input) {
		return
	}

	result, err := h.service.Purchase(r.Context(), input)
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// HandleOpname melayani POST /api/stock/opname.
func (h *StockHandler) HandleOpname(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, "POST")
		return
	}

	var input model.OpnameInput
	if !decodeJSONBody(w, r, &input) {
		return
	}

	result, err := h.service.Opname(r.Context(), input)
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// HandleMutations melayani GET /api/stock/mutations?product_id=...
func (h *StockHandler) HandleMutations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, "GET")
		return
	}

	mutations, err := h.service.ListMutations(r.Context(), r.URL.Query().Get("product_id"))
	if err != nil {
		WriteError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, mutations)
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request, allowed string) {
	w.Header().Set("Allow", allowed)
	WriteError(w, model.NewError(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED",
		"method "+r.Method+" tidak didukung pada endpoint ini"))
}
