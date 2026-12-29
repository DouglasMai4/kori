package openapi

import (
	"cmp"
	"maps"
	"reflect"

	"github.com/douglasmai4/kori"
)

type defaultsKey struct{}

// routeDefaults holds documentation defaults attached to a route by options
// that run before Route, typically through kori.With on a group.
type routeDefaults struct {
	responses map[int]any
	security  []SecurityRequirement
}

func defaultsOf(ri *kori.RouteInfo) *routeDefaults {
	d, _ := ri.Value(defaultsKey{}).(*routeDefaults)
	if d == nil {
		return &routeDefaults{}
	}
	// Copy so routes sharing a group never share mutable state.
	return &routeDefaults{responses: maps.Clone(d.responses), security: d.security}
}

// Responses returns an Option that adds default responses to every documented
// route it applies to. Attach it to a group with kori.With; responses declared
// in RouteConfig take precedence. A nil body uses the error envelope for
// 4xx/5xx statuses (see SetErrorEnvelope); Raw(nil) documents no body.
//
//	authed := kori.With(r, kori.Use(auth), doc.Responses(map[int]any{401: nil}))
func (s *Spec) Responses(m map[int]any) kori.Option {
	return func(ri *kori.RouteInfo) {
		d := defaultsOf(ri)
		if d.responses == nil {
			d.responses = make(map[int]any, len(m))
		}
		maps.Copy(d.responses, m)
		ri.Set(defaultsKey{}, d)
	}
}

// Security returns an Option that sets the default security requirements of
// every documented route it applies to. RouteConfig.Security and
// RouteConfig.NoSecurity take precedence.
func (s *Spec) Security(reqs ...SecurityRequirement) kori.Option {
	return func(ri *kori.RouteInfo) {
		d := defaultsOf(ri)
		d.security = reqs
		ri.Set(defaultsKey{}, d)
	}
}

// SetDefaultResponses adds responses to every documented route, e.g. a 500.
// Group defaults (Responses) and RouteConfig.Responses take precedence.
func (s *Spec) SetDefaultResponses(m map[int]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultResponses = maps.Clone(m)
}

// Data is the placeholder for the payload in an envelope template.
// See SetSuccessEnvelope.
type Data struct{}

var dataType = reflect.TypeFor[Data]()

// SetSuccessEnvelope wraps every 2xx response body in the given template.
// The template is an instance of your envelope type with Data as the payload:
//
//	type SuccessResponse[T any] struct {
//	    Success bool `json:"success"`
//	    Data    T    `json:"data"`
//	}
//
//	doc.SetSuccessEnvelope(SuccessResponse[openapi.Data]{})
//
// A route returning *Todo is then documented as SuccessResponse_Todo.
// Use Raw to opt a single response out.
func (s *Spec) SetSuccessEnvelope(template any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.successEnvelope = newEnvelope(template)
}

// SetErrorEnvelope sets the body documented for 4xx/5xx responses declared
// with a nil body, e.g. map[int]any{401: nil}. It should match what your
// kori.ErrorHandler writes. Wrap it in ContentType if that is not
// application/json:
//
//	doc.SetErrorEnvelope(openapi.ContentType("application/problem+json", Problem{}))
func (s *Spec) SetErrorEnvelope(body any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errorEnvelope = newEnvelope(body)
}

type envelope struct {
	typ       reflect.Type
	mediaType string
}

func newEnvelope(template any) envelope {
	b := unwrapBody(template)
	return envelope{derefType(reflect.TypeOf(b.v)), b.mediaType}
}

type typedBody struct {
	v         any
	mediaType string
}

// ContentType documents a response body with a media type other than
// application/json. It works in every place that takes a response body, and in
// SetSuccessEnvelope and SetErrorEnvelope.
//
//	Responses: map[int]any{
//	    200: openapi.ContentType("text/csv", ""),
//	    409: openapi.ContentType("application/problem+json", Problem{}),
//	}
//
// The envelopes apply only to JSON media types, including those that end in
// +json. A nil body with no envelope documents the media type without a schema,
// as for files.
func ContentType(mediaType string, body any) any { return typedBody{body, mediaType} }

type rawBody struct{ v any }

// Raw opts a response out of the envelopes: its body is documented as is, and
// Raw(nil) documents a response without a body, even for 4xx and 5xx.
//
//	Responses: map[int]any{200: openapi.Raw(&Health{}), 404: openapi.Raw(nil)}
func Raw(body any) any { return rawBody{body} }

type responseBody struct {
	v         any
	mediaType string // empty if not set
	raw       bool
}

// unwrapBody removes ContentType and Raw, which can be combined in any order.
func unwrapBody(body any) responseBody {
	var out responseBody
	for {
		switch b := body.(type) {
		case typedBody:
			out.mediaType = cmp.Or(out.mediaType, b.mediaType)
			body = b.v
		case rawBody:
			out.raw = true
			body = b.v
		default:
			out.v = body
			return out
		}
	}
}

// withDefaults merges global and route defaults into cfg.
// Precedence: SetDefaultResponses < group defaults < RouteConfig.
func (s *Spec) withDefaults(ri *kori.RouteInfo, cfg RouteConfig) RouteConfig {
	d := defaultsOf(ri)

	s.mu.RLock()
	global := s.defaultResponses
	s.mu.RUnlock()

	if len(global) > 0 || len(d.responses) > 0 {
		merged := make(map[int]any, len(global)+len(d.responses)+len(cfg.Responses))
		maps.Copy(merged, global)
		maps.Copy(merged, d.responses)
		maps.Copy(merged, cfg.Responses)
		cfg.Responses = merged
	}

	if cfg.Security == nil && !cfg.NoSecurity && d.security != nil {
		cfg.Security = d.security
	}

	return cfg
}

func derefType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}
