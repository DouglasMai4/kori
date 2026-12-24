package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/douglasmai4/kori"
)

func TestCustomValidator(t *testing.T) {
	kori.SetValidator(newValidator())
	defer kori.SetValidator(nil)

	mux := http.NewServeMux()
	kori.POST(mux, "/", createPayment)

	for body, want := range map[string]int{
		`{"card":"4242424242424242"}`: http.StatusNoContent,
		`{"card":"1234"}`:             http.StatusUnprocessableEntity,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if w.Code != want {
			t.Errorf("%s: status = %d, want %d", body, w.Code, want)
		}
	}
}

// builtin validates v with Kori's own validator: without a body, BindJSON
// leaves v as it is.
func builtin(v any) error {
	return kori.BindJSON(httptest.NewRequest("POST", "/", nil), v)
}

// failures lists "field tag=param" for each failure, or "panic".
func failures(validate func(v any) error, v any) (out []string) {
	defer func() {
		if recover() != nil {
			out = []string{"panic"}
		}
	}()

	err := validate(v)
	if err == nil {
		return nil
	}
	he, ok := errors.AsType[*kori.HTTPError](err)
	if !ok {
		return []string{err.Error()}
	}
	for _, d := range he.Details.([]kori.ValidationDetail) {
		out = append(out, fmt.Sprintf("%s %s=%s", d.Field, d.Tag, d.Param))
	}
	return out
}

func compare(t *testing.T, reference func(v any) error, v any) {
	t.Helper()
	got, want := failures(builtin, v), failures(reference, v)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%T\n  value %+v\n  kori       %q\n  playground %q", v, reflect.ValueOf(v).Elem(), got, want)
	}
}

type level string

type uuidLike [2]byte

func (u uuidLike) String() string {
	if u[0] == 0 {
		return "invalid"
	}
	return "9f1c2d3e-4b5a-4c6d-8e7f-0123456789ab"
}

func ptr[T any](v T) *T { return &v }

var texts = []string{
	"", " ", "a", "ab", "abc", "ABC", "aBc1", "ação", "日本", "red", "light blue", "7d", "a,b", "a|b",
	"0", "1", "12", "-1", "+1.5", "1.", ".5", "1e3", "true", "T", "yes",
	"user@example.com", "user.name+tag@mail.example.co", "user@example", "user@@example.com",
	"@example.com", "user@", "user@.com", "user@example..com", ".user@example.com", "user.@example.com",
	"us..er@example.com", "user@example.com.", "user name@example.com", "User <user@example.com>",
	"user@example.c", "user@example.123", "user@example.c0m", "user@example.co1", "user@-example.com",
	"user@example-.com", "user@exa_mple.com", "user@exa-mple.com", "user@[127.0.0.1]", "joão@exemplo.com",
	"user@münchen.de", "o'brien@example.com", "user@example.com\n", "user😀@example.com", "a@b@c.com",
	"http://example.com", "https://example.com/a?b=c#d", "HTTP://EXAMPLE.COM", "ftp://example.com",
	"example.com", "//example.com", "/path", "http://", "http:///path", "mailto:a@b.com", "file:///", "file:///tmp/x",
	"http://exa mple.com", "http://[::1]:80", "http://a.com:port", "#frag", "javascript:alert(1)", "x:#f",
	"9f1c2d3e-4b5a-4c6d-8e7f-0123456789ab", "9F1C2D3E-4B5A-4C6D-8E7F-0123456789AB",
	"9f1c2d3e-4b5a-3c6d-0e7f-0123456789ab", "9f1c2d3e-4b5a-5c6d-be7f-0123456789ab",
	"9f1c2d3e-4b5a-4c6d-0e7f-0123456789ab", "9f1c2d3e4b5a4c6d8e7f0123456789ab", "9f1c2d3e-4b5a-4c6d-8e7f-0123456789ag",
	"+5511999998888", "5511999998888", "+0511999998888", "+123", "+1234567890123456",
	"127.0.0.1", "::1", "::ffff:1.2.3.4", "fe80::1%eth0", "256.1.1.1", "01.2.3.4",
	"2026-12-24", "2026-13-01", "2026-12-24T10:00:00Z",
	strings.Repeat("x", 64), strings.Repeat("x", 65), strings.Repeat("é", 64),
}

var textTags = []string{
	"required", "omitempty", "omitnil", "omitempty,max=64", "required,min=2,max=120", "min=0", "max=2", "len=2", "len=3",
	"gt=2", "gte=2", "lt=2", "lte=2", "eq=abc", "ne=abc", "eq=", "eq=a0x2Cb", "eq=a0x7Cb",
	"oneof=red green", "oneof='light blue' red", "required,oneof=7d 30d 90d",
	"email", "required,email", "url", "uri", "http_url", "uuid", "uuid3", "uuid4", "uuid5",
	"alpha", "alphanum", "numeric", "number", "boolean", "lowercase", "uppercase",
	"contains=a", "excludes=a", "startswith=a", "endswith=c", "e164", "ip", "ipv4", "ipv6",
	"datetime=2006-01-02", "omitempty,email|url",
}

