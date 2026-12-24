package kori

// RouteInfo contains the parsed route metadata.
// Used internally by Option functions to configure routes.
type RouteInfo struct {
	Method      string
	Pattern     string
	middlewares []Middleware
	meta        map[any]any
	settings    settings
}

// Set stores a value on the route under key. Options use it to share data
// with options applied later, e.g. group-level defaults read by a route option.
// As with context keys, use an unexported type for key to avoid collisions.
func (ri *RouteInfo) Set(key, val any) {
	if ri.meta == nil {
		ri.meta = make(map[any]any)
	}
	ri.meta[key] = val
}

// Value returns the value stored under key, or nil if none was set.
func (ri *RouteInfo) Value(key any) any {
	return ri.meta[key]
}

// Option configures a route at registration time.
type Option func(*RouteInfo)

// Use attaches middlewares to a specific route.
//
//	kori.GET(r, "/admin", adminHandler, kori.Use(authMiddleware, auditMiddleware))
func Use(middlewares ...Middleware) Option {
	return func(ri *RouteInfo) {
		ri.middlewares = append(ri.middlewares, middlewares...)
	}
}
