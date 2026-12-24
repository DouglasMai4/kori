package kori_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/douglasmai4/kori"
	"github.com/douglasmai4/kori/internal/routertest"
)

func TestServeMux(t *testing.T) {
	routertest.Run(t, func() routertest.Router { return http.NewServeMux() })
}

func TestServeMux_NativeSemantics(t *testing.T) {
	ok := func(w http.ResponseWriter, r *http.Request) error {
		return kori.Text(w, http.StatusOK, r.PathValue("path"))
	}
	mux := http.NewServeMux()
	kori.GET(mux, "/{$}", ok)
	kori.GET(mux, "/files/{path...}", ok)
	kori.GET(kori.Group(mux, "/users"), "/", ok)

	for _, tc := range []struct {
		method, target string
		status         int
		body           string
	}{
		{"GET", "/", 200, ""},
		{"GET", "/nope", 404, "404 page not found\n"},
		{"GET", "/files/a/b", 200, "a/b"},
		{"HEAD", "/users", 200, ""},
		{"GET", "/users/", 404, "404 page not found\n"},
		{"POST", "/users", 405, "Method Not Allowed\n"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != tc.status || rec.Body.String() != tc.body {
			t.Errorf("%s %s = %d %q, want %d %q", tc.method, tc.target, rec.Code, rec.Body, tc.status, tc.body)
		}
	}
}
