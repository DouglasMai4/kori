package kori

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// RouteGroup is a Router that adds a prefix and default options to every route
// registered on it. Create one with Group or With.
type RouteGroup struct {
	router Router
	prefix string
	opts   []Option
}

// Group returns a router that prepends prefix to every route and wraps it with
// middlewares. Options and middlewares already attached to r are inherited and
// run first.
//
// Middlewares run only for routes registered on the group, not for unmatched
// paths under the prefix. To cover those, e.g. for CORS preflight requests,
// wrap the router itself.
//
//	users := kori.Group(mux, "/users", authMiddleware)
//	kori.GET(users, "/", listUsers) // GET /users
//	kori.GET(users, "/{id}", getUser)
func Group(r Router, prefix string, middlewares ...Middleware) *RouteGroup {
	g := With(r)
	g.prefix += strings.TrimSuffix(prefix, "/")
	if len(middlewares) > 0 {
		g.opts = append(slices.Clip(g.opts), Use(middlewares...))
	}
	return g
}

// With returns a router that applies opts to every route registered on it,
// before the route's own options. It keeps the prefix of r and inherits its options.
//
//	authed := kori.With(mux, kori.Use(auth), doc.Responses(map[int]any{401: nil}))
//	kori.GET(authed, "/me", me)
func With(r Router, opts ...Option) *RouteGroup {
	if g, ok := r.(*RouteGroup); ok {
		return &RouteGroup{
			router: g.router,
			prefix: g.prefix,
			opts:   append(slices.Clip(g.opts), opts...),
		}
	}
	return &RouteGroup{router: r, opts: opts}
}

// Handle registers a standard http.Handler on the group, with the group's
// prefix and options. The pattern may start with a method, as in http.ServeMux.
//
//	api.Handle("GET /files/{path...}", fileServer)
func (g *RouteGroup) Handle(pattern string, h http.Handler) {
	method, path := "", pattern
	if i := strings.IndexAny(pattern, " \t"); i >= 0 {
		method, path = pattern[:i], strings.TrimLeft(pattern[i+1:], " \t")
	}
	handle(g, method, path, h, nil)
}

// join maps the group's own root, "/", to the prefix without a trailing slash.
func (g *RouteGroup) join(path string) string {
	if g.prefix == "" {
		return path
	}
	if path[0] != '/' {
		panic("kori: pattern " + strconv.Quote(path) + " in group " + strconv.Quote(g.prefix) + " must begin with '/'")
	}
	if path == "/" {
		return g.prefix
	}
	return g.prefix + path
}
