// Package routertest holds the routing tests that every supported router must
// pass. The root module runs them on http.ServeMux and examples/chi on Chi.
package routertest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/douglasmai4/kori"
)

// Router is a kori.Router that can also serve requests.
type Router interface {
	kori.Router
	http.Handler
}

// Run runs the suite, calling newRouter for a fresh router in each test.
func Run(t *testing.T, newRouter func() Router) {
	for _, tc := range []struct {
		name string
		fn   func(*testing.T, func() Router)
	}{
		{"VerbHelpers_RegisterCorrectMethod", testVerbHelpers_RegisterCorrectMethod},
		{"HandlerError_RoutedThroughErrorHandler", testHandlerError_RoutedThroughErrorHandler},
		{"HandlerReturningNil_WritesNothingExtra", testHandlerReturningNil_WritesNothingExtra},
		{"EmptyPattern_NormalizedToRoot", testEmptyPattern_NormalizedToRoot},
		{"RouteMiddleware_Applied", testRouteMiddleware_Applied},
		{"RouteMiddleware_CanShortCircuit", testRouteMiddleware_CanShortCircuit},
		{"Group_PrefixesRoutes", testGroup_PrefixesRoutes},
		{"Group_MiddlewareAppliesToAllRoutes", testGroup_MiddlewareAppliesToAllRoutes},
		{"Group_Nested", testGroup_Nested},
		{"Group_RootRouteWithinPrefix", testGroup_RootRouteWithinPrefix},
		{"With_AppliesOptionsToRoutes", testWith_AppliesOptionsToRoutes},
		{"With_GroupInheritsAndOrdersOptions", testWith_GroupInheritsAndOrdersOptions},
		{"With_DoesNotLeakIntoParent", testWith_DoesNotLeakIntoParent},
		{"RouteInfo_Metadata", testRouteInfo_Metadata},
		{"Group_ReportsFullPattern", testGroup_ReportsFullPattern},
		{"Group_Handle", testGroup_Handle},
		{"Group_MiddlewareOrder", testGroup_MiddlewareOrder},
		{"Group_RelativePatternPanics", testGroup_RelativePatternPanics},
		{"BindPath", testBindPath},
		{"Settings_KeepPathValues", testSettings_KeepPathValues},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.fn(t, newRouter) })
	}
}

func serve(t *testing.T, r Router, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func testVerbHelpers_RegisterCorrectMethod(t *testing.T, newRouter func() Router) {
	cases := []struct {
		name   string
		reg    func(kori.Router, string, kori.Handler, ...kori.Option)
		method string
	}{
		{"GET", kori.GET, http.MethodGet},
		{"POST", kori.POST, http.MethodPost},
		{"PUT", kori.PUT, http.MethodPut},
		{"PATCH", kori.PATCH, http.MethodPatch},
		{"DELETE", kori.DELETE, http.MethodDelete},
		{"HEAD", kori.HEAD, http.MethodHead},
		{"OPTIONS", kori.OPTIONS, http.MethodOptions},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRouter()
			tc.reg(r, "/thing", func(w http.ResponseWriter, r *http.Request) error {
				return kori.Text(w, http.StatusOK, tc.method)
			})

			rec := serve(t, r, tc.method, "/thing")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if tc.method != http.MethodHead && rec.Body.String() != tc.method {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.method)
			}

			other := serve(t, r, http.MethodTrace, "/thing")
			if other.Code == http.StatusOK {
				t.Error("route responded to a method it was not registered for")
			}
		})
	}
}

func testHandlerError_RoutedThroughErrorHandler(t *testing.T, newRouter func() Router) {
	r := newRouter()
	kori.GET(r, "/fail", func(w http.ResponseWriter, r *http.Request) error {
		return kori.NotFound("nope")
	})

	rec := serve(t, r, http.MethodGet, "/fail")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func testHandlerReturningNil_WritesNothingExtra(t *testing.T, newRouter func() Router) {
	r := newRouter()
	kori.GET(r, "/ok", func(w http.ResponseWriter, r *http.Request) error {
		w.WriteHeader(http.StatusTeapot)
		return nil
	})

	rec := serve(t, r, http.MethodGet, "/ok")
	if rec.Code != http.StatusTeapot {
		t.Errorf("status = %d, want 418", rec.Code)
	}
}

func testEmptyPattern_NormalizedToRoot(t *testing.T, newRouter func() Router) {
	r := newRouter()
	kori.GET(r, "", func(w http.ResponseWriter, r *http.Request) error {
		return kori.Text(w, http.StatusOK, "root")
	})

	rec := serve(t, r, http.MethodGet, "/")
	if rec.Code != http.StatusOK || rec.Body.String() != "root" {
		t.Errorf("empty pattern did not map to /: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func testRouteMiddleware_Applied(t *testing.T, newRouter func() Router) {
	r := newRouter()

	var order []string
	mw := func(tag string) kori.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, tag)
				next.ServeHTTP(w, r)
			})
		}
	}

	kori.GET(r, "/guarded", func(w http.ResponseWriter, r *http.Request) error {
		order = append(order, "handler")
		return kori.NoContent(w)
	}, kori.Use(mw("a"), mw("b")))

	serve(t, r, http.MethodGet, "/guarded")

	if len(order) != 3 || order[0] != "a" || order[1] != "b" || order[2] != "handler" {
		t.Errorf("execution order = %v, want [a b handler]", order)
	}
}

