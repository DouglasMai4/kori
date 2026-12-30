package openapi

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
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
	names      map[componentKey]string
	ids        map[string]string // component name -> typeID of its type
	inProgress map[reflect.Type]bool
}

// componentKey identifies a component by its Go type. payload is only set for
// envelopes, whose template is shared by many components.
type componentKey struct {
	t, payload reflect.Type
}

func newRegistry() *registry {
	return &registry{
		schemas:    make(map[string]*Schema),
		names:      make(map[componentKey]string),
		ids:        make(map[string]string),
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
		s = marshaledSchema(t, nullable)
	}

	if s == nil {
		switch t.Kind() {
		case reflect.String:
			s = &Schema{Type: "string"}

		case reflect.Int8, reflect.Int16, reflect.Int32:
			s = &Schema{Type: "integer", Format: "int32"}
		case reflect.Int, reflect.Int64:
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
			items := r.elemSchema(t.Elem())
			s = &Schema{Type: "array", Items: items}

		case reflect.Map:
			s = r.mapSchema(t)

		case reflect.Struct:
			s = r.structSchema(t)

		case reflect.Interface:
			s = &Schema{}

		default:
			s = &Schema{Type: "string"}
		}
	} // end if s == nil

	if nullable {
		if s.Ref != "" {
			return &Schema{AnyOf: []*Schema{s, {Type: "null"}}}
		}
		if typStr, ok := s.Type.(string); ok && typStr != "" {
			s.Type = []string{typStr, "null"}
		}
	}

	return s
}

// elemSchema returns the schema of the items of a list or map. Pointers to
// structs are common there to avoid copies, not to hold nil, so []*T is
// documented like []T.
func (r *registry) elemSchema(t reflect.Type) *Schema {
	s, _ := splitNullable(r.schemaFor(t))
	return s
}

// splitNullable returns the reference inside a nullable one, or s itself.
func splitNullable(s *Schema) (_ *Schema, nullable bool) {
	if s != nil && len(s.AnyOf) > 0 {
		return s.AnyOf[0], true
	}
	return s, false
}

// allowNullInEnum adds null to the enum of a nullable schema, which would
// otherwise reject it.
func allowNullInEnum(s *Schema) {
	if types, ok := s.Type.([]string); ok && len(s.Enum) > 0 && slices.Contains(types, "null") {
		s.Enum = append(s.Enum, nil)
	}
}

func (r *registry) mapSchema(t reflect.Type) *Schema {
	s := &Schema{Type: "object", AdditionalProperties: true}
	if t.Elem().Kind() == reflect.Interface {
		return s
	}

	// A map type that contains itself has no component to refer to, so its
	// inner level stays untyped.
	r.mu.Lock()
	recursive := r.inProgress[t]
	r.inProgress[t] = true
	r.mu.Unlock()
	if recursive {
		return s
	}

	s.AdditionalProperties = r.elemSchema(t.Elem())

	r.mu.Lock()
	delete(r.inProgress, t)
	r.mu.Unlock()
	return s
}

func (r *registry) structSchema(t reflect.Type) *Schema {
	if t.Name() == "" {
		return r.buildStructFields(t)
	}
	return r.component(componentKey{t: t}, typeID(t), func() *Schema {
		return r.buildStructFields(t)
	})
}

// envelopeSchema registers the envelope template with its Data placeholder
// replaced by payload, named like the equivalent generic instantiation
// (SuccessResponse[openapi.Data] + Todo -> SuccessResponse_Todo).
func (r *registry) envelopeSchema(template, payload reflect.Type) *Schema {
	id, _, _ := strings.Cut(typeID(template), "[")
	id += "[" + typeID(payload) + "]"
	return r.component(componentKey{template, payload}, id, func() *Schema {
		return r.buildStructFieldsWith(template, map[reflect.Type]reflect.Type{dataType: payload})
	})
}

// component returns a reference to the component for key, building it on first use.
func (r *registry) component(key componentKey, id string, build func() *Schema) *Schema {
	r.mu.Lock()
	name, ok := r.names[key]
	if !ok {
		name = r.uniqueName(id)
		r.names[key] = name
		r.ids[name] = id
	}
	r.mu.Unlock()

	if !ok {
		s := build()

		r.mu.Lock()
		if twin := r.twinOf(name, s); twin != "" {
			delete(r.ids, name)
			name = twin
			r.names[key] = name
		} else {
			r.schemas[name] = s
		}
		r.mu.Unlock()
	}

	return &Schema{Ref: "#/components/schemas/" + name}
}

// twinOf finds a component equal to s for the same type ID. It lets an
// envelope share the component of the generic it mirrors, and Page[*T] the
// one of Page[T].
func (r *registry) twinOf(name string, s *Schema) string {
	for other, id := range r.ids {
		if other != name && id == r.ids[name] && reflect.DeepEqual(r.schemas[other], s) {
			return other
		}
	}
	return ""
}

