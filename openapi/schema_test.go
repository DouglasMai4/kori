package openapi

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func schemaForType(v any) *Schema {
	return newRegistry().schemaFor(reflect.TypeOf(v))
}

func TestSchemaFor_Primitives(t *testing.T) {
	cases := []struct {
		val        any
		wantType   string
		wantFormat string
	}{
		{"", "string", ""},
		{int8(0), "integer", "int32"},
		{int16(0), "integer", "int32"},
		{int32(0), "integer", "int32"},
		{int64(0), "integer", "int64"},
		{int(0), "integer", "int64"},
		{uint8(0), "integer", "int64"},
		{uint16(0), "integer", "int64"},
		{uint32(0), "integer", "int64"},
		{uint64(0), "integer", "int64"},
		{uint(0), "integer", "int64"},
		{float32(0), "number", "float"},
		{float64(0), "number", "double"},
		{true, "boolean", ""},
	}
	for _, tc := range cases {
		s := schemaForType(tc.val)
		typ, _ := s.Type.(string)
		if typ != tc.wantType {
			t.Errorf("%T: Type = %v, want %q", tc.val, s.Type, tc.wantType)
		}
		if s.Format != tc.wantFormat {
			t.Errorf("%T: Format = %q, want %q", tc.val, s.Format, tc.wantFormat)
		}
	}
}

func TestSchemaFor_NullablePointer(t *testing.T) {
	var p *string
	s := newRegistry().schemaFor(reflect.TypeOf(p))
	types, ok := s.Type.([]string)
	if !ok {
		t.Fatalf("Type = %v (%T), want []string", s.Type, s.Type)
	}
	if len(types) != 2 || types[0] != "string" || types[1] != "null" {
		t.Errorf("Type = %v, want [string null]", types)
	}
}

func TestSchemaFor_NullableStructPointer(t *testing.T) {
	type customer struct {
		Address *Address            `json:"address" doc:"Home address"`
		Omitted *Address            `json:"omitted,omitempty"`
		Value   Address             `json:"value"`
		List    []*Address          `json:"list"`
		Map     map[string]*Address `json:"map"`
		Plan    *string             `json:"plan" validate:"omitempty,oneof=free pro"`
		Role    string              `json:"role" validate:"oneof=member admin"`
		Next    *customer           `json:"next"`
	}
	const ref = `{"$ref":"#/components/schemas/Address"}`

	r := newRegistry()
	if s := r.schemaFor(reflect.TypeFor[customer]()); s.Ref == "" {
		t.Fatalf("schema = %+v, want a reference", s)
	}
	for name, want := range map[string]string{
		"address": `{"anyOf":[` + ref + `,{"type":"null"}],"description":"Home address"}`,
		"omitted": `{"anyOf":[` + ref + `,{"type":"null"}]}`,
		"value":   ref,
		"list":    `{"type":"array","items":` + ref + `}`,
		"map":     `{"type":"object","additionalProperties":` + ref + `}`,
		"plan":    `{"type":["string","null"],"enum":["free","pro",null]}`,
		"role":    `{"type":"string","enum":["member","admin"]}`,
		"next":    `{"anyOf":[{"$ref":"#/components/schemas/customer"},{"type":"null"}]}`,
	} {
		got, err := json.Marshal(r.schemas["customer"].Properties[name])
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
}

func TestNullable_TopLevelBodies(t *testing.T) {
	s := NewSpec(Config{})
	op := s.buildOperation("POST", "/", RouteConfig{Body: &todo{}, Responses: map[int]any{200: &todo{}}})
	for name, schema := range map[string]*Schema{
		"body":     op.RequestBody.Content["application/json"].Schema,
		"response": op.Responses["200"].Content["application/json"].Schema,
	} {
		if schema.Ref != "#/components/schemas/todo" {
			t.Errorf("%s = %+v, want a plain reference", name, schema)
		}
	}
}

func TestSchemaFor_Slice(t *testing.T) {
	s := schemaForType([]int{})
	if s.Type != "array" {
		t.Fatalf("Type = %v, want array", s.Type)
	}
	if s.Items == nil || s.Items.Type != "integer" {
		t.Errorf("Items = %+v, want integer", s.Items)
	}
}

func TestSchemaFor_Map(t *testing.T) {
	for _, tc := range []struct {
		val  any
		want string
	}{
		{map[string]int{}, `{"type":"object","additionalProperties":{"type":"integer","format":"int64"}}`},
		{map[string]any{}, `{"type":"object","additionalProperties":true}`},
		{map[string]Address{}, `{"type":"object","additionalProperties":{"$ref":"#/components/schemas/Address"}}`},
		{map[string]*string{}, `{"type":"object","additionalProperties":{"type":["string","null"]}}`},
		{map[string]map[string]bool{}, `{"type":"object","additionalProperties":{"type":"object","additionalProperties":{"type":"boolean"}}}`},
		{map[string][]Address{}, `{"type":"object","additionalProperties":{"type":"array","items":{"$ref":"#/components/schemas/Address"}}}`},
	} {
		got, err := json.Marshal(schemaForType(tc.val))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("%T = %s, want %s", tc.val, got, tc.want)
		}
	}
}

