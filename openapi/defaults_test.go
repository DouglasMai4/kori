package openapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/douglasmai4/kori"
)

type envSuccess[T any] struct {
	Success bool `json:"success"`
	Data    T    `json:"data"`
}

type envError struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type todo struct {
	ID int `json:"id"`
}

func noop(w http.ResponseWriter, r *http.Request) error { return nil }

func TestDefaults_Precedence(t *testing.T) {
	s := NewSpec(Config{})
	s.SetDefaultResponses(map[int]any{500: nil, 401: &createReq{}})
	r := http.NewServeMux()
	g := kori.With(r,
		s.Responses(map[int]any{401: nil, 403: nil}),
		s.Security(Require("bearer")),
	)
	kori.GET(g, "/a", noop, s.Route(RouteConfig{Responses: map[int]any{403: &createResp{}}}))
	kori.GET(r, "/b", noop, s.Route(RouteConfig{}))
	kori.GET(g, "/c", noop, s.Route(RouteConfig{NoSecurity: true}))

	a := s.paths["/a"]["get"]
	for _, code := range []string{"500", "401", "403"} {
		if a.Responses[code] == nil {
			t.Fatalf("/a missing response %s", code)
		}
	}
	if a.Responses["401"].Content != nil {
		t.Error("group 401 (nil body) should override global 401 body")
	}
	if a.Responses["403"].Content == nil {
		t.Error("route 403 body should override group 403")
	}
	if len(a.Security) != 1 || a.Security[0]["bearer"] == nil {
		t.Errorf("/a Security = %v, want bearer", a.Security)
	}

	b := s.paths["/b"]["get"]
	if b.Responses["403"] != nil || b.Responses["500"] == nil || b.Security != nil {
		t.Errorf("/b should only get global defaults, got %v / %v", b.Responses, b.Security)
	}
	if c := s.paths["/c"]["get"]; c.Security == nil || len(c.Security) != 0 {
		t.Errorf("/c NoSecurity should win, got %v", c.Security)
	}
}

func TestDefaults_GroupsDoNotShareState(t *testing.T) {
	s := NewSpec(Config{})
	r := http.NewServeMux()
	base := kori.With(r, s.Responses(map[int]any{401: nil}))
	_ = kori.With(base, s.Responses(map[int]any{403: nil}))
	kori.GET(base, "/x", noop, s.Route(RouteConfig{}))
	if s.paths["/x"]["get"].Responses["403"] != nil {
		t.Error("child group defaults leaked into parent")
	}
}

func TestEnvelope_WrapsSuccessAndErrors(t *testing.T) {
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(envSuccess[Data]{})
	s.SetErrorEnvelope(&envError{})

	op := s.buildOperation("GET", "/todos", RouteConfig{Responses: map[int]any{
		200: []todo{},
		201: &todo{},
		204: nil,
		401: nil,
		404: &createResp{},
	}})

	ref := func(code string) string { return op.Responses[code].Content["application/json"].Schema.Ref }
	if got := ref("200"); got != "#/components/schemas/envSuccess_ListTodo" {
		t.Errorf("200 ref = %q", got)
	}
	if got := ref("201"); got != "#/components/schemas/envSuccess_todo" {
		t.Errorf("201 ref = %q", got)
	}
	if op.Responses["204"].Content != nil {
		t.Error("204 nil body should have no content")
	}
	if got := ref("401"); got != "#/components/schemas/envError" {
		t.Errorf("401 ref = %q", got)
	}
	if got := ref("404"); got != "#/components/schemas/createResp" {
		t.Errorf("404 explicit body ref = %q", got)
	}

	list := s.reg.schemas["envSuccess_ListTodo"]
	if list == nil || list.Properties["data"].Type != "array" ||
		list.Properties["data"].Items.Ref != "#/components/schemas/todo" {
		t.Errorf("envSuccess_ListTodo data = %+v", list)
	}
	if list.Properties["success"] == nil {
		t.Error("envelope should keep its other fields")
	}
}

