package model

import "net/http"

// Error adalah error domain yang sudah dipetakan ke kode HTTP dan
// format JSON seragam { "error": CODE, "message": "..." }.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// NewError membuat error domain baru.
func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// BadRequest membuat error 400 Bad Request.
func BadRequest(code, message string) *Error {
	return NewError(http.StatusBadRequest, code, message)
}

// Conflict membuat error 409 Conflict.
func Conflict(code, message string) *Error {
	return NewError(http.StatusConflict, code, message)
}

// NotFound membuat error 404 Not Found.
func NotFound(code, message string) *Error {
	return NewError(http.StatusNotFound, code, message)
}

// Internal membuat error 500 Internal Server Error.
func Internal(message string) *Error {
	return NewError(http.StatusInternalServerError, "INTERNAL_ERROR", message)
}
