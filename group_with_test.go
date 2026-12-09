package kori

import (
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
)

func headerMW(name string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("X-MW", name)
			next.ServeHTTP(w, r)
		})
	}
}

func okHandler(w http.ResponseWriter, r *http.Request) error { return NoContent(w) }

func TestWith_AppliesOptionsToRoutes(t *testing.T) {
	r := chi.NewRouter()
	authed := With(r, Use(headerMW("auth")))
	GET(authed, "/me", okHandler)
	GET(r, "/public", okHandler)

	if got := serve(t, r, "GET", "/me").Header().Values("X-MW"); len(got) != 1 || got[0] != "auth" {
		t.Errorf("/me X-MW = %v, want [auth]", got)
	}
	if got := serve(t, r, "GET", "/public").Header().Values("X-MW"); len(got) != 0 {
		t.Errorf("/public X-MW = %v, want none", got)
	}
}

func TestWith_GroupInheritsAndOrdersOptions(t *testing.T) {
	r := chi.NewRouter()
	api := With(Group(r, "/api"), Use(headerMW("group")))
	users := Group(api, "/users")
	GET(users, "/{id}", okHandler, Use(headerMW("route")))

	got := serve(t, r, "GET", "/api/users/1").Header().Values("X-MW")
	if len(got) != 2 || got[0] != "group" || got[1] != "route" {
		t.Errorf("X-MW = %v, want [group route]", got)
	}
}

func TestWith_DoesNotLeakIntoParent(t *testing.T) {
	r := chi.NewRouter()
	base := With(r, Use(headerMW("a")))
	_ = With(base, Use(headerMW("b")))
	GET(base, "/x", okHandler)

	if got := serve(t, r, "GET", "/x").Header().Values("X-MW"); len(got) != 1 || got[0] != "a" {
		t.Errorf("X-MW = %v, want [a]", got)
	}
}

func TestRouteInfo_Metadata(t *testing.T) {
	type key struct{}
	var seen any
	r := chi.NewRouter()
	g := With(r, func(ri *RouteInfo) { ri.Set(key{}, "group") })
	GET(g, "/x", okHandler, func(ri *RouteInfo) { seen = ri.Value(key{}) })

	if seen != "group" {
		t.Errorf("Value = %v, want group", seen)
	}
	if (&RouteInfo{}).Value(key{}) != nil {
		t.Error("Value on empty RouteInfo should be nil")
	}
}