func TestContentType(t *testing.T) {
	const problemJSON = "application/problem+json"

	s := NewSpec(Config{})
	s.SetSuccessEnvelope(ContentType("application/vnd.api+json", envSuccess[Data]{}))
	s.SetErrorEnvelope(ContentType(problemJSON, envError{}))
	s.SetDefaultResponses(map[int]any{500: nil})

	r := http.NewServeMux()
	g := kori.With(r, s.Responses(map[int]any{401: ContentType("application/json", nil)}))
	kori.GET(g, "/", noop, s.Route(RouteConfig{Responses: map[int]any{
		200: todo{},
		201: ContentType("application/json", todo{}),
		202: ContentType("text/csv", ""),
		203: ContentType("application/hal+json", Raw(todo{})),
		206: Raw(ContentType("application/pdf", nil)),
		404: ContentType("text/plain", nil),
		409: todo{},
		410: ContentType(problemJSON, todo{}),
		422: Raw(nil),
	}}))

	paths, _ := s.published()
	responses := paths["/"]["get"].Responses
	for status, want := range map[string]string{
		"200": "application/vnd.api+json envSuccess_todo",
		"201": "application/json envSuccess_todo",
		"202": "text/csv string",
		"203": "application/hal+json todo",
		"206": "application/pdf",
		"401": "application/json envError",
		"404": "text/plain",
		"409": "application/json todo",
		"410": problemJSON + " todo",
		"422": "",
		"500": problemJSON + " envError",
	} {
		var got string
		for mediaType, content := range responses[status].Content {
			got += mediaType
			if s := content.Schema; s != nil && s.Ref != "" {
				got += " " + strings.TrimPrefix(s.Ref, "#/components/schemas/")
			} else if s != nil {
				got += fmt.Sprint(" ", s.Type)
			}
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", status, got, want)
		}
	}
}

func TestEnvelope_MapPayload(t *testing.T) {
	type byKey[T any] struct {
		Items map[string]T `json:"items"`
	}
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(byKey[Data]{})
	s.buildOperation("GET", "/todos", RouteConfig{Responses: map[int]any{200: &todo{}}})

	items, ok := s.reg.schemas["byKey_todo"].Properties["items"].AdditionalProperties.(*Schema)
	if !ok || items.Ref != "#/components/schemas/todo" {
		t.Errorf("items value schema = %+v, want $ref to todo", items)
	}
}

func TestEnvelope_NullablePayload(t *testing.T) {
	type maybe[T any] struct {
		Data *T `json:"data"`
	}
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(maybe[Data]{})
	s.buildOperation("GET", "/", RouteConfig{Responses: map[int]any{200: &todo{}}})

	data := s.reg.schemas["maybe_todo"].Properties["data"]
	if len(data.AnyOf) != 2 || data.AnyOf[0].Ref != "#/components/schemas/todo" || data.AnyOf[1].Type != "null" {
		t.Errorf("data = %+v, want todo or null", data)
	}
}

func TestEnvelope_Raw(t *testing.T) {
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(envSuccess[Data]{})
	op := s.buildOperation("GET", "/health", RouteConfig{Responses: map[int]any{200: Raw(&todo{})}})
	if got := op.Responses["200"].Content["application/json"].Schema.Ref; got != "#/components/schemas/todo" {
		t.Errorf("Raw ref = %q, want todo", got)
	}
}

func TestEnvelope_RawNil(t *testing.T) {
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(envSuccess[Data]{})
	s.SetErrorEnvelope(envError{})
	op := s.buildOperation("GET", "/health", RouteConfig{Responses: map[int]any{200: Raw(nil), 404: Raw(nil), 500: nil}})
	for _, status := range []string{"200", "404"} {
		if got := op.Responses[status].Content; got != nil {
			t.Errorf("%s content = %v, want none", status, got)
		}
	}
	if op.Responses["500"].Content == nil {
		t.Error("500 declared as nil should keep the error envelope")
	}
}

func TestEnvelope_NameMatchesGenericInstantiation(t *testing.T) {
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(envSuccess[Data]{})
	s.buildOperation("GET", "/a", RouteConfig{Responses: map[int]any{200: &todo{}}})
	s.buildOperation("GET", "/b", RouteConfig{Responses: map[int]any{400: &envSuccess[todo]{}}})
	if len(s.reg.schemas) != 2 { // envSuccess_todo + todo
		t.Errorf("schemas = %v, want envelope and generic to share a name", keys(s.reg.schemas))
	}
}

func keys[M ~map[string]V, V any](m M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
