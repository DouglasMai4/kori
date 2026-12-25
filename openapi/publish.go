package openapi

import (
	"maps"
	"slices"
	"strings"
)

// A component has a single list of required fields, but the word means two
// things: in a request, what the client must send, which comes from the
// `validate` tag; in a response, what is always present, which comes from the
// `json` tag. Components that a request uses follow the first rule, since the
// second would reject valid requests. The others follow the second.

// published returns the operations and components as they appear in the spec.
// The caller must hold s.mu.
func (s *Spec) published() (map[string]pathItem, map[string]*Schema) {
	s.reg.mu.Lock()
	components := maps.Clone(s.reg.schemas)
	s.reg.mu.Unlock()

	inRequest := make(map[string]bool)
	paths := make(map[string]pathItem, len(s.paths))
	for path, item := range s.paths {
		paths[path] = make(pathItem, len(item))
		for method, op := range item {
			for _, p := range op.Parameters {
				collectRefs(p.Schema, components, inRequest)
			}
			if op.RequestBody != nil {
				for _, media := range op.RequestBody.Content {
					collectRefs(media.Schema, components, inRequest)
				}
			}
			paths[path][method] = sentOperation(op)
		}
	}

	for name, schema := range components {
		if !inRequest[name] {
			components[name] = sentSchema(schema)
		}
	}
	return paths, components
}

// collectRefs adds to found the names of the components that s refers to,
// directly or through other components.
func collectRefs(s *Schema, components map[string]*Schema, found map[string]bool) {
	if s == nil {
		return
	}
	if name, ok := strings.CutPrefix(s.Ref, "#/components/schemas/"); ok {
		if !found[name] {
			found[name] = true
			collectRefs(components[name], components, found)
		}
		return
	}
	for _, prop := range s.Properties {
		collectRefs(prop, components, found)
	}
	for _, option := range s.AnyOf {
		collectRefs(option, components, found)
	}
	collectRefs(s.Items, components, found)
	if values, ok := s.AdditionalProperties.(*Schema); ok {
		collectRefs(values, components, found)
	}
}

func sentOperation(op *Operation) *Operation {
	out := *op
	out.Responses = make(Responses, len(op.Responses))
	for status, res := range op.Responses {
		sent := *res
		sent.Content = maps.Clone(res.Content)
		for mediaType, media := range sent.Content {
			media.Schema = sentSchema(media.Schema)
			sent.Content[mediaType] = media
		}
		out.Responses[status] = &sent
	}
	return &out
}

// sentSchema returns a copy of s that requires the fields a response always
// has, also in the schemas inlined in it.
func sentSchema(s *Schema) *Schema {
	if s == nil || s.Ref != "" {
		return s
	}

	out := *s
	if !s.customJSON {
		out.Required = slices.Clone(s.alwaysSent)
	}
	if s.Properties != nil {
		out.Properties = make(map[string]*Schema, len(s.Properties))
		for name, prop := range s.Properties {
			out.Properties[name] = sentSchema(prop)
		}
	}
	out.Items = sentSchema(s.Items)
	if values, ok := s.AdditionalProperties.(*Schema); ok {
		out.AdditionalProperties = sentSchema(values)
	}
	return &out
}
