package openapi

import (
	"encoding/json"
	"mime/multipart"
	"reflect"
	"testing"
)

type formBase struct {
	Source string `form:"source" validate:"required"`
}

type uploadForm struct {
	formBase
	Title    string                  `form:"title" json:"jsonTitle" validate:"required,max=80" doc:"Album title"`
	Tags     []string                `form:"tags"`
	Cover    *multipart.FileHeader   `form:"cover" validate:"required" doc:"Cover image"`
	Extra    *multipart.FileHeader   `form:"extra"`
	Photos   []*multipart.FileHeader `form:"photos" validate:"required"`
	Internal string
	Skipped  string `form:"-"`
}

type contactForm struct {
	Email string `form:"email" validate:"required,email"`
	Age   int    `form:"age"`
}

func TestRequestBody(t *testing.T) {
	const file = `{"type":"string","format":"binary","contentMediaType":"application/octet-stream"}`

	for name, tc := range map[string]struct {
		body any
		want string
	}{
		"json by default": {
			&createReq{},
			`{"required":true,"content":{"application/json":{"schema":{"$ref":"#/components/schemas/createReq"}}}}`,
		},
		"form": {
			Form(&contactForm{}),
			`{"required":true,"content":{"application/x-www-form-urlencoded":{"schema":{
				"type":"object","required":["email"],"properties":{
					"email":{"type":"string","format":"email"},
					"age":{"type":"integer","format":"int64"}}}}}}`,
		},
		"multipart": {
			Multipart(uploadForm{}),
			`{"required":true,"content":{"multipart/form-data":{"schema":{
				"type":"object","required":["source","title","cover","photos"],"properties":{
					"source":{"type":"string"},
					"title":{"type":"string","maxLength":80,"description":"Album title"},
					"tags":{"type":"array","items":{"type":"string"}},
					"cover":{"type":"string","format":"binary","contentMediaType":"application/octet-stream","description":"Cover image"},
					"extra":` + file + `,
					"photos":{"type":"array","items":` + file + `}}}}}}`,
		},
	} {
		op := NewSpec(Config{}).buildOperation("POST", "/x", RouteConfig{Body: tc.body})
		got, err := json.Marshal(op.RequestBody)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(t, got, []byte(tc.want)) {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
	}
}

func TestFormBody_IsNotAComponent(t *testing.T) {
	s := NewSpec(Config{})
	s.buildOperation("POST", "/x", RouteConfig{Body: Multipart(uploadForm{})})
	if len(s.reg.schemas) != 0 {
		t.Errorf("schemas = %v, want none", keys(s.reg.schemas))
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}
