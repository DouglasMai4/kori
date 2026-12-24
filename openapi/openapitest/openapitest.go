// Package openapitest checks in tests that handlers do what their OpenAPI
// documentation says.
package openapitest

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/douglasmai4/kori/internal/contract"
	"github.com/douglasmai4/kori/openapi"
	"github.com/douglasmai4/kori/openapi/internal/drift"
)

// Check returns a handler that serves requests with h and fails t when a route
// documented in doc reads or answers something its RouteConfig does not declare.
// Send it the requests your tests already make:
//
//	h := openapitest.Check(t, doc, mux)
//	h.ServeHTTP(rec, httptest.NewRequest("GET", "/todos", nil))
//
// For requests, it compares the types passed to the kori.Bind functions with
// Params and Body. Values read directly from the request, as with r.PathValue,
// are not seen. For responses, it compares the status and the JSON sent with
// Responses, no matter how they were written.
//
// Only routes that receive a request are checked, and a list sent empty says
// nothing about its items. Each problem is reported once.
func Check(t testing.TB, doc *openapi.Spec, h http.Handler) http.Handler {
	t.Helper()
	rep := &reporter{t: t, seen: make(map[string]bool)}
	t.Cleanup(rep.stop)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &contract.Recorder{}
		rw := &responseRecorder{ResponseWriter: w}
		req := contract.Attach(r, rec)

		// net/http removes the temporary files of the original request only.
		defer func() {
			if r.MultipartForm == nil {
				r.MultipartForm = req.MultipartForm
			}
		}()

		h.ServeHTTP(rw, req)

		for _, d := range rec.Docs() {
			if route, ok := d.(drift.Route); ok && route.Spec() == doc {
				rep.report(route.Name(), route.Drift(rec.Binds(), rw.response(r.Method)))
			}
		}
	})
}

type reporter struct {
	mu      sync.Mutex
	t       testing.TB
	seen    map[string]bool
	stopped bool
}

// stop drops later reports, since using t after its test ends panics.
func (r *reporter) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
}

func (r *reporter) report(route string, problems []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}

	var msg strings.Builder
	for _, p := range problems {
		if key := route + "\n" + p; !r.seen[key] {
			r.seen[key] = true
			msg.WriteString("\n  " + strings.ReplaceAll(p, "\n", "\n    "))
		}
	}
	if msg.Len() > 0 {
		r.t.Errorf("%s does not match its documentation:%s", route, msg.String())
	}
}

// responseRecorder passes a response through, keeping what the check needs.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	contentType string
	encoding    string
	written     bool
	hijacked    bool
	body        bytes.Buffer
}

func (w *responseRecorder) WriteHeader(status int) {
	// 1xx responses, except for 101, come before the actual one.
	final := status >= 200 || status == http.StatusSwitchingProtocols
	if w.status == 0 && final {
		w.status = status
		w.contentType = w.Header().Get("Content-Type")
		w.encoding = w.Header().Get("Content-Encoding")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	w.written = w.written || len(b) > 0
	if drift.IsJSON(w.contentType) {
		w.body.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *responseRecorder) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	w.hijacked = w.hijacked || err == nil
	return conn, rw, err
}

func (w *responseRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseRecorder) response(method string) *drift.Response {
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	return &drift.Response{
		Method:      method,
		Status:      status,
		ContentType: w.contentType,
		HasBody:     w.written,
		Hijacked:    w.hijacked,
		Body:        w.decoded(),
	}
}

// decoded returns the body without gzip, or nil for encodings it can't read.
func (w *responseRecorder) decoded() []byte {
	switch w.encoding {
	case "", "identity":
		return w.body.Bytes()
	case "gzip":
		zr, err := gzip.NewReader(&w.body)
		if err != nil {
			return nil
		}
		data, err := io.ReadAll(zr)
		if err != nil {
			return nil
		}
		return data
	}
	return nil
}
