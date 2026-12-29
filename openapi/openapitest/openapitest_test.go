package openapitest_test

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/douglasmai4/kori"
	"github.com/douglasmai4/kori/openapi"
	"github.com/douglasmai4/kori/openapi/openapitest"
)

type fakeT struct {
	testing.TB
	errors   []string
	cleanups []func()
}

func (t *fakeT) Helper()                   {}
func (t *fakeT) Cleanup(f func())          { t.cleanups = append(t.cleanups, f) }
func (t *fakeT) Errorf(f string, a ...any) { t.errors = append(t.errors, fmt.Sprintf(f, a...)) }

type checkedTodo struct {
	ID    int      `json:"id"`
	Title string   `json:"title"`
	Tags  []string `json:"tags,omitempty"`
}

type createTodo struct {
	Title string `json:"title" validate:"required,max=100"`
}

type listTodos struct {
	Page int `query:"page" validate:"min=0"`
}

func sendJSON(status int, v any) kori.Handler {
	return func(w http.ResponseWriter, r *http.Request) error { return kori.JSON(w, status, v) }
}

func sendRaw(contentType, body string) kori.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		_, err := io.WriteString(w, body)
		return err
	}
}

func bindThen(bind func(*http.Request, any) error, dst any, next kori.Handler) kori.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if err := bind(r, dst); err != nil {
			return err
		}
		return next(w, r)
	}
}

func noContent(w http.ResponseWriter, r *http.Request) error { return kori.NoContent(w) }