type mapTree map[string]mapTree

func TestSchemaFor_RecursiveMapTerminates(t *testing.T) {
	inner, ok := schemaForType(mapTree{}).AdditionalProperties.(*Schema)
	if !ok || inner.AdditionalProperties != true {
		t.Errorf("inner schema = %+v, want an untyped object", inner)
	}
}

func TestSchemaFor_MapRegistersElement(t *testing.T) {
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[map[string]Address]())
	if reg.schemas["Address"] == nil {
		t.Error("map element struct not registered as a component")
	}
}

func TestSchemaFor_WellKnownTypes(t *testing.T) {
	tm := schemaForType(time.Time{})
	if tm.Type != "string" || tm.Format != "date-time" {
		t.Errorf("time.Time schema = %+v, want string/date-time", tm)
	}
	raw := schemaForType(json.RawMessage{})

	if raw.Type != nil {
		t.Errorf("json.RawMessage Type = %v, want nil (any)", raw.Type)
	}
}

func TestSchemaFor_WellKnownReturnsFreshCopy(t *testing.T) {
	a := schemaForType(time.Time{})
	a.Description = "mutated"
	b := schemaForType(time.Time{})
	if b.Description != "" {
		t.Error("wellKnownSchema template was mutated across calls")
	}
}

type Address struct {
	Street string `json:"street" validate:"required"`
	City   string `json:"city"`
}

type Person struct {
	Name    string  `json:"name" validate:"required" doc:"Full name" example:"Ada"`
	Age     int     `json:"age" validate:"min=0,max=130"`
	Email   string  `json:"email" validate:"email"`
	Home    Address `json:"home"`
	Nick    *string `json:"nick"`
	Ignored string  `json:"-"`
	private string
	Tags    []string `json:"tags"`
}

func TestStructSchema_RefRegistration(t *testing.T) {
	reg := newRegistry()
	s := reg.schemaFor(reflect.TypeFor[Person]())

	if s.Ref != "#/components/schemas/Person" {
		t.Fatalf("Ref = %q, want #/components/schemas/Person", s.Ref)
	}
	if _, ok := reg.schemas["Person"]; !ok {
		t.Fatal("Person not registered")
	}
	if _, ok := reg.schemas["Address"]; !ok {
		t.Fatal("nested Address not registered")
	}

	person := reg.schemas["Person"]
	if person.Type != "object" {
		t.Errorf("Person.Type = %v, want object", person.Type)
	}

	if _, ok := person.Properties["name"]; !ok {
		t.Error("missing 'name' property")
	}
	if _, ok := person.Properties["Ignored"]; ok {
		t.Error("json:\"-\" field must be excluded")
	}
	if _, ok := person.Properties["private"]; ok {
		t.Error("unexported field must be excluded")
	}

	if person.Properties["name"].Description != "Full name" {
		t.Errorf("name.Description = %q", person.Properties["name"].Description)
	}
	if person.Properties["name"].Example != "Ada" {
		t.Errorf("name.Example = %v, want Ada", person.Properties["name"].Example)
	}

	if !contains(person.Required, "name") {
		t.Errorf("Required = %v, want to contain name", person.Required)
	}
	if contains(person.Required, "nick") {
		t.Error("pointer field nick must not be required")
	}
}

func TestStructSchema_NumericConstraints(t *testing.T) {
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[Person]())
	age := reg.schemas["Person"].Properties["age"]

	if age.Minimum == nil || *age.Minimum != 0 {
		t.Errorf("age.Minimum = %v, want 0", age.Minimum)
	}
	if age.Maximum == nil || *age.Maximum != 130 {
		t.Errorf("age.Maximum = %v, want 130", age.Maximum)
	}
}

