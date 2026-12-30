package openapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

type exampleCode int

func (c exampleCode) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "%03d", int(c)), nil }

type exampleRaw int

func (exampleRaw) MarshalJSON() ([]byte, error) { return []byte("1"), nil }

type exampleItem struct {
	ID int `json:"id"`
}

type exampleFields struct {
	One      []string          `json:"one" example:"student"`
	Many     []string          `json:"many" example:"student, teacher"`
	JSON     []string          `json:"json" example:"[\"Main St, 10\"]"`
	Empty    []string          `json:"empty" example:"[]"`
	Bracket  []string          `json:"bracket" example:"[draft"`
	Ints     []int             `json:"ints" example:"1,2"`
	Bools    []bool            `json:"bools" example:"true,false"`
	Times    []time.Time       `json:"times" example:"2026-12-29T17:22:00Z"`
	Pointer  *[]string         `json:"pointer" example:"student"`
	Pointers []*int            `json:"pointers" example:"1"`
	Array    [2]int            `json:"array" example:"1,2"`
	Structs  []exampleItem     `json:"structs" example:"[{\"id\":1}]"`
	Map      map[string]int    `json:"map" example:"{\"a\":1}"`
	NotJSON  map[string]string `json:"not_json" example:"a"`
	Bytes    []byte            `json:"bytes" example:"aGk="`
	Code     exampleCode       `json:"code" example:"007"`
	Raw      exampleRaw        `json:"raw" example:"7"`
	Any      any               `json:"any" example:"1"`
	Text     string            `json:"text" example:"a,b"`
	Int      *int              `json:"int" example:"7"`
	Bad      int               `json:"bad" example:"N/A"`
}

func TestExampleMatchesSchema(t *testing.T) {
	want := map[string]string{
		"one":      `["student"]`,
		"many":     `["student","teacher"]`,
		"json":     `["Main St, 10"]`,
		"empty":    `[]`,
		"bracket":  `["[draft"]`,
		"ints":     `[1,2]`,
		"bools":    `[true,false]`,
		"times":    `["2026-12-29T17:22:00Z"]`,
		"pointer":  `["student"]`,
		"pointers": `[1]`,
		"array":    `[1,2]`,
		"structs":  `[{"id":1}]`,
		"map":      `{"a":1}`,
		"not_json": `"a"`,
		"bytes":    `"aGk="`,
		"code":     `"007"`,
		"raw":      `7`,
		"any":      `"1"`,
		"text":     `"a,b"`,
		"int":      `7`,
		"bad":      `"N/A"`,
	}

	s := newRegistry().buildStructFields(reflect.TypeFor[exampleFields]())
	if len(s.Properties) != len(want) {
		t.Fatalf("got %d properties, want %d", len(s.Properties), len(want))
	}
	for name, want := range want {
		if got := exampleJSON(t, s.Properties[name].Example); got != want {
			t.Errorf("%s example = %s, want %s", name, got, want)
		}
	}
}

func TestExampleOfListParamsAndForms(t *testing.T) {
	type params struct {
		Tags []string `query:"tags" example:"a,b"`
		IDs  []int    `header:"X-IDs" example:"1"`
	}
	want := map[string]string{"tags": `["a","b"]`, "X-IDs": `[1]`}
	for _, p := range extractParams(params{}, newRegistry()) {
		if got := exampleJSON(t, p.Example); got != want[p.Name] {
			t.Errorf("%s parameter example = %s, want %s", p.Name, got, want[p.Name])
		}
		if got := exampleJSON(t, p.Schema.Example); got != want[p.Name] {
			t.Errorf("%s schema example = %s, want %s", p.Name, got, want[p.Name])
		}
	}

	type form struct {
		Tags []string `form:"tags" example:"a,b"`
	}
	s := newRegistry().formSchema(reflect.TypeFor[form]())
	if got := exampleJSON(t, s.Properties["tags"].Example); got != want["tags"] {
		t.Errorf("form example = %s, want %s", got, want["tags"])
	}
}

func exampleJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
