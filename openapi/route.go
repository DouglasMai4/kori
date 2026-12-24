package openapi

import (
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/douglasmai4/kori"
)

// RouteConfig configures the OpenAPI operation for a route.
type RouteConfig struct {
	OperationID string
	Summary     string
	Description string
	Tags        []string
	Deprecated  bool
	Params      any
	Body        any
	Responses   map[int]any
	Security    []SecurityRequirement
	NoSecurity  bool
}

// Route returns an Option that registers the route in the OpenAPI spec.
//
//	kori.GET(r, "/todos", listTodos, doc.Route(openapi.RouteConfig{
//	    Summary: "List all todos",
//	    Params:  &ListParams{},
//	    Responses: map[int]any{200: &TodoList{}},
//	}))
func (s *Spec) Route(cfg RouteConfig) kori.Option {
	return func(ri *kori.RouteInfo) {
		path := specPath(ri.Pattern)
		op := s.buildOperation(ri.Method, path, s.withDefaults(ri, cfg))

		s.mu.Lock()
		defer s.mu.Unlock()

		if s.paths[path] == nil {
			s.paths[path] = make(pathItem)
		}
		s.paths[path][strings.ToLower(ri.Method)] = op
	}
}

// specPath converts a route pattern to an OpenAPI path, dropping the
// http.ServeMux syntax that OpenAPI lacks: host, "{$}" and "{name...}".
func specPath(pattern string) string {
	if i := strings.IndexByte(pattern, '/'); i > 0 {
		pattern = pattern[i:]
	}
	pattern = strings.TrimSuffix(pattern, "{$}")
	return strings.ReplaceAll(pattern, "...}", "}")
}

func (s *Spec) buildOperation(method, pattern string, cfg RouteConfig) *Operation {
	opID := cfg.OperationID
	if opID == "" {
		opID = generateOperationID(method, pattern)
	}

	op := &Operation{
		OperationID: opID,
		Summary:     cfg.Summary,
		Description: cfg.Description,
		Tags:        cfg.Tags,
		Deprecated:  cfg.Deprecated,
		Responses:   make(Responses),
	}

	if cfg.Params != nil {
		op.Parameters = extractParams(cfg.Params, s.reg)
	}

	if cfg.Body != nil && bodyAllowed(method) {
		t := reflect.TypeOf(cfg.Body)
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		bodySchema := s.reg.schemaFor(t)
		op.RequestBody = &RequestBody{
			Required: true,
			Content: map[string]MediaType{
				"application/json": {Schema: bodySchema},
			},
		}
	}

	if len(cfg.Responses) == 0 {
		op.Responses["default"] = &Response{Description: "Response"}
	} else {
		for status, body := range cfg.Responses {
			key := strconv.Itoa(status)
			desc := http.StatusText(status)
			if desc == "" {
				desc = key
			}
			resp := &Response{Description: desc}

			if schema := s.responseSchema(status, body); schema != nil {
				resp.Content = map[string]MediaType{
					"application/json": {Schema: schema},
				}
			}

			op.Responses[key] = resp
		}
	}

	switch {
	case cfg.NoSecurity:
		op.Security = []SecurityRequirement{}
	case cfg.Security != nil:
		op.Security = cfg.Security
	}

	return op
}

func bodyAllowed(method string) bool {
	switch strings.ToUpper(method) {
	case "GET", "HEAD", "DELETE", "OPTIONS", "TRACE":
		return false
	}
	return true
}

// responseSchema resolves the documented body of a response, applying the
// success and error envelopes configured on the spec. It returns nil when the
// response has no body.
func (s *Spec) responseSchema(status int, body any) *Schema {
	s.mu.RLock()
	success, errBody := s.successEnvelope, s.errorEnvelope
	s.mu.RUnlock()

	if raw, ok := body.(rawBody); ok {
		body, success = raw.v, nil
	}

	if body == nil {
		if status >= 400 && errBody != nil {
			return s.reg.schemaFor(derefType(reflect.TypeOf(errBody)))
		}
		return nil
	}

	t := derefType(reflect.TypeOf(body))
	if success != nil && status >= 200 && status < 300 {
		return s.reg.envelopeSchema(success, t)
	}
	return s.reg.schemaFor(t)
}
