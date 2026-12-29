package openapi

import (
	"maps"
	"mime/multipart"
	"reflect"
)

const (
	jsonMediaType      = "application/json"
	formMediaType      = "application/x-www-form-urlencoded"
	multipartMediaType = "multipart/form-data"
)

type encodedBody struct {
	v         any
	mediaType string
}

// Form marks a request body read with kori.BindForm. It is documented as
// application/x-www-form-urlencoded, with the names of the `form` tags.
//
//	Body: openapi.Form(ContactForm{})
func Form(body any) any {
	return encodedBody{body, formMediaType}
}

// Multipart marks a request body read with kori.BindMultipart. It is documented
// as multipart/form-data, with the names of the `form` tags and with
// *multipart.FileHeader fields as binary content.
//
//	Body: openapi.Multipart(UploadForm{})
func Multipart(body any) any {
	return encodedBody{body, multipartMediaType}
}

func (s *Spec) requestBody(body any) *RequestBody {
	mediaType, schemaFor := jsonMediaType, s.reg.schemaFor
	if e, ok := body.(encodedBody); ok {
		body, mediaType, schemaFor = e.v, e.mediaType, s.reg.formSchema
	}

	var schema *Schema
	if t := derefType(reflect.TypeOf(body)); t != nil {
		schema = schemaFor(t)
	}

	return &RequestBody{
		Required: true,
		Content:  map[string]MediaType{mediaType: {Schema: schema}},
	}
}

// formSchema describes t as kori binds it from a form: only fields with a
// `form` tag count. It is inlined because its names differ from the JSON
// component of the same type.
func (r *registry) formSchema(t reflect.Type) *Schema {
	s := &Schema{Type: "object"}
	if t.Kind() != reflect.Struct {
		return s
	}

	s.Properties = make(map[string]*Schema)
	for field := range t.Fields() {
		name := field.Tag.Get("form")

		if name == "" && field.Anonymous {
			embedded := r.formSchema(derefType(field.Type))
			maps.Copy(s.Properties, embedded.Properties)
			s.Required = append(s.Required, embedded.Required...)
			continue
		}
		if name == "" || name == "-" || !field.IsExported() {
			continue
		}

		prop := fileSchema(field.Type)
		if prop == nil {
			prop = r.schemaFor(field.Type)
		}
		applyFieldTags(prop, field)
		s.Properties[name] = prop

		if isRequired(field) {
			s.Required = append(s.Required, name)
		}
	}
	return s
}

var (
	fileType  = reflect.TypeFor[*multipart.FileHeader]()
	filesType = reflect.TypeFor[[]*multipart.FileHeader]()
)

func fileSchema(t reflect.Type) *Schema {
	file := &Schema{Type: "string", Format: "binary", ContentMediaType: "application/octet-stream"}
	switch t {
	case fileType:
		return file
	case filesType:
		return &Schema{Type: "array", Items: file}
	}
	return nil
}
