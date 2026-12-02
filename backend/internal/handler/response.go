package handler

import (
	"encoding/json"
	"errors"
	"io"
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

// decodeJSONBody membaca body request sebagai tepat satu objek JSON.
// Mengembalikan false (dan sudah menulis response error) bila body tidak valid
// atau berisi lebih dari satu objek JSON.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))

	if err := decoder.Decode(dst); err != nil {
		WriteError(w, model.BadRequest("INVALID_REQUEST", "body JSON tidak valid: "+err.Error()))
		return false
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		WriteError(w, model.BadRequest("INVALID_REQUEST", "body JSON hanya boleh berisi satu objek"))
		return false
	}

	return true
}

// WriteError menulis error dengan format seragam { "error": CODE, "message": "..." }.
func WriteError(w http.ResponseWriter, err error) {
	var domainErr *model.Error
	if !errors.As(err, &domainErr) {
		domainErr = model.Internal("terjadi kesalahan pada server")
	}
	writeJSON(w, domainErr.Status, errorBody{Error: domainErr.Code, Message: domainErr.Message})
}