// On nil values, playground reports only the first alternative.
var alternativeTags = []string{"email|uuid", "len=2|eq=abc", "required,email|e164,max=20"}

var numberTags = []string{
	"required", "omitempty", "omitnil", "omitempty,min=0,max=50", "omitempty,min=1,max=100", "min=1", "max=2", "len=2",
	"gt=2", "gte=2", "lt=2", "lte=2", "eq=2", "ne=2", "min=0x02", "numeric", "number",
}

var sliceTags = []string{
	"required", "omitempty", "omitnil", "max=1", "min=1", "len=2", "eq=1", "ne=1", "gt=1", "unique",
	"omitempty,max=2,dive", "omitempty,max=2,dive,max=2", "required,min=1,dive,required,min=2", "dive,omitempty,email",
	"required,min=1,max=30,dive",
}

// run validates a struct with one field for every tag and value.
func run[T any](t *testing.T, tags []string, values ...T) {
	reference := newValidator()
	for _, tag := range tags {
		typ := reflect.StructOf([]reflect.StructField{{
			Name: "F",
			Type: reflect.TypeFor[T](),
			Tag:  reflect.StructTag(fmt.Sprintf(`json:"f" validate:%q`, tag)),
		}})
		for _, value := range values {
			v := reflect.New(typ)
			v.Elem().Field(0).Set(reflect.ValueOf(&value).Elem())
			compare(t, reference, v.Interface())
		}
	}
}

func TestSameResults_Text(t *testing.T) {
	pointers := []*string{nil}
	levels := []level{}
	anys := []any{nil}
	for _, s := range texts {
		pointers = append(pointers, &s)
		levels = append(levels, level(s))
		anys = append(anys, s, &s)
	}
	run(t, textTags, texts...)
	run(t, alternativeTags, texts...)
	run(t, alternativeTags, pointers[1:]...)
	run(t, textTags, pointers...)
	run(t, textTags, levels...)
	run(t, textTags, anys...)
	run(t, []string{"uuid", "uuid4", "required,uuid"}, uuidLike{}, uuidLike{1}, uuidLike{0, 1})
}

func TestSameResults_Numbers(t *testing.T) {
	run(t, append(numberTags, "oneof=1 2", "eq=1|eq=2"), 0, 1, 2, 3, -1, 100, 101)
	run(t, append(numberTags, "oneof=1 2"), nil, ptr(0), ptr(2), ptr(3))
	run(t, append(numberTags, "oneof=1 2"), uint8(0), 1, 2, 255)
	run(t, append(numberTags, "gt=1.5"), 0, 1.5, 2, 2.0001, -1)
	run(t, append(numberTags, "gt=0.1"), float32(0), 0.1, 2)
	run(t, append(numberTags, "oneof=1 2"), any(nil), any(2), any(ptr(3)))
	run(t, []string{"min=1s", "max=1000", "eq=1m"}, 0, time.Second, time.Minute)
	run(t, []string{"required", "omitempty", "eq=true", "ne=true", "boolean"}, true, false)
	run(t, []string{"required", "eq=true", "omitempty,eq=true"}, nil, ptr(true), ptr(false))
	run(t, []string{"required", "omitempty", "gt", "gte", "lt", "lte", "omitempty,gt"},
		time.Time{}, time.Now().Add(time.Hour), time.Now().Add(-time.Hour))
}

func TestSameResults_Collections(t *testing.T) {
	run(t, sliceTags, nil, []string{}, []string{""}, []string{"a"}, []string{"abc", "abc"}, []string{"a@b.co", "x", "yy"})
	run(t, sliceTags, nil, &[]string{}, &[]string{"abc", "abc"}, ptr([]string(nil)))
	run(t, sliceTags[:len(sliceTags)-3], nil, []*string{nil}, []*string{nil, nil}, []*string{ptr("a"), ptr("a")})
	run(t, sliceTags, [2]string{}, [2]string{"a", "b"})
	run(t, append(sliceTags, "dive,keys,min=2,endkeys", "dive,keys,min=2,endkeys,max=1", "dive,keys,alpha,endkeys,required"),
		nil, map[string]string{}, map[string]string{"a": "x"}, map[string]string{"abc": ""}, map[string]string{"1": ""})
	run(t, []string{"required,dive,min=2", "dive"}, any(nil), any([]string{"a", "bc"}))
}

type address struct {
	Street string `json:"street" validate:"required"`
	Zip    *int   `json:"zip,omitempty" validate:"omitempty,min=10"`
}

type embedded struct {
	Slug string `query:"slug" validate:"required,lowercase"`
}