func TestCheck(t *testing.T) {
	type problem struct {
		Title string `json:"title"`
	}
	type wrongType struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	type extraField struct {
		checkedTodo
		Secret string `json:"secret"`
	}
	type looseLimit struct {
		Title string `json:"title" validate:"required,max=50"`
	}
	type extraBody struct {
		createTodo
		Done bool `json:"done"`
	}
	type otherQuery struct {
		Offset int `query:"offset"`
	}
	type pathAndQuery struct {
		listTodos
		ID int `path:"id"`
	}
	type stringID struct {
		ID string `path:"id"`
	}
	type tenant struct {
		Tenant string `header:"x-tenant"`
	}
	type tenantDocs struct {
		Tenant string `header:"X-Tenant"`
	}
	type form struct {
		Name string `form:"name"`
	}
	type upload struct {
		Name string                `form:"name"`
		File *multipart.FileHeader `form:"file"`
	}

	ok := map[int]any{204: nil}
	todo := map[int]any{200: checkedTodo{}}
	formBody := url.Values{"name": {"a"}}.Encode()

	for _, tc := range []struct {
		name        string
		method      string
		cfg         openapi.RouteConfig
		handler     kori.Handler
		url         string
		body        string
		contentType string
		want        []string // substrings of the report; none means no report
	}{
		{name: "matching response", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendJSON(200, checkedTodo{ID: 1})},
		{name: "matching response through a map", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendJSON(200, map[string]any{"id": 1, "title": "a"})},
		{name: "matching list", cfg: openapi.RouteConfig{Responses: map[int]any{200: []checkedTodo{}}},
			handler: sendJSON(200, []*checkedTodo{{ID: 1}})},
		{name: "raw body", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendRaw("application/json", `{"id":1,"title":"a"}`)},
		{name: "problem json", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendRaw("application/problem+json", `{"id":1}`),
			want:    []string{"title: documented but not sent"}},
		{name: "undocumented status", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendJSON(201, checkedTodo{}),
			want:    []string{"GET /todos/{id} does not match its documentation:", "response 201: not documented, only 200"}},
		{name: "undocumented error", cfg: openapi.RouteConfig{Responses: todo},
			handler: func(http.ResponseWriter, *http.Request) error { return kori.NotFound("no") },
			want:    []string{"response 404: not documented, only 200"}},
		{name: "documented error", cfg: openapi.RouteConfig{Responses: map[int]any{404: kori.HTTPError{}}},
			handler: func(http.ResponseWriter, *http.Request) error { return kori.NotFound("no", "details") }},
		{name: "error without a body", cfg: openapi.RouteConfig{Responses: map[int]any{404: nil}},
			handler: func(http.ResponseWriter, *http.Request) error { return kori.NotFound("no") },
			want:    []string{"response 404: documented without a body, handler sends JSON (SetErrorEnvelope"}},
		{name: "error documented as Raw(nil)", cfg: openapi.RouteConfig{Responses: map[int]any{404: openapi.Raw(nil)}},
			handler: func(w http.ResponseWriter, _ *http.Request) error { w.WriteHeader(404); return nil }},
		{name: "wrong field type", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendJSON(200, wrongType{ID: "1"}),
			want:    []string{"response 200: documented as openapitest_test.checkedTodo", "id: documented as integer, sent as string"}},
		{name: "extra field", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendJSON(200, extraField{Secret: "x"}),
			want:    []string{"secret: sent but not documented"}},
		{name: "extra field in list", cfg: openapi.RouteConfig{Responses: map[int]any{200: []checkedTodo{}}},
			handler: sendJSON(200, []extraField{{}, {}}),
			want:    []string{"\n    [].secret: sent but not documented"}},
		{name: "missing field", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendJSON(200, map[string]any{"id": 1}),
			want:    []string{"title: documented but not sent"}},
		{name: "nil slice", cfg: openapi.RouteConfig{Responses: map[int]any{200: []checkedTodo{}}},
			handler: sendJSON(200, []checkedTodo(nil)),
			want:    []string{"documented as array, sent as null"}},
		{name: "no body", cfg: openapi.RouteConfig{Responses: todo},
			handler: func(w http.ResponseWriter, _ *http.Request) error { w.WriteHeader(200); return nil },
			want:    []string{"handler sends no body"}},
		{name: "not JSON", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendRaw("text/plain", `{}`),
			want:    []string{"in application/json, handler sends text/plain"}},
		{name: "no content type", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendRaw("", `{}`),
			want:    []string{"handler sends a body without a Content-Type"}},
		{name: "invalid JSON", cfg: openapi.RouteConfig{Responses: todo},
			handler: sendRaw("application/json", `{"id":1`),
			want:    []string{"not a valid JSON document"}},
		{name: "text without documented body", cfg: openapi.RouteConfig{Responses: map[int]any{200: nil}},
			handler: sendRaw("text/plain", "ok")},
		{name: "no documented responses", handler: sendJSON(418, 1)},

		{name: "same query type", cfg: openapi.RouteConfig{Params: listTodos{}, Responses: ok},
			handler: bindThen(kori.BindQuery, &listTodos{}, noContent)},
		{name: "path read by hand", cfg: openapi.RouteConfig{Params: pathAndQuery{}, Responses: ok},
			handler: bindThen(kori.BindQuery, &listTodos{}, noContent)},
		{name: "Bind reads every source", cfg: openapi.RouteConfig{Params: pathAndQuery{}, Responses: ok},
			handler: bindThen(kori.Bind, &pathAndQuery{}, noContent)},
		{name: "other query type", cfg: openapi.RouteConfig{Params: listTodos{}, Responses: ok},
			handler: bindThen(kori.BindQuery, &otherQuery{}, noContent),
			want: []string{"params: documented as openapitest_test.listTodos, handler binds openapitest_test.otherQuery",
				"query offset: read but not documented", "query page: documented but not read by any Bind"}},
		{name: "query checked when binding fails", cfg: openapi.RouteConfig{Responses: map[int]any{400: kori.HTTPError{}}},
			url: "/todos/1?page=x", handler: bindThen(kori.BindQuery, &listTodos{}, noContent),
			want: []string{"query page: read but not documented"}},
		{name: "path type", cfg: openapi.RouteConfig{Params: pathAndQuery{}, Responses: ok},
			handler: bindThen(kori.BindPath, &stringID{}, noContent),
			want:    []string{`path id: documented as {"type":"integer","format":"int64"}, read as string`}},
		{name: "header case", cfg: openapi.RouteConfig{Params: tenantDocs{}, Responses: ok},
			handler: bindThen(kori.BindHeader, &tenant{}, noContent)},
		{name: "undocumented header", cfg: openapi.RouteConfig{Responses: ok},
			handler: bindThen(kori.BindHeader, &tenant{}, noContent),
			want:    []string{"header X-Tenant: read but not documented"}},

		{name: "documented media type", cfg: openapi.RouteConfig{Responses: map[int]any{200: openapi.ContentType("application/problem+json", problem{})}},
			handler: sendRaw("application/problem+json; charset=utf-8", `{"title":"a"}`)},
		{name: "other fields in a documented media type", cfg: openapi.RouteConfig{Responses: map[int]any{200: openapi.ContentType("application/problem+json", problem{})}},
			handler: sendRaw("application/problem+json", `{"name":"a"}`),
			want:    []string{"response 200: documented as openapitest_test.problem", "name: sent but not documented"}},
		{name: "JSON in another media type", cfg: openapi.RouteConfig{Responses: map[int]any{200: problem{}}},
			handler: sendRaw("application/problem+json", `{"title":"a"}`),
			want:    []string{"documented as openapitest_test.problem in application/json, handler sends application/problem+json"}},
		{name: "documented text", cfg: openapi.RouteConfig{Responses: map[int]any{200: openapi.ContentType("text/csv", "")}},
			handler: sendRaw("text/csv; charset=utf-8", "id,title")},
		{name: "JSON instead of the documented file", cfg: openapi.RouteConfig{Responses: map[int]any{200: openapi.ContentType("application/pdf", nil)}},
			handler: sendJSON(200, problem{}),
			want:    []string{"response 200: documented in application/pdf, handler sends application/json"}},
		{name: "same body", method: "POST", cfg: openapi.RouteConfig{Body: &createTodo{}, Responses: ok},
			body: `{"title":"a"}`, handler: bindThen(kori.BindJSON, &createTodo{}, noContent)},
		{name: "body with other fields", method: "POST", cfg: openapi.RouteConfig{Body: createTodo{}, Responses: ok},
			body: `{"title":"a"}`, handler: bindThen(kori.BindJSON, &extraBody{}, noContent),
			want: []string{"request body: documented as openapitest_test.createTodo, handler binds openapitest_test.extraBody",
				"done: read but not documented"}},
		{name: "documented field not read", method: "POST", cfg: openapi.RouteConfig{Body: extraBody{}, Responses: ok},
			body: `{"title":"a"}`, handler: bindThen(kori.BindJSON, &createTodo{}, noContent),
			want: []string{"done: documented but not read"}},
		{name: "body with other limits", method: "POST", cfg: openapi.RouteConfig{Body: createTodo{}, Responses: ok},
			body: `{"title":"a"}`, handler: bindThen(kori.BindJSON, &looseLimit{}, noContent),
			want: []string{`title: documented as {"type":"string","maxLength":100}, read as {"type":"string","maxLength":50}`}},
		{name: "undocumented body", method: "POST", cfg: openapi.RouteConfig{Responses: ok},
			body: `{"title":"a"}`, handler: bindThen(kori.BindJSON, &createTodo{}, noContent),
			want: []string{"request body: not documented, handler binds openapitest_test.createTodo as application/json"}},
		{name: "body of DELETE", method: "DELETE", cfg: openapi.RouteConfig{Body: createTodo{}, Responses: ok},
			body: `{"title":"a"}`, handler: bindThen(kori.BindJSON, &createTodo{}, noContent),
			want: []string{"bodies of DELETE routes are left out of the spec"}},
		{name: "form", method: "POST", cfg: openapi.RouteConfig{Body: openapi.Form(form{}), Responses: ok},
			body: formBody, contentType: "application/x-www-form-urlencoded", handler: bindThen(kori.BindForm, &form{}, noContent)},
		{name: "form with other fields", method: "POST", cfg: openapi.RouteConfig{Body: openapi.Form(upload{}), Responses: ok},
			body: formBody, contentType: "application/x-www-form-urlencoded", handler: bindThen(kori.BindForm, &form{}, noContent),
			want: []string{"file: documented but not read"}},
		{name: "form documented as JSON", method: "POST", cfg: openapi.RouteConfig{Body: form{}, Responses: ok},
			body: formBody, contentType: "application/x-www-form-urlencoded", handler: bindThen(kori.BindForm, &form{}, noContent),
			want: []string{"request body: documented as application/json, handler binds application/x-www-form-urlencoded"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method, target := tc.method, tc.url
			if method == "" {
				method = "GET"
			}
			if target == "" {
				target = "/todos/1"
			}

			doc := openapi.NewSpec(openapi.Config{})
			mux := http.NewServeMux()
			ft := &fakeT{}

			opts := []kori.Option{doc.Route(tc.cfg)}
			switch method {
			case "GET":
				kori.GET(mux, "/todos/{id}", tc.handler, opts...)
			case "POST":
				kori.POST(mux, "/todos/{id}", tc.handler, opts...)
			case "DELETE":
				kori.DELETE(mux, "/todos/{id}", tc.handler, opts...)
			}

			req := httptest.NewRequest(method, target, strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			openapitest.Check(ft, doc, mux).ServeHTTP(httptest.NewRecorder(), req)

			got := strings.Join(ft.errors, "\n")
			if len(tc.want) == 0 && got != "" {
				t.Errorf("unexpected report:\n%s", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("report lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestCheck_Report(t *testing.T) {
	doc := openapi.NewSpec(openapi.Config{})
	mux := http.NewServeMux()
	kori.GET(mux, "/a", sendJSON(200, map[string]any{"id": "1"}), doc.Route(openapi.RouteConfig{
		Responses: map[int]any{200: checkedTodo{}},
	}))

	ft := &fakeT{}
	h := openapitest.Check(ft, doc, mux)
	for range 2 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/a", nil))
	}

	want := `GET /a does not match its documentation:
  response 200: documented as openapitest_test.checkedTodo
    id: documented as integer, sent as string
    title: documented but not sent`
	if len(ft.errors) != 1 || ft.errors[0] != want {
		t.Errorf("got %q\nwant once: %q", ft.errors, want)
	}
}

func TestCheck_StopsWithTheTest(t *testing.T) {
	doc := openapi.NewSpec(openapi.Config{})
	mux := http.NewServeMux()
	kori.GET(mux, "/a", noContent, doc.Route(openapi.RouteConfig{Responses: map[int]any{200: nil}}))

	ft := &fakeT{}
	h := openapitest.Check(ft, doc, mux)
	for _, f := range ft.cleanups {
		f()
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/a", nil))
	if len(ft.errors) > 0 {
		t.Errorf("reported after the test ended: %q", ft.errors)
	}
}

func TestCheck_Envelopes(t *testing.T) {
	type envelope[T any] struct {
		Success bool `json:"success"`
		Data    T    `json:"data"`
	}
	type failure struct {
		Error string `json:"error"`
	}

	doc := openapi.NewSpec(openapi.Config{})
	doc.SetSuccessEnvelope(envelope[openapi.Data]{})
	doc.SetErrorEnvelope(failure{})
	doc.SetDefaultResponses(map[int]any{500: nil})

	mux := http.NewServeMux()
	api := kori.With(mux, kori.OnError(func(w http.ResponseWriter, _ *http.Request, err error) {
		_ = kori.JSON(w, 500, failure{err.Error()})
	}))
	cfg := openapi.RouteConfig{Responses: map[int]any{200: checkedTodo{}}}
	kori.GET(api, "/wrapped", sendJSON(200, envelope[checkedTodo]{Success: true}), doc.Route(cfg))
	kori.GET(api, "/bare", sendJSON(200, checkedTodo{}), doc.Route(cfg))
	kori.GET(api, "/raw", sendJSON(200, checkedTodo{}), doc.Route(openapi.RouteConfig{
		Responses: map[int]any{200: openapi.Raw(checkedTodo{})},
	}))
	kori.GET(api, "/error", func(http.ResponseWriter, *http.Request) error { return io.EOF }, doc.Route(cfg))
	kori.GET(mux, "/other-error", func(http.ResponseWriter, *http.Request) error { return io.EOF }, doc.Route(cfg))

	for path, reported := range map[string]bool{
		"/wrapped": false, "/bare": true, "/raw": false, "/error": false, "/other-error": true,
	} {
		ft := &fakeT{}
		openapitest.Check(ft, doc, mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		if (len(ft.errors) > 0) != reported {
			t.Errorf("%s: reported %q, want a report: %v", path, ft.errors, reported)
		}
	}
}

func TestCheck_GroupMiddlewareResponse(t *testing.T) {
	doc := openapi.NewSpec(openapi.Config{})
	mux := http.NewServeMux()
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			kori.HandleError(w, r, kori.Unauthorized("no"))
		})
	}
	authed := kori.Group(mux, "/api", deny)
	kori.GET(authed, "/me", noContent, doc.Route(openapi.RouteConfig{Responses: map[int]any{204: nil}}))

	ft := &fakeT{}
	openapitest.Check(ft, doc, mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/me", nil))
	if len(ft.errors) != 1 || !strings.Contains(ft.errors[0], "response 401: not documented") {
		t.Errorf("got %q", ft.errors)
	}
}

func TestCheck_TwoSpecs(t *testing.T) {
	public, internal := openapi.NewSpec(openapi.Config{}), openapi.NewSpec(openapi.Config{})
	mux := http.NewServeMux()
	kori.GET(mux, "/a", noContent,
		public.Route(openapi.RouteConfig{Responses: map[int]any{204: nil}}),
		internal.Route(openapi.RouteConfig{Responses: map[int]any{200: nil}}))

	for _, tc := range []struct {
		doc  *openapi.Spec
		want int
	}{{public, 0}, {internal, 1}} {
		ft := &fakeT{}
		openapitest.Check(ft, tc.doc, mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/a", nil))
		if len(ft.errors) != tc.want {
			t.Errorf("got %q, want %d reports", ft.errors, tc.want)
		}
	}
}

func TestCheck_RealServer(t *testing.T) {
	type upload struct {
		File *multipart.FileHeader `form:"file"`
	}

	doc := openapi.NewSpec(openapi.Config{})
	mux := http.NewServeMux()
	kori.GET(mux, "/events", func(w http.ResponseWriter, r *http.Request) error {
		sse, err := kori.NewSSEWriter(w)
		if err != nil {
			return err
		}
		return sse.SendData("hi")
	}, doc.Route(openapi.RouteConfig{Responses: map[int]any{200: nil}}))
	kori.POST(mux, "/files", bindThen(kori.BindMultipart, &upload{}, noContent), doc.Route(openapi.RouteConfig{
		Body: openapi.Multipart(upload{}), Responses: map[int]any{204: nil},
	}))
	kori.GET(mux, "/gzip", func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		defer zw.Close()
		return json.NewEncoder(zw).Encode(map[string]int{"id": 1})
	}, doc.Route(openapi.RouteConfig{Responses: map[int]any{200: checkedTodo{}}}))

	ft := &fakeT{}
	srv := httptest.NewServer(openapitest.Check(ft, doc, mux))

	res, err := http.Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(res.Body); string(body) != "data: hi\n\n" {
		t.Errorf("events = %q", body)
	}

	var body strings.Builder
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "a.txt")
	_, _ = fw.Write([]byte("a"))
	_ = mw.Close()
	if res, err = http.Post(srv.URL+"/files", mw.FormDataContentType(), strings.NewReader(body.String())); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 204 {
		t.Errorf("upload status = %d", res.StatusCode)
	}

	if _, err = http.Get(srv.URL + "/gzip"); err != nil {
		t.Fatal(err)
	}
	srv.Close()

	if len(ft.errors) != 1 || !strings.Contains(ft.errors[0], "title: documented but not sent") {
		t.Errorf("got %q, want only the gzip route reported", ft.errors)
	}
}

func TestCheck_NullStructPointers(t *testing.T) {
	type owner struct {
		Name string `json:"name"`
	}
	type documented struct {
		Owner  *owner   `json:"owner"`
		Author owner    `json:"author"`
		Team   []*owner `json:"team"`
	}
	type nullAuthor struct {
		Owner  *owner   `json:"owner"`
		Author *owner   `json:"author"`
		Team   []*owner `json:"team"`
	}

	for _, tc := range []struct {
		name    string
		handler kori.Handler
		want    []string
	}{
		{"nil pointer", sendJSON(200, documented{Team: []*owner{}}), nil},
		{"pointer with a value", sendJSON(200, documented{Owner: &owner{}, Team: []*owner{{}}}), nil},
		{"null in a non-pointer field", sendJSON(200, nullAuthor{Team: []*owner{}}), []string{"author: documented as object, sent as null"}},
		{"null in a list", sendJSON(200, documented{Team: []*owner{nil}}), []string{"team[]: documented as object, sent as null"}},
		{"null body", sendJSON(200, (*documented)(nil)), []string{"documented as object, sent as null"}},
		{"same nullability when bound", bindThen(kori.BindJSON, &documented{}, sendJSON(200, documented{Team: []*owner{}})), nil},
		{"other nullability when bound", bindThen(kori.BindJSON, &nullAuthor{}, sendJSON(200, documented{Team: []*owner{}})),
			[]string{"author: documented as object, read as object or null"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := openapi.NewSpec(openapi.Config{})
			mux := http.NewServeMux()
			kori.POST(mux, "/", tc.handler, doc.Route(openapi.RouteConfig{
				Body: documented{}, Responses: map[int]any{200: documented{}},
			}))

			ft := &fakeT{}
			openapitest.Check(ft, doc, mux).ServeHTTP(httptest.NewRecorder(),
				httptest.NewRequest("POST", "/", strings.NewReader(`{}`)))

			report := strings.Join(ft.errors, "\n")
			if tc.want == nil && report != "" {
				t.Errorf("unexpected report: %s", report)
			}
			for _, want := range tc.want {
				if !strings.Contains(report, want) {
					t.Errorf("report = %q, want %q", report, want)
				}
			}
		})
	}
}

func TestCheck_OmittedFields(t *testing.T) {
	type item struct {
		Name string `json:"name,omitempty" validate:"required"`
	}
	for _, tc := range []struct {
		name string
		body any
		want int
	}{
		{"optional in a response", nil, 0},
		{"required in a shared struct", item{}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := openapi.NewSpec(openapi.Config{})
			mux := http.NewServeMux()
			kori.POST(mux, "/", sendJSON(200, item{}), doc.Route(openapi.RouteConfig{
				Body: tc.body, Responses: map[int]any{200: item{}},
			}))

			ft := &fakeT{}
			openapitest.Check(ft, doc, mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil))
			if len(ft.errors) != tc.want {
				t.Errorf("got %q, want %d reports", ft.errors, tc.want)
			}
		})
	}
}

func TestCheck_RecursiveTypes(t *testing.T) {
	type node struct {
		Name     string  `json:"name"`
		Children []*node `json:"children,omitempty"`
		Parent   *node   `json:"parent"`
	}

	doc := openapi.NewSpec(openapi.Config{})
	mux := http.NewServeMux()
	kori.POST(mux, "/nodes", bindThen(kori.BindJSON, &node{}, sendJSON(200, node{Children: []*node{{}}})),
		doc.Route(openapi.RouteConfig{Body: node{}, Responses: map[int]any{200: node{}}}))

	ft := &fakeT{}
	openapitest.Check(ft, doc, mux).ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest("POST", "/nodes", strings.NewReader(`{"name":"a"}`)))
	if len(ft.errors) > 0 {
		t.Errorf("unexpected report: %q", ft.errors)
	}
}
