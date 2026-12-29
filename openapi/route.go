package openapi

import (
	"cmp"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/douglasmai4/kori"
	"github.com/douglasmai4/kori/internal/contract"
	"github.com/douglasmai4/kori/openapi/internal/drift"
)

// RouteConfig configures the OpenAPI operation for a route.
//
// Body is documented as JSON. Wrap it in Form or Multipart for handlers that
// use kori.BindForm or kori.BindMultipart.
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
		path, constraints := specPath(ri.Pattern)
		cfg := s.withDefaults(ri, cfg)
		op := s.buildOperation(ri.Method, path, cfg)
		applyConstraints(op.Parameters, constraints)

		docs, _ := ri.Value(contract.DocsKey{}).([]any)
		ri.Set(contract.DocsKey{}, append(slices.Clip(docs), &routeDocs{spec: s, method: ri.Method, path: path, cfg: cfg, op: op}))

		s.mu.Lock()
		defer s.mu.Unlock()

		if s.paths[path] == nil {
			s.paths[path] = make(pathItem)
		}
		s.paths[path][strings.ToLower(ri.Method)] = op
	}
}

// specPath converts a route pattern to an OpenAPI path and returns the regex
// constraints of its parameters by name. It drops the router syntax that
// OpenAPI lacks: host, "{$}", "{name...}" and Chi's "{name:regex}". Chi's
// trailing "*" becomes "{*}", matching the `path:"*"` tag that reads it.
func specPath(pattern string) (string, map[string]string) {
	if i := strings.IndexByte(pattern, '/'); i > 0 {
		pattern = pattern[i:]
	}

	var path strings.Builder
	constraints := map[string]string{}

	for {
		before, rest, found := strings.Cut(pattern, "{")
		path.WriteString(before)
		if !found {
			break
		}

		end := closingBrace(rest)
		name, regex, _ := strings.Cut(rest[:end], ":")
		name = strings.TrimSuffix(name, "...")
		if name != "$" {
			path.WriteString("{" + name + "}")
		}
		if regex != "" {
			constraints[name] = regex
		}
		pattern = strings.TrimPrefix(rest[end:], "}")
	}

	out := path.String()
	if prefix, ok := strings.CutSuffix(out, "*"); ok {
		out = prefix + "{*}"
	}
	return out, constraints
}

// closingBrace returns the index in s of the brace closing one opened just
// before s, or len(s) if there is none.
func closingBrace(s string) int {
	depth := 1
	for i := range len(s) {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// applyConstraints documents route regexes as the pattern of string path
// parameters, with the anchors Chi adds when matching.
func applyConstraints(params []Parameter, constraints map[string]string) {
	for _, p := range params {
		regex, ok := constraints[p.Name]
		if !ok || p.In != "path" || p.Schema.Type != "string" {
			continue
		}
		p.Schema.Pattern = "^" + strings.TrimSuffix(strings.TrimPrefix(regex, "^"), "$") + "$"
	}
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
		op.RequestBody = s.requestBody(cfg.Body)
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

			if mediaType, schema := s.responseContent(status, body); mediaType != "" {
				resp.Content = map[string]MediaType{mediaType: {Schema: schema}}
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

// responseContent resolves the documented body of a response, applying the
// success and error envelopes configured on the spec. The media type is empty
// when the response has no body, and the schema is nil when only the media type
// is known.
func (s *Spec) responseContent(status int, body any) (string, *Schema) {
	s.mu.RLock()
	success, failure := s.successEnvelope, s.errorEnvelope
	s.mu.RUnlock()

	b := unwrapBody(body)
	if b.raw || b.mediaType != "" && !drift.IsJSON(b.mediaType) {
		success, failure = envelope{}, envelope{}
	}

	t := derefType(reflect.TypeOf(b.v))
	switch {
	case t == nil && status >= 400 && failure.typ != nil:
		return cmp.Or(b.mediaType, failure.mediaType, jsonMediaType), s.reg.schemaFor(failure.typ)
	case t == nil:
		return b.mediaType, nil
	case success.typ != nil && status >= 200 && status < 300:
		return cmp.Or(b.mediaType, success.mediaType, jsonMediaType), s.reg.envelopeSchema(success.typ, t)
	}
	return cmp.Or(b.mediaType, jsonMediaType), s.reg.schemaFor(t)
}
