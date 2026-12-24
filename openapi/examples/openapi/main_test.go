package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/douglasmai4/kori/openapi/openapitest"
)

func TestAPI(t *testing.T) {
	store := NewStore()
	store.Create("Buy milk", Low)
	mux, doc := newAPI(store)
	api := openapitest.Check(t, doc, mux)

	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/todos?limit=10", "", 200},
		{"GET", "/api/todos?limit=1000", "", 422},
		{"GET", "/api/todos/1", "", 200},
		{"GET", "/api/todos/x", "", 400},
		{"GET", "/api/todos/9", "", 404},
		{"POST", "/api/todos", `{"title":"Ship it","priority":"high"}`, 201},
		{"POST", "/api/todos", `{"title"`, 400},
		{"POST", "/api/todos", `{}`, 422},
		{"PATCH", "/api/todos/1", `{"done":true}`, 200},
		{"DELETE", "/api/todos/1", "", 401},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.status)
		}
	}
}