func testRouteMiddleware_CanShortCircuit(t *testing.T, newRouter func() Router) {
	r := newRouter()

	block := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
	}

	handlerCalled := false
	kori.GET(r, "/secret", func(w http.ResponseWriter, r *http.Request) error {
		handlerCalled = true
		return nil
	}, kori.Use(block))

	rec := serve(t, r, http.MethodGet, "/secret")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if handlerCalled {
		t.Error("handler ran even though middleware short-circuited")
	}
}

func testGroup_PrefixesRoutes(t *testing.T, newRouter func() Router) {
	r := newRouter()
	users := kori.Group(r, "/users")
	kori.GET(users, "/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return kori.Text(w, http.StatusOK, r.PathValue("id"))
	})

	rec := serve(t, r, http.MethodGet, "/users/42")
	if rec.Code != http.StatusOK || rec.Body.String() != "42" {
		t.Errorf("group route failed: status=%d body=%q", rec.Code, rec.Body.String())
	}

	if serve(t, r, http.MethodGet, "/42").Code == http.StatusOK {
		t.Error("route leaked outside its group prefix")
	}
}

func testGroup_MiddlewareAppliesToAllRoutes(t *testing.T, newRouter func() Router) {
	r := newRouter()

	hits := 0
	count := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			next.ServeHTTP(w, r)
		})
	}

	api := kori.Group(r, "/api", count)
	kori.GET(api, "/a", func(w http.ResponseWriter, r *http.Request) error { return kori.NoContent(w) })
	kori.GET(api, "/b", func(w http.ResponseWriter, r *http.Request) error { return kori.NoContent(w) })

	serve(t, r, http.MethodGet, "/api/a")
	serve(t, r, http.MethodGet, "/api/b")

	if hits != 2 {
		t.Errorf("group middleware hit count = %d, want 2", hits)
	}
}

