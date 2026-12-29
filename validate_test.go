package kori

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateStruct_Passes(t *testing.T) {
	type T struct {
		Name string `json:"name" validate:"required"`
	}
	if err := validateStruct(&T{Name: "ok"}); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestValidateStruct_ReturnsDetails(t *testing.T) {
	type T struct {
		Name  string `json:"name"  validate:"required"`
		Email string `json:"email" validate:"required,email"`
	}

	err := validateStruct(&T{Email: "bad"})
	he := asHTTPError(t, err)

	if he.Status != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", he.Status)
	}
	if he.Message != "validation failed" {
		t.Errorf("message = %q", he.Message)
	}

	details, ok := he.Details.([]ValidationDetail)
	if !ok {
		t.Fatalf("Details type = %T, want []ValidationDetail", he.Details)
	}
	if len(details) != 2 {
		t.Fatalf("got %d details, want 2", len(details))
	}

	byField := map[string]ValidationDetail{}
	for _, d := range details {
		byField[d.Field] = d
	}
	if _, ok := byField["name"]; !ok {
		t.Errorf("expected a detail for json field 'name', got %v", byField)
	}
	if _, ok := byField["email"]; !ok {
		t.Errorf("expected a detail for json field 'email', got %v", byField)
	}
}

func TestValidateStruct_TagNamePriority(t *testing.T) {
	type T struct {
		Page int `query:"page" validate:"min=1"`
	}
	err := validateStruct(&T{Page: 0})
	he := asHTTPError(t, err)
	details := he.Details.([]ValidationDetail)
	if details[0].Field != "page" {
		t.Errorf("Field = %q, want page (from query tag)", details[0].Field)
	}
}

func TestValidationMessages(t *testing.T) {
	cases := []struct {
		name        string
		validate    string
		value       any
		wantTag     string
		wantSnippet string
	}{
		{"required", "required", struct {
			F string `json:"f" validate:"required"`
		}{}, "required", "f is required"},
		{"min_string", "min=3", struct {
			F string `json:"f" validate:"min=3"`
		}{F: "ab"}, "min", "must be at least 3"},
		{"max_string", "max=2", struct {
			F string `json:"f" validate:"max=2"`
		}{F: "abcd"}, "max", "must be at most 2"},
		{"email", "email", struct {
			F string `json:"f" validate:"email"`
		}{F: "nope"}, "email", "valid email address"},
		{"oneof", "oneof=a b", struct {
			F string `json:"f" validate:"oneof=a b"`
		}{F: "c"}, "oneof", "must be one of: a b"},
		{"url", "url", struct {
			F string `json:"f" validate:"url"`
		}{F: "notaurl"}, "url", "valid URL"},
		{"gt", "gt=5", struct {
			F int `json:"f" validate:"gt=5"`
		}{F: 5}, "gt", "greater than 5"},
		{"gte", "gte=5", struct {
			F int `json:"f" validate:"gte=5"`
		}{F: 4}, "gte", "greater than or equal to 5"},
		{"lt", "lt=5", struct {
			F int `json:"f" validate:"lt=5"`
		}{F: 5}, "lt", "less than 5"},
		{"lte", "lte=5", struct {
			F int `json:"f" validate:"lte=5"`
		}{F: 6}, "lte", "less than or equal to 5"},
		{"len", "len=4", struct {
			F string `json:"f" validate:"len=4"`
		}{F: "ab"}, "len", "exactly 4 characters"},
		{"uuid", "uuid", struct {
			F string `json:"f" validate:"uuid"`
		}{F: "x"}, "uuid", "valid UUID"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateStruct(tc.value)
			he := asHTTPError(t, err)
			details := he.Details.([]ValidationDetail)
			if len(details) == 0 {
				t.Fatal("no validation details produced")
			}
			d := details[0]
			if d.Tag != tc.wantTag {
				t.Errorf("Tag = %q, want %q", d.Tag, tc.wantTag)
			}
			if !strings.Contains(d.Message, tc.wantSnippet) {
				t.Errorf("Message = %q, want it to contain %q", d.Message, tc.wantSnippet)
			}
		})
	}
}

