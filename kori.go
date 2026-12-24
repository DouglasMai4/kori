package kori

import (
	"net/http"
	"slices"

	"github.com/douglasmai4/kori/internal/contract"
)

// Handler is an HTTP handler that returns an error.
// Errors are passed to HandleError.
type Handler func(w http.ResponseWriter, r *http.Request) error

// Middleware is a standard HTTP middleware.
type Middleware = func(http.Handler) http.Handler

// Router is where Kori registers routes. *http.ServeMux implements it, and so
// does any router whose Handle accepts "METHOD /path" patterns and fills
// http.Request.PathValue, such as chi.Router.
//
// Kori passes patterns through unchanged, so matching rules (trailing slashes,
// wildcards, precedence) are those of the router in use.
type Router interface {
	Handle(pattern string, h http.Handler)
}

// GET registers a handler for the GET method.
//
//	kori.GET(r, "/users", listUsers)
//	kori.GET(r, "/users/{id}", getUser, kori.Use(adminOnly))
func GET(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodGet, pattern, h, opts...)
}

// POST registers a handler for the POST method.
func POST(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodPost, pattern, h, opts...)
}

// PUT registers a handler for the PUT method.
func PUT(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodPut, pattern, h, opts...)
}

// PATCH registers a handler for the PATCH method.
func PATCH(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodPatch, pattern, h, opts...)
}

// DELETE registers a handler for the DELETE method.
func DELETE(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodDelete, pattern, h, opts...)
}

// HEAD registers a handler for the HEAD method.
func HEAD(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodHead, pattern, h, opts...)
}

// OPTIONS registers a handler for the OPTIONS method.
func OPTIONS(r Router, pattern string, h Handler, opts ...Option) {
	register(r, http.MethodOptions, pattern, h, opts...)
}

func register(r Router, method, pattern string, h Handler, opts ...Option) {
	handle(r, method, pattern, wrap(h), opts)
}

// handle registers h on r. An empty method matches every method, and group
// options run before opts so that routes can override them.
func handle(r Router, method, path string, h http.Handler, opts []Option) {
	if path == "" {
		path = "/"
	}

	if g, ok := r.(*RouteGroup); ok {
		path = g.join(path)
		opts = append(slices.Clip(g.opts), opts...)
		r = g.router
	}

	ri := &RouteInfo{Method: method, Pattern: path}

	for _, opt := range opts {
		opt(ri)
	}

	for _, m := range slices.Backward(ri.middlewares) {
		h = m(h)
	}
	h = ri.settings.wrap(h)
	if docs, ok := ri.Value(contract.DocsKey{}).([]any); ok {
		h = contract.WithDocs(docs, h)
	}

	if method != "" {
		path = method + " " + path
	}

	r.Handle(path, h)
}

func wrap(h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			HandleError(w, r, err)
		}
	}
}
