// Package contract reports what a handler binds to the test that checks it
// against its documentation. The kori module records and the openapi module
// reads. Outside those tests, each call costs one atomic load.
//
// The openapi module is versioned separately: keep this API backward compatible.
package contract

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
)

// Source is the part of a request that a Bind function reads.
type Source string

const (
	Path      Source = "path"
	Query     Source = "query"
	Header    Source = "header"
	JSON      Source = "json"
	Form      Source = "form"
	Multipart Source = "multipart"
)

// Bind is a call to a Bind function with a pointer to a Type.
type Bind struct {
	Source Source
	Type   reflect.Type
}

// Recorder collects what happens while one request is served.
type Recorder struct {
	mu    sync.Mutex
	docs  []any
	binds []Bind
}

// Docs returns the documentation of the route that served the request, or nil
// if the request reached no documented route.
func (rec *Recorder) Docs() []any {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return slices.Clone(rec.docs)
}

// Binds returns the calls to Bind functions, in order.
func (rec *Recorder) Binds() []Bind {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return slices.Clone(rec.binds)
}

type recorderKey struct{}

var active atomic.Bool

// Attach returns a copy of r whose handling is recorded in rec.
func Attach(r *http.Request, rec *Recorder) *http.Request {
	active.Store(true)
	return r.WithContext(context.WithValue(r.Context(), recorderKey{}, rec))
}

func recorderOf(r *http.Request) *Recorder {
	if !active.Load() {
		return nil
	}
	rec, _ := r.Context().Value(recorderKey{}).(*Recorder)
	return rec
}

// RecordBind records that dst, a pointer to a struct, is bound from sources.
func RecordBind(r *http.Request, dst any, sources ...Source) {
	rec := recorderOf(r)
	if rec == nil {
		return
	}

	t := reflect.TypeOf(dst)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, source := range sources {
		rec.binds = append(rec.binds, Bind{source, t.Elem()})
	}
}

// DocsKey is the route metadata key of the documentation of a route, a []any.
type DocsKey struct{}

// WithDocs records docs for every request that reaches next.
func WithDocs(docs []any, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec := recorderOf(r); rec != nil {
			rec.mu.Lock()
			rec.docs = docs
			rec.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}