// uniqueName returns the short name of a type or, when another type has it,
// the shortest one qualified by package: User, admin_User, app_admin_User.
// When only the type arguments differ, they are the ones qualified: Page_admin_User.
// Types that the package can't tell apart are numbered: User_2.
func (r *registry) uniqueName(id string) string {
	short := componentName(id, 0, 0)
	holder, taken := r.ids[short]
	if !taken {
		return short
	}

	base, _, _ := strings.Cut(id, "[")
	holderBase, _, _ := strings.Cut(holder, "[")

	name := short
	for depth := 1; id != holder && depth <= strings.Count(id, "/")+1; depth++ {
		if base == holderBase {
			name = componentName(id, 0, depth)
		} else {
			name = componentName(id, depth, 0)
		}
		if _, taken := r.ids[name]; !taken {
			return name
		}
	}

	for n := 2; ; n++ {
		numbered := name + "_" + strconv.Itoa(n)
		if _, taken := r.ids[numbered]; !taken {
			return numbered
		}
	}
}

func (r *registry) buildStructFields(t reflect.Type) *Schema {
	return r.buildStructFieldsWith(t, nil)
}

// buildStructFieldsWith builds a struct schema, replacing field types found
// in subst (directly or behind a pointer, slice or map).
func (r *registry) buildStructFieldsWith(t reflect.Type, subst map[reflect.Type]reflect.Type) *Schema {
	s := &Schema{
		Type:       "object",
		Properties: make(map[string]*Schema),
		customJSON: reflect.PointerTo(t).Implements(jsonMarshalerType),
	}

	// As in encoding/json, a field hides the embedded ones with its name.
	own := make(map[string]bool)
	for field := range t.Fields() {
		if field.IsExported() && !isInlined(field) {
			own[jsonFieldName(field)] = true
		}
	}
	add := func(list *[]string, names ...string) {
		for _, name := range names {
			if !slices.Contains(*list, name) {
				*list = append(*list, name)
			}
		}
	}

	for field := range t.Fields() {
		field := field

		if !field.IsExported() && !field.Anonymous {
			continue
		}

		if isInlined(field) {
			ft := field.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				embedded := r.buildStructFieldsWith(ft, subst)
				hidden := func(name string) bool { return own[name] }
				maps.DeleteFunc(embedded.Properties, func(name string, _ *Schema) bool { return own[name] })
				maps.Copy(s.Properties, embedded.Properties)
				add(&s.Required, slices.DeleteFunc(embedded.Required, hidden)...)
				if field.Type.Kind() != reflect.Pointer {
					add(&s.alwaysSent, slices.DeleteFunc(embedded.alwaysSent, hidden)...)
				}
			}
			continue
		}

		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}

		propSchema := r.schemaFor(substitute(field.Type, subst))

		applyFieldTags(propSchema, field)
		allowNullInEnum(propSchema)

		s.Properties[jsonName] = propSchema
		if !omitsEmpty(field) {
			add(&s.alwaysSent, jsonName)
		}

		if isRequired(field) {
			add(&s.Required, jsonName)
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
		s.Example = exampleValue(ex, s, baseKind(field.Type))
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

// isInlined reports whether the fields of an embedded struct become fields of
// the outer one. With a name in its `json` tag, it is a regular field.
func isInlined(f reflect.StructField) bool {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	return f.Anonymous && name == ""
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

func omitsEmpty(f reflect.StructField) bool {
	_, options, _ := strings.Cut(f.Tag.Get("json"), ",")
	return slices.ContainsFunc(strings.Split(options, ","), func(option string) bool {
		return option == "omitempty" || option == "omitzero"
	})
}

func isRequired(f reflect.StructField) bool {
	if f.Type.Kind() == reflect.Pointer && f.Type != fileType {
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

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// marshaledSchema returns the schema of types whose JSON differs from their Go
// kind, or nil. A MarshalJSON method can write anything, so its type accepts any
// value, unless it is a struct with exported fields, which are documented.
func marshaledSchema(t reflect.Type, pointer bool) *Schema {
	methods := t
	if pointer {
		methods = reflect.PointerTo(t)
	}

	switch {
	case t.Kind() == reflect.Interface:
		return nil
	case methods.Implements(jsonMarshalerType):
		if t.Kind() == reflect.Struct && hasExportedField(t) {
			return nil
		}
		return &Schema{}
	case methods.Implements(textMarshalerType):
		return &Schema{Type: "string"}
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
		return &Schema{Type: "string", ContentEncoding: "base64"}
	}
	return nil
}

func hasExportedField(t reflect.Type) bool {
	for field := range t.Fields() {
		if field.IsExported() {
			return true
		}
	}
	return false
}

// localTypeSuffix is what reflect appends to types declared inside functions
// when they are type arguments, as in Page[pkg.Item·1].
var localTypeSuffix = regexp.MustCompile(`·[0-9]+`)

// typeID renders t with full package paths, in the format reflect uses for
// type arguments. Pointers are dropped, since they rarely change the schema.
func typeID(t reflect.Type) string {
	var id string
	switch {
	case t.Name() != "" && t.PkgPath() != "":
		id = t.PkgPath() + "." + t.Name()
	case t.Name() != "":
		id = t.Name()
	case t.Kind() == reflect.Pointer:
		id = typeID(t.Elem())
	case t.Kind() == reflect.Slice || t.Kind() == reflect.Array:
		id = "[]" + typeID(t.Elem())
	case t.Kind() == reflect.Map:
		id = "map[" + typeID(t.Key()) + "]" + typeID(t.Elem())
	default:
		id = t.String()
	}
	id = localTypeSuffix.ReplaceAllString(id, "")
	return strings.NewReplacer("*", "", "%2e", ".").Replace(id)
}

var invalidNameChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// componentName converts a type ID into a valid OpenAPI component name
// (matching ^[a-zA-Z0-9._-]+$). outer and args say how many trailing segments
// of the package path to keep on the type and on its type arguments.
// The shape of each argument is always kept:
//
//	SuccessResponse[pkg.HomeResponse]   -> SuccessResponse_HomeResponse
//	Paginated[[]pkg.Item]               -> Paginated_ListItem
//	Wrap[map[string]pkg.Item]           -> Wrap_MapString_Item
func componentName(id string, outer, args int) string {
	base, rest := id, ""
	if open := strings.IndexByte(id, '['); open >= 0 {
		base, rest = id[:open], id[open:]
	}

	name := base
	if slash := strings.LastIndexByte(base, '/'); strings.Contains(base[slash+1:], ".") {
		dot := strings.LastIndexByte(base, '.')
		name = base[dot+1:]
		if outer > 0 {
			path := strings.Split(base[:dot], "/")
			path = path[max(0, len(path)-outer):]
			name = strings.Join(path, "_") + "_" + name
		}
	}

	if rest != "" {
		for _, arg := range splitTypeArgs(rest[1:matchingBracket(rest, 0)]) {
			name += "_" + typeArgName(arg, args)
		}
	}
	return invalidNameChars.ReplaceAllString(name, "_")
}

// typeArgName renders a single generic type argument as an identifier.
func typeArgName(s string, depth int) string {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return ""
	case s[0] == '*':
		return typeArgName(s[1:], depth)
	case strings.HasPrefix(s, "map["):
		end := matchingBracket(s, 3)
		return "Map" + capitalize(typeArgName(s[4:end], depth)) + "_" + typeArgName(s[end+1:], depth)
	case s[0] == '[':
		end := matchingBracket(s, 0)
		return "List" + capitalize(typeArgName(s[end+1:], depth))
	}
	return componentName(s, depth, depth)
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

// exampleValue converts an `example` tag to the type documented by s. Lists take
// comma-separated values or a JSON array, and maps take a JSON object. kind is
// the kind of the field, used when s has no type.
func exampleValue(raw string, s *Schema, kind reflect.Kind) any {
	switch schemaType(s) {
	case "string":
		return raw
	case "integer", "number":
		return parseExampleValue(raw, reflect.Float64)
	case "boolean":
		return parseExampleValue(raw, reflect.Bool)
	case "object":
		if isJSON(raw, "{") {
			return json.RawMessage(raw)
		}
		return raw
	case "array":
		if isJSON(raw, "[") {
			return json.RawMessage(raw)
		}
		switch schemaType(s.Items) {
		case "string", "integer", "number", "boolean":
		default:
			return raw
		}
		values := []any{}
		for part := range strings.SplitSeq(raw, ",") {
			if part = strings.TrimSpace(part); part != "" {
				values = append(values, exampleValue(part, s.Items, reflect.Invalid))
			}
		}
		return values
	}
	return parseExampleValue(raw, kind)
}

func isJSON(raw, prefix string) bool {
	return strings.HasPrefix(strings.TrimSpace(raw), prefix) && json.Valid([]byte(raw))
}

// schemaType returns the type of s, without the null of nullable schemas, or ""
// if it has none.
func schemaType(s *Schema) string {
	if s == nil {
		return ""
	}
	switch t := s.Type.(type) {
	case string:
		return t
	case []string:
		return t[0]
	}
	return ""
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
	case reflect.Map:
		if e := substitute(t.Elem(), subst); e != t.Elem() {
			return reflect.MapOf(t.Key(), e)
		}
	}
	return t
}
