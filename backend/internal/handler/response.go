package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/martineriston/retail-flow-core/backend/internal/model"
)

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("gagal menulis response json: %v", err)
	}
}

// WriteError menulis error dengan format seragam { "error": CODE, "message": "..." }.
func WriteError(w http.ResponseWriter, err error) {
	var domainErr *model.Error
	if !errors.As(err, &domainErr) {
		domainErr = model.Internal("terjadi kesalahan pada server")
	}
	writeJSON(w, domainErr.Status, errorBody{Error: domainErr.Code, Message: domainErr.Message})
}
