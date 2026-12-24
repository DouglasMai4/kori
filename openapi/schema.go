package openapi

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/douglasmai4/kori/internal/rules"
)

type registry struct {
	mu         sync.Mutex
	schemas    map[string]*Schema
	inProgress map[reflect.Type]bool
}

func newRegistry() *registry {
	return &registry{
		schemas:    make(map[string]*Schema),
		inProgress: make(map[reflect.Type]bool),
	}
}

func (r *registry) schemaFor(t reflect.Type) *Schema {
	nullable := false
	if t.Kind() == reflect.Pointer {
		nullable = true
		t = t.Elem()
	}

	s := wellKnownSchema(t)

	if s == nil {
		switch t.Kind() {
		case reflect.String:
			s = &Schema{Type: "string"}

		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
			s = &Schema{Type: "integer", Format: "int32"}
		case reflect.Int64:
			s = &Schema{Type: "integer", Format: "int64"}

		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			s = &Schema{Type: "integer", Format: "int64"}

		case reflect.Float32:
			s = &Schema{Type: "number", Format: "float"}
		case reflect.Float64:
			s = &Schema{Type: "number", Format: "double"}

		case reflect.Bool:
			s = &Schema{Type: "boolean"}

		case reflect.Slice, reflect.Array:
			items := r.schemaFor(t.Elem())
			s = &Schema{Type: "array", Items: items}

		case reflect.Map:
			s = &Schema{Type: "object", AdditionalProperties: true}

		case reflect.Struct:
			s = r.structSchema(t)

		case reflect.Interface:
			s = &Schema{}

		default:
			s = &Schema{Type: "string"}
		}
	} // end if s == nil

	if nullable && s != nil && s.Ref == "" {
		if typStr, ok := s.Type.(string); ok && typStr != "" {
			s.Type = []string{typStr, "null"}
		}
	}

	return s
}

func (r *registry) structSchema(t reflect.Type) *Schema {
	name := t.Name()
	if name == "" {
		return r.buildStructFields(t)
	}

	safeName := sanitizeSchemaName(name)

	r.mu.Lock()
	if r.inProgress[t] {
		r.mu.Unlock()
		return &Schema{Ref: "#/components/schemas/" + safeName}
	}
	if _, already := r.schemas[safeName]; already {
		r.mu.Unlock()
		return &Schema{Ref: "#/components/schemas/" + safeName}
	}
	r.inProgress[t] = true
	r.mu.Unlock()

	s := r.buildStructFields(t)

	r.mu.Lock()
	r.schemas[safeName] = s
	delete(r.inProgress, t)
	r.mu.Unlock()

	return &Schema{Ref: "#/components/schemas/" + safeName}
}

// envelopeSchema registers the envelope template with its Data placeholder
// replaced by payload, named like the equivalent generic instantiation
// (SuccessResponse[openapi.Data] + Todo -> SuccessResponse_Todo).
func (r *registry) envelopeSchema(template, payload reflect.Type) *Schema {
	name := template.Name()
	if open := strings.IndexByte(name, '['); open >= 0 {
		name = name[:open]
	}
	safeName := name + "_" + sanitizeTypeArg(payload.String())
	ref := &Schema{Ref: "#/components/schemas/" + safeName}

	r.mu.Lock()
	if _, already := r.schemas[safeName]; already {
		r.mu.Unlock()
		return ref
	}
	r.mu.Unlock()

	s := r.buildStructFieldsWith(template, map[reflect.Type]reflect.Type{dataType: payload})

	r.mu.Lock()
	r.schemas[safeName] = s
	r.mu.Unlock()

	return ref
}

func (r *registry) buildStructFields(t reflect.Type) *Schema {
	return r.buildStructFieldsWith(t, nil)
}

// buildStructFieldsWith builds a struct schema, replacing field types found
// in subst (directly or behind a pointer or slice).
func (r *registry) buildStructFieldsWith(t reflect.Type, subst map[reflect.Type]reflect.Type) *Schema {
	s := &Schema{
		Type:       "object",
		Properties: make(map[string]*Schema),
	}

	for field := range t.Fields() {
		field := field

		if !field.IsExported() && !field.Anonymous {
			continue
		}

		if field.Anonymous {
			ft := field.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				embedded := r.buildStructFieldsWith(ft, subst)
				maps.Copy(s.Properties, embedded.Properties)
				s.Required = append(s.Required, embedded.Required...)
			}
			continue
		}

		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}

		propSchema := r.schemaFor(substitute(field.Type, subst))

		applyFieldTags(propSchema, field)

		s.Properties[jsonName] = propSchema

		if isRequired(field) {
			s.Required = append(s.Required, jsonName)
		}
	}

	if len(s.Properties) == 0 {
		s.Properties = nil
	}
	if len(s.Required) == 0 {
		s.Required = nil
	}

	return s
}

