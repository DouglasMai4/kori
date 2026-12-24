package main

import (
	"net/http/httptest"
	"testing"

	"github.com/douglasmai4/kori/internal/routertest"
	"github.com/go-chi/chi/v5"
)

func TestChi(t *testing.T) {
	routertest.Run(t, func() routertest.Router { return chi.NewRouter() })
}

func TestChi_NativeSemantics(t *testing.T) {
	r := newRouter()
	for _, tc := range []struct {
		method, target string
		status         int
	}{
		{"GET", "/health", 200},
		{"GET", "/api/users/7", 200},
		{"GET", "/api/users/abc", 404},
		{"HEAD", "/api/users/7", 405},
		{"GET", "/admin/users/7", 200},
		{"GET", "/admin/users/abc", 400},
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != tc.status {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.target, rec.Code, tc.status)
		}
	}
}