type nested struct {
	embedded
	Plain     address
	Required  address             `json:"required" validate:"required"`
	Omitted   address             `json:"omitted" validate:"omitempty"`
	Pointer   *address            `json:"pointer"`
	Must      *address            `json:"must" validate:"required"`
	Skipped   address             `json:"skipped" validate:"-"`
	List      []address           `json:"list" validate:"max=2,dive"`
	Undived   []address           `json:"undived"`
	Pointers  []*address          `json:"pointers" validate:"dive"`
	Strict    []*address          `json:"strict" validate:"dive,required"`
	Map       map[string]*address `json:"map" validate:"dive"`
	Any       any                 `json:"any"`
	Recursive *nested             `json:"recursive"`
	When      time.Time           `json:"when" validate:"required"`
	Other     time.Time
	private   string
}

func TestSameResults_Structs(t *testing.T) {
	reference := newValidator()
	ok, bad := address{Street: "a", Zip: ptr(10)}, address{Zip: ptr(1)}
	for _, v := range []*nested{
		{},
		{embedded: embedded{"ABC"}, Required: bad, Omitted: bad, Pointer: &bad, Must: &bad, Skipped: bad, Any: bad},
		{List: []address{ok, bad, ok}, Undived: []address{bad}, Pointers: []*address{&ok, nil, &bad}},
		{Strict: []*address{nil, &ok, &bad}, Map: map[string]*address{"x": &bad}, Any: &bad},
		{Recursive: &nested{Must: &ok, Recursive: &nested{}}, When: time.Now()},
	} {
		compare(t, reference, v)
	}
}

type siblings struct {
	Kind    string     `json:"kind"`
	Count   int        `json:"count"`
	On      bool       `json:"on"`
	Ref     *string    `json:"ref"`
	If      string     `json:"if" validate:"required_if=Kind a Count 1"`
	IfBool  *string    `json:"if_bool" validate:"required_if=On true"`
	IfNil   string     `json:"if_nil" validate:"required_if=Ref nil"`
	IfRef   string     `json:"if_ref" validate:"required_if=Ref x,omitempty,min=2"`
	Unless  string     `json:"unless" validate:"required_unless=Kind a Count 1"`
	With    string     `json:"with" validate:"required_with=Kind Ref"`
	WithAll string     `json:"with_all" validate:"required_with_all=Kind Ref"`
	Without string     `json:"without" validate:"required_without=Kind Ref"`
	WoAll   *string    `json:"wo_all" validate:"required_without_all=Kind Ref"`
	Same    string     `json:"same" validate:"eqfield=Kind"`
	SameRef string     `json:"same_ref" validate:"eqfield=Ref"`
	Not     string     `json:"not" validate:"nefield=Kind"`
	NotRef  string     `json:"not_ref" validate:"nefield=Ref"`
	Gt      int        `json:"gt" validate:"gtfield=Count"`
	Lte     *int       `json:"lte" validate:"omitempty,ltefield=Count"`
	Start   time.Time  `json:"start"`
	End     time.Time  `json:"end" validate:"gtfield=Start"`
	EndPtr  *time.Time `json:"end_ptr" validate:"omitempty,gtefield=Start"`
}

func TestSameResults_Siblings(t *testing.T) {
	reference := newValidator()
	now := time.Now()
	for _, kind := range []string{"", "a", "b"} {
		for _, count := range []int{0, 1} {
			for _, on := range []bool{false, true} {
				for _, ref := range []*string{nil, ptr(""), ptr("x"), ptr("a")} {
					for _, text := range []string{"", "a", "x"} {
						compare(t, reference, &siblings{
							Kind: kind, Count: count, On: on, Ref: ref,
							If: text, IfNil: text, IfRef: text, Unless: text, With: text, WithAll: text, Without: text,
							Same: text, SameRef: text, Not: text, NotRef: text, Gt: 1, Lte: ptr(1),
							Start: now, End: now.Add(time.Duration(count)), EndPtr: &now,
						})
					}
				}
			}
		}
	}
}

func FuzzSameResults(f *testing.F) {
	type input struct {
		Email    string `validate:"email"`
		URL      string `validate:"url"`
		URI      string `validate:"uri"`
		HTTPURL  string `validate:"http_url"`
		UUID     string `validate:"uuid"`
		UUID4    string `validate:"uuid4"`
		Numeric  string `validate:"numeric"`
		Alphanum string `validate:"alphanum"`
		E164     string `validate:"e164"`
		IP       string `validate:"ip"`
		IPv4     string `validate:"ipv4"`
		Max      string `validate:"max=10"`
		OneOf    string `validate:"oneof='a b' c"`
	}
	for _, s := range texts {
		f.Add(s)
	}
	reference := newValidator()
	f.Fuzz(func(t *testing.T, s string) {
		compare(t, reference, &input{s, s, s, s, s, s, s, s, s, s, s, s, s})
	})
}
