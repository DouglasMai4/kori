package openapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/douglasmai4/kori/openapi/internal/testtypes/admin"
	shopadmin "github.com/douglasmai4/kori/openapi/internal/testtypes/shop/admin"
)

type User struct {
	Name string `json:"name"`
}

func refName(s *Schema) string {
	return strings.TrimPrefix(s.Ref, "#/components/schemas/")
}

func TestCollision_Structs(t *testing.T) {
	r := newRegistry()
	for _, tc := range []struct {
		typ         reflect.Type
		name, field string
	}{
		{reflect.TypeFor[User](), "User", "name"},
		{reflect.TypeFor[admin.User](), "admin_User", "role"},
		{reflect.TypeFor[shopadmin.User](), "shop_admin_User", "store"},
		{reflect.TypeFor[*User](), "User", "name"},
		{reflect.TypeFor[admin.User](), "admin_User", "role"},
	} {
		name := refName(r.elemSchema(tc.typ))
		if name != tc.name {
			t.Errorf("%v = %q, want %q", tc.typ, name, tc.name)
		}
		if s := r.schemas[name]; s == nil || s.Properties[tc.field] == nil {
			t.Errorf("%s = %+v, want field %q", name, s, tc.field)
		}
	}
	if len(r.schemas) != 3 {
		t.Errorf("schemas = %v, want 3", keys(r.schemas))
	}
}

func TestCollision_ShortNameWithoutConflict(t *testing.T) {
	r := newRegistry()
	if name := refName(r.schemaFor(reflect.TypeFor[admin.User]())); name != "User" {
		t.Errorf("name = %q, want User", name)
	}
}

func TestCollision_Generics(t *testing.T) {
	r := newRegistry()
	for _, tc := range []struct {
		typ         reflect.Type
		name, field string
		item        string
	}{
		{reflect.TypeFor[admin.Page[User]](), "Page_User", "items", "User"},
		{reflect.TypeFor[admin.Page[admin.User]](), "Page_admin_User", "items", "admin_User"},
		{reflect.TypeFor[admin.Page[*admin.User]](), "Page_admin_User", "items", "admin_User"},
		{reflect.TypeFor[shopadmin.Page[User]](), "admin_Page_User", "results", "User"},
	} {
		name := refName(r.schemaFor(tc.typ))
		if name != tc.name {
			t.Errorf("%v = %q, want %q", tc.typ, name, tc.name)
			continue
		}
		field := r.schemas[name].Properties[tc.field]
		if field == nil || refName(field.Items) != tc.item {
			t.Errorf("%s.%s = %+v, want items of %s", name, tc.field, field, tc.item)
		}
	}
}

func TestCollision_PointerArgumentKeepsItsSchema(t *testing.T) {
	r := newRegistry()
	value := r.schemaFor(reflect.TypeFor[sliceWrap[string]]())
	pointer := r.schemaFor(reflect.TypeFor[sliceWrap[*string]]())
	if value.Ref == pointer.Ref {
		t.Errorf("both types share %q, but only one has nullable data", value.Ref)
	}
}

func TestCollision_LocalTypes(t *testing.T) {
	r := newRegistry()
	first := func() *Schema {
		type item struct {
			A int `json:"a"`
		}
		r.schemaFor(reflect.TypeFor[sliceWrap[item]]())
		return r.schemaFor(reflect.TypeFor[item]())
	}()
	second := func() *Schema {
		type item struct {
			B int `json:"b"`
		}
		r.schemaFor(reflect.TypeFor[sliceWrap[item]]())
		return r.schemaFor(reflect.TypeFor[item]())
	}()

	if refName(first) != "item" || refName(second) != "item_2" {
		t.Errorf("names = %q and %q, want item and item_2", refName(first), refName(second))
	}
	if r.schemas["sliceWrap_item"] == nil || r.schemas["sliceWrap_item_2"] == nil {
		t.Errorf("schemas = %v, want sliceWrap_item and sliceWrap_item_2", keys(r.schemas))
	}
}

func TestCollision_Envelopes(t *testing.T) {
	s := NewSpec(Config{})
	s.SetSuccessEnvelope(envSuccess[Data]{})
	op := s.buildOperation("GET", "/x", RouteConfig{Responses: map[int]any{200: &User{}}})
	other := s.buildOperation("GET", "/y", RouteConfig{Responses: map[int]any{200: &admin.User{}}})

	for want, op := range map[string]*Operation{"envSuccess_User": op, "envSuccess_admin_User": other} {
		if got := refName(op.Responses["200"].Content["application/json"].Schema); got != want {
			t.Errorf("ref = %q, want %q", got, want)
		}
	}
	if got := refName(s.reg.schemas["envSuccess_admin_User"].Properties["data"]); got != "admin_User" {
		t.Errorf("payload = %q, want admin_User", got)
	}

	doc, err := json.Marshal(s.reg.schemas)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"name"`, `"role"`} {
		if !strings.Contains(string(doc), field) {
			t.Errorf("schemas miss %s: %s", field, doc)
		}
	}
}