func applyFieldTags(s *Schema, field reflect.StructField) {
	if s.Ref != "" {
		return
	}

	if doc := field.Tag.Get("doc"); doc != "" {
		s.Description = doc
	}

	if ex := field.Tag.Get("example"); ex != "" {
		s.Example = parseExampleValue(ex, baseKind(field.Type))
	}

	enrichFromValidate(s, field.Tag.Get("validate"), field.Type)
}

// enrichFromValidate documents the `validate` tag of a field of type t. Rules
// without an OpenAPI equivalent are left out.
func enrichFromValidate(s *Schema, tag string, t reflect.Type) {
	parsed, err := rules.Parse(tag)
	if err != nil {
		return
	}
	enrichFromRules(s, parsed, t)
}

func enrichFromRules(s *Schema, tag *rules.Tag, t reflect.Type) {
	if s == nil || s.Ref != "" {
		return
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	for _, rule := range tag.Rules {
		switch rule.Name {
		case "email":
			s.Format = "email"
		case "uuid", "uuid3", "uuid4", "uuid5":
			s.Format = "uuid"
		case "url", "uri", "http_url":
			s.Format = "uri"
		case "ipv4", "ipv6":
			s.Format = rule.Name
		case "datetime":
			switch rule.Param {
			case time.RFC3339, time.RFC3339Nano:
				s.Format = "date-time"
			case time.DateOnly:
				s.Format = "date"
			}
		case "oneof":
			s.Enum = enumValues(rules.Fields(rule.Param), t.Kind())
		case "unique":
			s.UniqueItems = t.Kind() == reflect.Slice || t.Kind() == reflect.Array
		case "min", "max", "len", "gt", "gte", "lt", "lte":
			applyLimit(s, rule, t.Kind())
		}
	}

	if tag.Dive && s.Items != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
		enrichFromRules(s.Items, tag.Elem, t.Elem())
	}
}

// applyLimit documents a limit on the value of a number, the length of a
// string, or the number of items of a list.
func applyLimit(s *Schema, rule rules.Rule, kind reflect.Kind) {
	if isNumericKind(kind) {
		n, err := strconv.ParseFloat(rule.Param, 64)
		if err != nil {
			return
		}
		switch rule.Name {
		case "min", "gte":
			s.Minimum = &n
		case "max", "lte":
			s.Maximum = &n
		case "gt":
			s.ExclusiveMinimum = &n
		case "lt":
			s.ExclusiveMaximum = &n
		case "len":
			s.Minimum, s.Maximum = &n, &n
		}
		return
	}

	var lower, upper **int
	switch kind {
	case reflect.String:
		lower, upper = &s.MinLength, &s.MaxLength
	case reflect.Slice, reflect.Array:
		lower, upper = &s.MinItems, &s.MaxItems
	default:
		return
	}

	n, err := strconv.Atoi(rule.Param)
	if err != nil {
		return
	}
	switch rule.Name {
	case "gt":
		n++
	case "lt":
		n--
	}
	if n < 0 {
		return
	}
	switch rule.Name {
	case "min", "gte", "gt":
		*lower = &n
	case "max", "lte", "lt":
		*upper = &n
	case "len":
		*lower, *upper = &n, &n
	}
}

func enumValues(options []string, kind reflect.Kind) []any {
	values := make([]any, len(options))
	for i, option := range options {
		values[i] = parseExampleValue(option, kind)
	}
	return values
}

func jsonFieldName(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "" {
		return f.Name
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		return f.Name
	}
	return name
}

func isRequired(f reflect.StructField) bool {
	if f.Type.Kind() == reflect.Pointer {
		return false
	}
	tag, err := rules.Parse(f.Tag.Get("validate"))
	return err == nil && slices.ContainsFunc(tag.Rules, func(r rules.Rule) bool { return r.Name == "required" })
}