func TestValidateStruct_InvalidTagPanics(t *testing.T) {
	type nested struct {
		F string `validate:"emial"`
	}

	for name, tc := range map[string]struct {
		value any
		want  string
	}{
		"unknown rule": {&struct {
			F string `validate:"omitempty,emial"`
		}{}, `unknown rule "emial"`},
		"unknown rule in a nil pointer": {&struct{ N *nested }{}, `on kori.nested.F: unknown rule "emial"`},
		"unknown rule in an empty slice": {&struct {
			N []nested `validate:"dive"`
		}{}, `unknown rule "emial"`},
		"unknown rule on an interface": {&struct {
			F any `validate:"emial"`
		}{}, `unknown rule "emial"`},
		"unknown alternative": {&struct {
			F string `validate:"email|emial"`
		}{}, `unknown rule "emial"`},
		"space after comma": {&struct {
			F string `validate:"required, email"`
		}{}, `unknown rule " email"`},
		"empty rule": {&struct {
			F string `validate:"required,"`
		}{}, "empty rule"},
		"unsupported type": {&struct {
			F bool `validate:"min=1"`
		}{}, `"min" does not support bool`},
		"unsupported dynamic type": {&struct {
			F any `validate:"min=1"`
		}{F: true}, "value of type bool: unsupported type"},
		"dive on a string": {&struct {
			F string `validate:"dive"`
		}{}, `"dive" does not support string`},
		"bad number": {&struct {
			F int `validate:"min=abc"`
		}{}, `"min": strconv.ParseInt: parsing "abc"`},
		"missing number": {&struct {
			F int `validate:"min"`
		}{}, `"min":`},
		"unexpected parameter": {&struct {
			F string `validate:"email=x"`
		}{}, `unexpected parameter "x"`},
		"unknown sibling": {&struct {
			F string `validate:"eqfield=Other"`
		}{}, `unknown field "Other"`},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				err, _ := recover().(error)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("panic = %v, want it to contain %q", err, tc.want)
				}
			}()
			_ = validateStruct(tc.value)
		})
	}
}

func TestValidateStruct_RecursiveTypeAndConcurrency(t *testing.T) {
	type node struct {
		Name string `json:"name" validate:"required"`
		Next *node  `json:"next"`
	}

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			err := validateStruct(&node{Name: "a", Next: &node{}})
			var he *HTTPError
			if !errors.As(err, &he) || len(he.Details.([]ValidationDetail)) != 1 {
				t.Errorf("got %v, want one failure", err)
			}
		})
	}
	wg.Wait()
}

func TestValidateStruct_NaNFailsLimits(t *testing.T) {
	err := validateStruct(&struct {
		F float64 `validate:"max=10"`
	}{math.NaN()})
	if err == nil {
		t.Error("NaN must not satisfy max")
	}
}

func TestValidateStruct_FieldNameSkipsDash(t *testing.T) {
	err := validateStruct(&struct {
		ID string `json:"-" path:"id" validate:"required"`
	}{})
	details := asHTTPError(t, err).Details.([]ValidationDetail)
	if details[0].Field != "id" {
		t.Errorf("Field = %q, want id", details[0].Field)
	}
}

func TestSetValidator(t *testing.T) {
	want := errors.New("custom")
	SetValidator(func(any) error { return want })
	defer SetValidator(nil)

	type input struct {
		F string `validate:"unknown_rule"`
	}
	r := httptest.NewRequest("GET", "/", nil)
	if err := BindQuery(r, &input{}); err != want {
		t.Errorf("err = %v, want the custom error", err)
	}

	SetValidator(nil)
	if err := BindQuery(r, &struct{}{}); err != nil {
		t.Errorf("err = %v, want nil with the built-in validator", err)
	}
}

type pointerAddress struct {
	City string `json:"city" validate:"required"`
}