func TestStructSchema_EmailFormat(t *testing.T) {
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[Person]())
	email := reg.schemas["Person"].Properties["email"]
	if email.Format != "email" {
		t.Errorf("email.Format = %q, want email", email.Format)
	}
}

type selfRef struct {
	Name     string     `json:"name"`
	Children []*selfRef `json:"children"`
}

func TestStructSchema_RecursiveTypeTerminates(t *testing.T) {
	reg := newRegistry()
	done := make(chan *Schema, 1)
	go func() { done <- reg.schemaFor(reflect.TypeFor[selfRef]()) }()

	select {
	case s := <-done:
		if s.Ref != "#/components/schemas/selfRef" {
			t.Errorf("Ref = %q", s.Ref)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("recursive schema generation did not terminate (cycle guard failed)")
	}

	self := reg.schemas["selfRef"]
	items := self.Properties["children"].Items
	if items == nil || items.Ref != "#/components/schemas/selfRef" {
		t.Errorf("children.Items = %+v, want $ref to selfRef", items)
	}
}

type Base struct {
	ID string `json:"id" validate:"required"`
}

type Derived struct {
	Base
	Extra string `json:"extra"`
}

func TestStructSchema_EmbeddedFieldsFlattened(t *testing.T) {
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[Derived]())
	d := reg.schemas["Derived"]
	if _, ok := d.Properties["id"]; !ok {
		t.Error("embedded field 'id' not flattened into Derived")
	}
	if _, ok := d.Properties["extra"]; !ok {
		t.Error("missing own field 'extra'")
	}
	if !contains(d.Required, "id") {
		t.Errorf("Required = %v, want to include promoted 'id'", d.Required)
	}
}

type unexportedBase struct {
	Slug string `json:"slug" validate:"required"`
}

type withUnexportedEmbed struct {
	unexportedBase
	Title string `json:"title"`
}

func TestStructSchema_UnexportedEmbeddedFieldsPromoted(t *testing.T) {
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[withUnexportedEmbed]())
	s := reg.schemas["withUnexportedEmbed"]

	if _, ok := s.Properties["slug"]; !ok {
		t.Error("promoted field 'slug' from unexported embedded type not in schema")
	}
	if !contains(s.Required, "slug") {
		t.Errorf("Required = %v, want to include promoted 'slug'", s.Required)
	}
}