func baseKind(t reflect.Type) reflect.Kind {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind()
}

func isNumericKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// wellKnownSchemas maps "<pkg-path>.<type-name>" to a fixed OpenAPI schema
// for types whose Go struct representation does not reflect their wire format.
// Keys follow the pattern returned by reflect.Type.PkgPath() + "." + Name().
var wellKnownSchemas = map[string]*Schema{
	// Standard library
	"time.Time":                {Type: "string", Format: "date-time"},
	"net/url.URL":              {Type: "string", Format: "uri"},
	"net.IP":                   {Type: "string", Format: "ipv4"},
	"encoding/json.RawMessage": {},
	// Since Go 1.26, json.RawMessage is an alias of jsontext.Value.
	"encoding/json/jsontext.Value": {},

	// github.com/google/uuid
	"github.com/google/uuid.UUID": {Type: "string", Format: "uuid"},
}

// wellKnownSchema returns a fresh copy of the pre-defined schema for t if one
// exists, or nil if t should be reflected normally.
func wellKnownSchema(t reflect.Type) *Schema {
	key := t.PkgPath() + "." + t.Name()
	if tmpl, ok := wellKnownSchemas[key]; ok {
		s := *tmpl
		return &s
	}
	return nil
}

// sanitizeSchemaName converts a Go type name into a valid OpenAPI component
// name (matching ^[a-zA-Z0-9._-]+$). Generic instantiations drop package
// paths but keep the shape of each type argument, so distinct instantiations
// never collide:
//
//	SuccessResponse[pkg.HomeResponse]   -> SuccessResponse_HomeResponse
//	Paginated[[]pkg.Item]               -> Paginated_ListItem
//	Wrap[map[string]pkg.Item]           -> Wrap_MapString_Item
func sanitizeSchemaName(name string) string {
	open := strings.IndexByte(name, '[')
	if open < 0 {
		return name
	}
	var b strings.Builder
	b.WriteString(name[:open])
	for _, arg := range splitTypeArgs(name[open+1 : matchingBracket(name, open)]) {
		b.WriteByte('_')
		b.WriteString(sanitizeTypeArg(arg))
	}
	return b.String()
}

// sanitizeTypeArg renders a single generic type argument as an identifier.
func sanitizeTypeArg(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return ""
	case s[0] == '*':
		return sanitizeTypeArg(s[1:])
	case strings.HasPrefix(s, "map["):
		end := matchingBracket(s, 3)
		key := sanitizeTypeArg(s[4:end])
		return "Map" + capitalize(key) + "_" + sanitizeTypeArg(s[end+1:])
	case s[0] == '[':
		end := matchingBracket(s, 0)
		return "List" + capitalize(sanitizeTypeArg(s[end+1:]))
	}

	base, rest := s, ""
	if open := strings.IndexByte(s, '['); open >= 0 {
		base, rest = s[:open], s[open:]
	}
	if dot := strings.LastIndex(base, "."); dot >= 0 {
		base = base[dot+1:]
	}
	if rest == "" {
		return base
	}
	return sanitizeSchemaName(base + rest)
}

func matchingBracket(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s) - 1
}

// splitTypeArgs splits a generic argument list on top-level commas.
func splitTypeArgs(s string) []string {
	var args []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, s[start:i])
				start = i + 1
			}
		}
	}
	return append(args, s[start:])
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func parseExampleValue(raw string, kind reflect.Kind) any {
	switch {
	case isNumericKind(kind):
		if n, err := strconv.ParseFloat(raw, 64); err == nil {
			if n == float64(int64(n)) {
				return int64(n)
			}
			return n
		}
	case kind == reflect.Bool:
		if b, err := strconv.ParseBool(raw); err == nil {
			return b
		}
	}
	return raw
}

func substitute(t reflect.Type, subst map[reflect.Type]reflect.Type) reflect.Type {
	if len(subst) == 0 {
		return t
	}
	if to, ok := subst[t]; ok {
		return to
	}
	switch t.Kind() {
	case reflect.Pointer:
		if e := substitute(t.Elem(), subst); e != t.Elem() {
			return reflect.PointerTo(e)
		}
	case reflect.Slice:
		if e := substitute(t.Elem(), subst); e != t.Elem() {
			return reflect.SliceOf(e)
		}
	}
	return t
}
