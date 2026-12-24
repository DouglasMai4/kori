package kori_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/douglasmai4/kori"
)

func TestMuxErrors(t *testing.T) {
	mux := http.NewServeMux()
	users := kori.Group(mux, "/users")
	kori.GET(users, "/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return kori.Text(w, http.StatusOK, r.PathValue("id"))
	})
	kori.DELETE(users, "/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return kori.NoContent(w)
	})
	mux.HandleFunc("GET /plain", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone fishing", http.StatusNotFound)
	})
	mux.HandleFunc("GET /dir/", func(w http.ResponseWriter, r *http.Request) {})

	const jsonType = "application/json; charset=utf-8"
	for _, tc := range []struct {
		method, target    string
		status            int
		contentType, body string
		allow, location   string
	}{
		{method: "GET", target: "/users/7", status: 200, contentType: "text/plain; charset=utf-8", body: "7"},
		{method: "GET", target: "/nope", status: 404, contentType: jsonType, body: `{"message":"not found"}` + "\n"},
		{method: "POST", target: "/users/7", status: 405, contentType: jsonType, body: `{"message":"method not allowed"}` + "\n", allow: "DELETE, GET, HEAD"},
		{method: "GET", target: "/plain", status: 404, contentType: "text/plain; charset=utf-8", body: "gone fishing\n"},
		{method: "POST", target: "/dir", status: 405, contentType: jsonType, body: `{"message":"method not allowed"}` + "\n", allow: "GET, HEAD"},
		{method: "HEAD", target: "/dir", status: 307, contentType: "text/html; charset=utf-8", location: "/dir/"},
		{method: "HEAD", target: "/a//b", status: 307, contentType: "text/html; charset=utf-8", location: "/a/b"},
	} {
		rec := httptest.NewRecorder()
		kori.MuxErrors(mux, nil).ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))

		h := rec.Header()
		if rec.Code != tc.status || rec.Body.String() != tc.body || h.Get("Content-Type") != tc.contentType {
			t.Errorf("%s %s = %d %q %q, want %d %q %q", tc.method, tc.target,
				rec.Code, h.Get("Content-Type"), rec.Body, tc.status, tc.contentType, tc.body)
		}
		if h.Get("Allow") != tc.allow || h.Get("Location") != tc.location {
			t.Errorf("%s %s: Allow = %q, Location = %q, want %q, %q", tc.method, tc.target,
				h.Get("Allow"), h.Get("Location"), tc.allow, tc.location)
		}
	}
}

func TestMuxErrors_OnError(t *testing.T) {
	h := kori.MuxErrors(http.NewServeMux(), func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "custom: "+err.Error(), http.StatusTeapot)
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/nope", nil))
	if rec.Code != http.StatusTeapot || rec.Body.String() != "custom: not found\n" {
		t.Errorf("got %d %q", rec.Code, rec.Body)
	}
}