func TestEnrichFromValidate(t *testing.T) {
	t.Run("string min/max become length", func(t *testing.T) {
		s := &Schema{Type: "string"}
		enrichFromValidate(s, "min=2,max=8", reflect.TypeFor[string]())
		if s.MinLength == nil || *s.MinLength != 2 {
			t.Errorf("MinLength = %v, want 2", s.MinLength)
		}
		if s.MaxLength == nil || *s.MaxLength != 8 {
			t.Errorf("MaxLength = %v, want 8", s.MaxLength)
		}
	})

	t.Run("numeric min/max become minimum/maximum", func(t *testing.T) {
		s := &Schema{Type: "integer"}
		enrichFromValidate(s, "min=1,max=5", reflect.TypeFor[int]())
		if s.Minimum == nil || *s.Minimum != 1 {
			t.Errorf("Minimum = %v, want 1", s.Minimum)
		}
		if s.Maximum == nil || *s.Maximum != 5 {
			t.Errorf("Maximum = %v, want 5", s.Maximum)
		}
	})

	t.Run("gt/lt become exclusive bounds", func(t *testing.T) {
		s := &Schema{Type: "number"}
		enrichFromValidate(s, "gt=0,lt=100", reflect.TypeFor[float64]())
		if s.ExclusiveMinimum == nil || *s.ExclusiveMinimum != 0 {
			t.Errorf("ExclusiveMinimum = %v, want 0", s.ExclusiveMinimum)
		}
		if s.ExclusiveMaximum == nil || *s.ExclusiveMaximum != 100 {
			t.Errorf("ExclusiveMaximum = %v, want 100", s.ExclusiveMaximum)
		}
	})

	t.Run("len sets both length bounds", func(t *testing.T) {
		s := &Schema{Type: "string"}
		enrichFromValidate(s, "len=6", reflect.TypeFor[string]())
		if s.MinLength == nil || *s.MinLength != 6 || s.MaxLength == nil || *s.MaxLength != 6 {
			t.Errorf("len should pin MinLength=MaxLength=6, got min=%v max=%v", s.MinLength, s.MaxLength)
		}
	})

	t.Run("oneof becomes enum", func(t *testing.T) {
		s := &Schema{Type: "string"}
		enrichFromValidate(s, "oneof=red green blue", reflect.TypeFor[string]())
		if len(s.Enum) != 3 || s.Enum[0] != "red" || s.Enum[2] != "blue" {
			t.Errorf("Enum = %v, want [red green blue]", s.Enum)
		}
	})

	t.Run("format rules", func(t *testing.T) {
		for rule, want := range map[string]string{
			"email":                              "email",
			"uuid":                               "uuid",
			"url":                                "uri",
			"datetime=2006-01-02":                "date",
			"datetime=2006-01-02T15:04:05Z07:00": "date-time",
			"datetime=15h04":                     "",
		} {
			s := &Schema{Type: "string"}
			enrichFromValidate(s, rule, reflect.TypeFor[string]())
			if s.Format != want {
				t.Errorf("rule %q: Format = %q, want %q", rule, s.Format, want)
			}
		}
	})

	t.Run("gte/lte document the same limits as min/max", func(t *testing.T) {
		s := &Schema{Type: "integer"}
		enrichFromValidate(s, "gte=0,lte=130", reflect.TypeFor[int]())
		if s.Minimum == nil || *s.Minimum != 0 || s.Maximum == nil || *s.Maximum != 130 {
			t.Errorf("Minimum = %v, Maximum = %v, want 0 and 130", s.Minimum, s.Maximum)
		}
	})

	t.Run("rules after dive apply to the items", func(t *testing.T) {
		s := &Schema{Type: "array", Items: &Schema{Type: "string"}}
		enrichFromValidate(s, "omitempty,max=16,dive,max=255", reflect.TypeFor[[]string]())
		if s.MaxItems == nil || *s.MaxItems != 16 || s.MaxLength != nil {
			t.Errorf("MaxItems = %v, MaxLength = %v, want 16 and nil", s.MaxItems, s.MaxLength)
		}
		if s.Items.MaxLength == nil || *s.Items.MaxLength != 255 {
			t.Errorf("Items.MaxLength = %v, want 255", s.Items.MaxLength)
		}
	})

	t.Run("oneof keeps numbers and quoted words", func(t *testing.T) {
		s := &Schema{Type: "integer"}
		enrichFromValidate(s, "oneof=1 2", reflect.TypeFor[int]())
		if !reflect.DeepEqual(s.Enum, []any{int64(1), int64(2)}) {
			t.Errorf("Enum = %#v, want numbers", s.Enum)
		}
		s = &Schema{Type: "string"}
		enrichFromValidate(s, "oneof='light blue' red", reflect.TypeFor[string]())
		if !reflect.DeepEqual(s.Enum, []any{"light blue", "red"}) {
			t.Errorf("Enum = %#v, want [light blue red]", s.Enum)
		}
	})

	t.Run("empty tag is a noop", func(t *testing.T) {
		s := &Schema{Type: "string"}
		enrichFromValidate(s, "", reflect.TypeFor[string]())
		if s.MinLength != nil || s.Format != "" {
			t.Error("empty validate tag should not modify schema")
		}
	})
}

func TestComponentName(t *testing.T) {
	cases := map[string]string{
		"User":                              "User",
		"SuccessResponse[pkg.HomeResponse]": "SuccessResponse_HomeResponse",
		"List[github.com/x/y.Item]":         "List_Item",
		"Page[*pkg.Thing]":                  "Page_Thing",
		"Map[string,pkg.Val]":               "Map_string_Val",
		"Wrap[Outer[pkg.Inner]]":            "Wrap_Outer_Inner",
		"Paginated[[]github.com/x/y.Item]":  "Paginated_ListItem",
		"Paginated[[]*github.com/x/y.Item]": "Paginated_ListItem",
		"Paginated[[3]pkg.Item]":            "Paginated_ListItem",
		"Wrap[map[string]github.com/x/y.V]": "Wrap_MapString_V",
		"Pair[pkg.A,[]pkg.B]":               "Pair_A_ListB",
		"Wrap[pkg.Page[[]pkg.Item]]":        "Wrap_Page_ListItem",
		"Wrap[[][]pkg.Item]":                "Wrap_ListListItem",
	}
	valid := regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
	for in, want := range cases {
		got := componentName(in, 0, 0)
		if got != want {
			t.Errorf("componentName(%q) = %q, want %q", in, got, want)
		}
		if !valid.MatchString(got) {
			t.Errorf("componentName(%q) = %q is not a valid component name", in, got)
		}
	}
}

