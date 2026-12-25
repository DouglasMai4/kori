package openapi

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/douglasmai4/kori"
)

type pubMoney struct {
	Cents int `json:"cents"`
}

type pubBase struct {
	ID   int    `json:"id"`
	Kind string `json:"kind"`
}

type pubTagged struct {
	Name string `json:"name"`
}

type pubOrder struct {
	pubBase
	pubTagged `json:"-"`
	Kind      string              `json:"kind,omitempty"`
	Total     pubMoney            `json:"total"`
	Note      *string             `json:"note"`
	Hint      string              `json:"hint,omitempty" validate:"required"`
	Zero      int                 `json:"zero,omitzero"`
	Lines     []struct{ SKU int } `json:"lines"`
}

type pubCreate struct {
	Total pubMoney `json:"total" validate:"required"`
	Note  string   `json:"note"`
}

type pubCustom struct {
	A string `json:"a"`
	B string `json:"b" validate:"required"`
}

func (pubCustom) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

func TestPublished_Required(t *testing.T) {
	s := NewSpec(Config{})
	s.Route(RouteConfig{Responses: map[int]any{200: pubOrder{}, 400: struct{ Message string }{}}})(&kori.RouteInfo{Method: "GET", Pattern: "/orders"})
	s.Route(RouteConfig{Responses: map[int]any{200: pubCustom{}}})(&kori.RouteInfo{Method: "GET", Pattern: "/custom"})

	schemas := s.build().Components.Schemas
	for name, want := range map[string][]string{
		"pubOrder":  {"id", "total", "note", "lines"},
		"pubMoney":  {"cents"},
		"pubCustom": {"b"},
	} {
		if got := schemas[name].Required; !slices.Equal(got, want) {
			t.Errorf("%s required = %v, want %v", name, got, want)
		}
	}
	if got := schemas["pubOrder"].Properties["lines"].Items.Required; !slices.Equal(got, []string{"SKU"}) {
		t.Errorf("inlined struct required = %v, want [SKU]", got)
	}
	inline := s.build().Paths["/orders"]["get"].Responses["400"].Content["application/json"].Schema
	if !slices.Equal(inline.Required, []string{"Message"}) {
		t.Errorf("inlined response required = %v, want [Message]", inline.Required)
	}

	// Once a request uses it, even inside another type, pubMoney follows `validate`.
	s.Route(RouteConfig{Body: pubCreate{}, Responses: map[int]any{201: pubOrder{}}})(&kori.RouteInfo{Method: "POST", Pattern: "/orders"})
	schemas = s.build().Components.Schemas
	if got := schemas["pubMoney"].Required; got != nil {
		t.Errorf("shared pubMoney required = %v, want none", got)
	}
	if got := schemas["pubCreate"].Required; !slices.Equal(got, []string{"total"}) {
		t.Errorf("pubCreate required = %v, want [total]", got)
	}
	if got := schemas["pubOrder"].Required; !slices.Equal(got, []string{"id", "total", "note", "lines"}) {
		t.Errorf("pubOrder required = %v, want it unchanged", got)
	}
}

func TestBuildStructFields_EmbeddedLikeEncodingJSON(t *testing.T) {
	type outer struct {
		Kind string `json:"kind,omitempty"`
		pubBase
		pubTagged `json:"tagged"`
	}

	s := newRegistry().buildStructFields(reflect.TypeFor[outer]())
	if want := []string{"id", "tagged"}; !slices.Equal(s.alwaysSent, want) {
		t.Errorf("alwaysSent = %v, want %v", s.alwaysSent, want)
	}

	data, err := json.Marshal(outer{})
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(data, &sent); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(sent)); !slices.Equal(got, []string{"id", "tagged"}) {
		t.Errorf("encoding/json sends %v", got)
	}
}
