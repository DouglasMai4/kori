package kori

import (
	"encoding/json"
	"net/http"
)

// JSON writes v as JSON with the given status code.
// v is encoded before anything is written, so an encoding error leaves the
// response untouched and the error handler can still write its own status.
func JSON(w http.ResponseWriter, status int, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return RawJSON(w, status, append(data, '\n'))
}

// RawJSON writes pre-encoded JSON bytes with the given status code.
func RawJSON(w http.ResponseWriter, status int, data []byte) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, err := w.Write(data)
	return err
}

// Text writes a plain text response with the given status code.
func Text(w http.ResponseWriter, status int, s string) error {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, err := w.Write([]byte(s))
	return err
}

// NoContent writes a 204 No Content response.
func NoContent(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Redirect sends an HTTP redirect response.
// status should be http.StatusMovedPermanently, http.StatusFound, etc.
func Redirect(w http.ResponseWriter, r *http.Request, status int, url string) error {
	http.Redirect(w, r, url, status)
	return nil
}