type sliceItem struct {
	ID int `json:"id"`
}

type sliceWrap[T any] struct {
	Data T `json:"data"`
}

// Regression: Wrap[Item] and Wrap[[]Item] used to share one component name,
// so the list response pointed to the single-object schema.
func TestGenericSliceArgDoesNotCollide(t *testing.T) {
	r := newRegistry()
	single := r.schemaFor(reflect.TypeFor[sliceWrap[sliceItem]]())
	list := r.schemaFor(reflect.TypeFor[sliceWrap[[]sliceItem]]())

	if single.Ref == list.Ref {
		t.Fatalf("both instantiations share ref %q", single.Ref)
	}
	listSchema := r.schemas[strings.TrimPrefix(list.Ref, "#/components/schemas/")]
	if listSchema == nil {
		t.Fatalf("component for %q not registered", list.Ref)
	}
	if got := listSchema.Properties["data"].Type; got != "array" {
		t.Errorf("list data type = %v, want array", got)
	}
}

func TestFixedArraySchema(t *testing.T) {
	r := newRegistry()
	s := r.schemaFor(reflect.TypeFor[[2]sliceItem]())
	if s.Type != "array" || s.Items == nil || s.Items.Ref == "" {
		t.Errorf("[2]T schema = %+v, want array of $ref", s)
	}
}

func TestParseExampleValue(t *testing.T) {
	if v := parseExampleValue("42", reflect.Int); v != int64(42) {
		t.Errorf("int example = %v (%T), want int64(42)", v, v)
	}
	if v := parseExampleValue("3.14", reflect.Float64); v != 3.14 {
		t.Errorf("float example = %v, want 3.14", v)
	}
	if v := parseExampleValue("true", reflect.Bool); v != true {
		t.Errorf("bool example = %v, want true", v)
	}
	if v := parseExampleValue("hello", reflect.String); v != "hello" {
		t.Errorf("string example = %v, want hello", v)
	}
	if v := parseExampleValue("N/A", reflect.Int); v != "N/A" {
		t.Errorf("invalid numeric example = %v, want raw string", v)
	}
}

func TestIsRequired(t *testing.T) {
	typ := reflect.TypeOf(struct {
		A string  `validate:"required"`
		B *string `validate:"required"`
		C string  `validate:"min=1"`
	}{})
	if !isRequired(typ.Field(0)) {
		t.Error("A should be required")
	}
	if isRequired(typ.Field(1)) {
		t.Error("pointer B must never be required")
	}
	if isRequired(reflect.TypeFor[struct {
		D []string `validate:"omitempty,dive,required"`
	}]().Field(0)) {
		t.Error("required after dive is about the items")
	}
	if isRequired(typ.Field(2)) {
		t.Error("C without 'required' rule should not be required")
	}
}

func contains(s []string, v string) bool {
	return slices.Contains(s, v)
}

type textEnum int

func (textEnum) MarshalText() ([]byte, error) { return []byte("a"), nil }

type jsonOpaque struct{ v any }

func (o jsonOpaque) MarshalJSON() ([]byte, error) { return json.Marshal(o.v) }

type jsonFields struct {
	Name string `json:"name"`
}

func (jsonFields) MarshalJSON() ([]byte, error) { return []byte(`{"name":"a"}`), nil }

type pointerText struct{ v string }

func (p *pointerText) MarshalText() ([]byte, error) { return []byte(p.v), nil }

func TestSchemaFor_MarshaledTypes(t *testing.T) {
	r := newRegistry()
	for _, tc := range []struct {
		name string
		v    any
		want string
	}{
		{"bytes", []byte{}, `{"type":"string","contentEncoding":"base64"}`},
		{"byte array", [2]byte{}, `{"type":"array","items":{"type":"integer","format":"int64"}}`},
		{"text", textEnum(0), `{"type":"string"}`},
		{"text on pointer", &pointerText{}, `{"type":["string","null"]}`},
		{"opaque JSON", jsonOpaque{}, `{}`},
		{"JSON with fields", jsonFields{}, `{"$ref":"#/components/schemas/jsonFields"}`},
		{"time", time.Time{}, `{"type":"string","format":"date-time"}`},
	} {
		got, err := json.Marshal(r.schemaFor(reflect.TypeOf(tc.v)))
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: schema = %s (%v), want %s", tc.name, got, err, tc.want)
		}
	}
}
