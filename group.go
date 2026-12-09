package kori

import (
	"slices"

	"github.com/go-chi/chi/v5"
)

// Router wraps chi.Router with a prefix and default options for nested route groups.
type Router struct {
	chi.Router
	prefix string
	opts   []Option
}

// Group creates a sub-router with the given prefix and middlewares.
// Options attached to r with With are inherited by the group.
//
//	users := kori.Group(r, "/users", authMiddleware)
//	kori.GET(users, "/", listUsers)
//	kori.GET(users, "/{id}", getUser)
func Group(r chi.Router, prefix string, middlewares ...Middleware) *Router {
	fullPrefix := prefix
	var opts []Option
	if kr, ok := r.(*Router); ok {
		fullPrefix = kr.prefix + prefix
		opts = kr.opts
	}

	var sub chi.Router

	r.Route(prefix, func(sr chi.Router) {
		for _, m := range middlewares {
			sr.Use(m)
		}
		sub = sr
	})

	return &Router{Router: sub, prefix: fullPrefix, opts: opts}
}

// With returns a router that applies opts to every route registered on it,
// before the route's own options. It keeps the prefix of r and inherits its options.
//
//	authed := kori.With(r, kori.Use(auth), doc.Responses(map[int]any{401: nil}))
//	kori.GET(authed, "/me", me)
func With(r chi.Router, opts ...Option) *Router {
	if kr, ok := r.(*Router); ok {
		return &Router{
			Router: kr.Router,
			prefix: kr.prefix,
			opts:   append(slices.Clip(kr.opts), opts...),
		}
	}
	return &Router{Router: r, opts: opts}
}