type PointerBase struct {
	Owner string `json:"owner" validate:"required"`
}

type pointerDay struct{ n int }

func (d pointerDay) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "day-%d", d.n), nil }

func (d *pointerDay) UnmarshalText(b []byte) error {
	_, err := fmt.Sscanf(string(b), "day-%d", &d.n)
	return err
}

func TestBindJSON_Pointer(t *testing.T) {
	type item struct {
		Quantity int `json:"quantity" validate:"min=1"`
	}

	cases := map[string]struct {
		dst  any
		body string
		want []string // field and pointer
	}{
		"top level": {
			&struct{ pointerAddress }{}, `{}`, []string{"city /city"},
		},
		"list of structs": {
			&struct {
				Items []item `json:"items" validate:"dive"`
			}{}, `{"items":[{"quantity":1},{"quantity":0},{"quantity":0}]}`,
			[]string{"quantity /items/1/quantity", "quantity /items/2/quantity"},
		},
		"list of values": {
			&struct {
				Tags []string `json:"tags" validate:"dive,min=2"`
			}{}, `{"tags":["ok","a"]}`, []string{"tags[1] /tags/1"},
		},
		"nested structs": {
			&struct {
				Shipping pointerAddress  `json:"shipping"`
				Billing  *pointerAddress `json:"billing"`
			}{}, `{"billing":{}}`, []string{"city /shipping/city", "city /billing/city"},
		},
		"list in a list": {
			&struct {
				Rows [][]item `json:"rows" validate:"dive,dive"`
			}{}, `{"rows":[[],[{"quantity":1},{}]]}`, []string{"quantity /rows/1/1/quantity"},
		},
		"map with escaped keys": {
			&struct {
				Stock map[string]item `json:"stock" validate:"dive"`
			}{}, `{"stock":{"a/b~c":{}}}`, []string{"quantity /stock/a~1b~0c/quantity"},
		},
		"map key": {
			&struct {
				Stock map[string]int `json:"stock" validate:"dive,keys,min=2,endkeys,min=0"`
			}{}, `{"stock":{"a":1}}`, []string{"stock[a] /stock/a"},
		},
		"map with text keys": {
			&struct {
				Days map[pointerDay]item `json:"days" validate:"dive"`
			}{}, `{"days":{"day-3":{}}}`, []string{"quantity /days/day-3/quantity"},
		},
		"map with keys that print differently": {
			&struct {
				Months map[time.Month]item `json:"months" validate:"dive"`
			}{}, `{"months":{"3":{}}}`, []string{"quantity /months/3/quantity"},
		},
		"embedded struct": {
			&struct {
				PointerBase
			}{}, `{}`, []string{"owner /owner"},
		},
		"embedded struct with a name": {
			&struct {
				PointerBase `json:"base"`
			}{}, `{}`, []string{"owner /base/owner"},
		},
		"field without a json tag": {
			&struct {
				Page int `query:"page" validate:"min=1"`
			}{}, `{}`, []string{"page /Page"},
		},
		"field outside the json": {
			&struct {
				ID    string           `json:"-" path:"id" validate:"required"`
				Extra []pointerAddress `json:"-" validate:"min=1"`
				Name  string           `json:"name" validate:"required"`
			}{}, `{}`, []string{"id ", "Extra ", "name /name"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := BindJSON(httptest.NewRequest("POST", "/", strings.NewReader(tc.body)), tc.dst)
			var got []string
			for _, d := range asHTTPError(t, err).Details.([]ValidationDetail) {
				got = append(got, d.Field+" "+d.Pointer)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBindQuery_NoPointer(t *testing.T) {
	err := BindQuery(httptest.NewRequest("GET", "/", nil), &struct {
		Page int `query:"page" validate:"min=1"`
	}{})
	body, _ := json.Marshal(asHTTPError(t, err).Details)
	if strings.Contains(string(body), "pointer") {
		t.Errorf("got %s, want no pointer", body)
	}
}