func testGroup_Nested(t *testing.T, newRouter func() Router) {
	r := newRouter()
	api := kori.Group(r, "/api")
	v1 := kori.Group(api, "/v1")
	kori.GET(v1, "/ping", func(w http.ResponseWriter, r *http.Request) error {
		return kori.Text(w, http.StatusOK, "pong")
	})

	rec := serve(t, r, http.MethodGet, "/api/v1/ping")
	if rec.Code != http.StatusOK || rec.Body.String() != "pong" {
		t.Errorf("nested group route failed: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func testGroup_RootRouteWithinPrefix(t *testing.T, newRouter func() Router) {
	r := newRouter()
	users := kori.Group(r, "/users")
	kori.GET(users, "/", func(w http.ResponseWriter, r *http.Request) error {
		return kori.Text(w, http.StatusOK, "list")
	})

	rec := serve(t, r, http.MethodGet, "/users")
	if rec.Code != http.StatusOK || rec.Body.String() != "list" {
		t.Errorf("group root route failed: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func headerMW(name string) kori.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("X-MW", name)
			next.ServeHTTP(w, r)
		})
	}
}

func okHandler(w http.ResponseWriter, r *http.Request) error { return kori.NoContent(w) }

func testWith_AppliesOptionsToRoutes(t *testing.T, newRouter func() Router) {
	r := newRouter()
	authed := kori.With(r, kori.Use(headerMW("auth")))
	kori.GET(authed, "/me", okHandler)
	kori.GET(r, "/public", okHandler)

	if got := serve(t, r, "GET", "/me").Header().Values("X-MW"); len(got) != 1 || got[0] != "auth" {
		t.Errorf("/me X-MW = %v, want [auth]", got)
	}
	if got := serve(t, r, "GET", "/public").Header().Values("X-MW"); len(got) != 0 {
		t.Errorf("/public X-MW = %v, want none", got)
	}
}

func testWith_GroupInheritsAndOrdersOptions(t *testing.T, newRouter func() Router) {
	r := newRouter()
	api := kori.With(kori.Group(r, "/api"), kori.Use(headerMW("group")))
	users := kori.Group(api, "/users")
	kori.GET(users, "/{id}", okHandler, kori.Use(headerMW("route")))

	got := serve(t, r, "GET", "/api/users/1").Header().Values("X-MW")
	if len(got) != 2 || got[0] != "group" || got[1] != "route" {
		t.Errorf("X-MW = %v, want [group route]", got)
	}
}

func testWith_DoesNotLeakIntoParent(t *testing.T, newRouter func() Router) {
	r := newRouter()
	base := kori.With(r, kori.Use(headerMW("a")))
	_ = kori.With(base, kori.Use(headerMW("b")))
	kori.GET(base, "/x", okHandler)

	if got := serve(t, r, "GET", "/x").Header().Values("X-MW"); len(got) != 1 || got[0] != "a" {
		t.Errorf("X-MW = %v, want [a]", got)
	}
}

func testRouteInfo_Metadata(t *testing.T, newRouter func() Router) {
	type key struct{}
	var seen any
	r := newRouter()
	g := kori.With(r, func(ri *kori.RouteInfo) { ri.Set(key{}, "group") })
	kori.GET(g, "/x", okHandler, func(ri *kori.RouteInfo) { seen = ri.Value(key{}) })

	if seen != "group" {
		t.Errorf("Value = %v, want group", seen)
	}
	if (&kori.RouteInfo{}).Value(key{}) != nil {
		t.Error("Value on empty kori.RouteInfo should be nil")
	}
}

func testGroup_ReportsFullPattern(t *testing.T, newRouter func() Router) {
	r := newRouter()
	v1 := kori.Group(kori.Group(r, "/api/"), "/v1")

	for _, tc := range []struct {
		router        kori.Router
		pattern, want string
	}{
		{r, "/a", "/a"},
		{kori.Group(r, "/"), "/b", "/b"},
		{v1, "/", "/api/v1"},
		{v1, "/users/{id}", "/api/v1/users/{id}"},
		{kori.With(v1), "/c", "/api/v1/c"},
	} {
		var got string
		kori.GET(tc.router, tc.pattern, okHandler, func(ri *kori.RouteInfo) { got = ri.Pattern })
		if got != tc.want {
			t.Errorf("Pattern = %q, want %q", got, tc.want)
		}
	}
}

func testGroup_Handle(t *testing.T, newRouter func() Router) {
	r := newRouter()
	api := kori.Group(r, "/api", headerMW("group"))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	api.Handle("GET /one", h)
	api.Handle("/any", h)

	for _, tc := range []struct {
		method, target string
		match          bool
	}{
		{"GET", "/api/one", true},
		{"POST", "/api/one", false},
		{"GET", "/api/any", true},
		{"POST", "/api/any", true},
	} {
		rec := serve(t, r, tc.method, tc.target)
		if got := rec.Code == http.StatusTeapot; got != tc.match {
			t.Errorf("%s %s: status = %d, want match = %v", tc.method, tc.target, rec.Code, tc.match)
		}
		if tc.match && rec.Header().Get("X-MW") != "group" {
			t.Errorf("%s %s: group middleware did not run", tc.method, tc.target)
		}
	}
}

func testGroup_MiddlewareOrder(t *testing.T, newRouter func() Router) {
	r := newRouter()
	outer := kori.With(kori.Group(r, "/a", headerMW("1")), kori.Use(headerMW("2")))
	inner := kori.Group(outer, "/b", headerMW("3"))
	kori.GET(inner, "/c", okHandler, kori.Use(headerMW("4")))

	got := strings.Join(serve(t, r, "GET", "/a/b/c").Header().Values("X-MW"), "")
	if got != "1234" {
		t.Errorf("order = %q, want 1234 (outermost first)", got)
	}
}

func testGroup_RelativePatternPanics(t *testing.T, newRouter func() Router) {
	defer func() {
		if recover() == nil {
			t.Error("a pattern without a leading slash should panic")
		}
	}()
	kori.GET(kori.Group(newRouter(), "/api"), "users", okHandler)
}

func testBindPath(t *testing.T, newRouter func() Router) {
	type params struct {
		Org string `path:"org"`
		ID  int    `path:"id"`
	}
	r := newRouter()
	var got params
	users := kori.Group(kori.Group(r, "/orgs/{org}"), "/users")
	kori.GET(users, "/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := kori.BindPath(r, &got); err != nil {
			return err
		}
		return kori.NoContent(w)
	})

	if rec := serve(t, r, "GET", "/orgs/acme/users/7"); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got != (params{"acme", 7}) {
		t.Errorf("got %+v", got)
	}
	if rec := serve(t, r, "GET", "/orgs/acme/users/x"); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func testSettings_KeepPathValues(t *testing.T, newRouter func() Router) {
	r := newRouter()
	onError := func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, r.PathValue("id")+": "+err.Error(), http.StatusTeapot)
	}
	users := kori.With(kori.Group(r, "/users"), kori.OnError(onError))
	kori.GET(users, "/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return kori.NotFound("no user " + r.PathValue("id"))
	})

	if got := serve(t, r, "GET", "/users/7").Body.String(); got != "7: no user 7\n" {
		t.Errorf("body = %q", got)
	}
}
