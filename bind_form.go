package kori

import (
	"mime/multipart"
	"net/http"
	"reflect"
	"sync/atomic"

	"github.com/douglasmai4/kori/internal/contract"
)

var multipartMaxMemory atomic.Int64

func init() {
	multipartMaxMemory.Store(32 << 20)
}

// SetMaxMultipartMemory sets the default maximum memory size for multipart form
// parsing, 32 MB if not called. MaxMultipartMemory overrides it for a router,
// group or route.
func SetMaxMultipartMemory(n int64) {
	multipartMaxMemory.Store(n)
}

// BindForm decodes form values from r.PostForm into dst and validates it.
// dst must be a pointer to a struct with `form` tags.
func BindForm(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.Form)
	limitFormBody(r)
	if err := r.ParseForm(); err != nil {
		return bodyError("cannot parse form body", err)
	}
	if err := decodeFormValues(r.PostForm, dst); err != nil {
		return err
	}
	return validateStruct(dst)
}

// BindMultipart decodes multipart form data (values and files) into dst and validates it.
// dst must be a pointer to a struct with `form` tags.
// File fields must be of type *multipart.FileHeader or []*multipart.FileHeader.
func BindMultipart(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.Multipart)
	memory := multipartMaxMemory.Load()
	if n := settingsOf(r).maxMultipartMemory; n != nil {
		memory = *n
	}

	limitFormBody(r)
	if err := r.ParseMultipartForm(memory); err != nil {
		return bodyError("cannot parse multipart form", err)
	}

	mf := r.MultipartForm
	if err := decodeFormValues(mf.Value, dst); err != nil {
		return err
	}
	if err := decodeFormFiles(mf.File, dst); err != nil {
		return err
	}

	return validateStruct(dst)
}

func decodeFormValues(values map[string][]string, dst any) error {
	return decodeStruct(dst, source{
		tag:       "form",
		errPrefix: "invalid form field: ",
		get: func(key string) (string, bool) {
			vals := values[key]
			if len(vals) == 0 {
				return "", false
			}
			return vals[0], true
		},
		values: func(key string) []string { return values[key] },
	})
}

func decodeFormFiles(files map[string][]*multipart.FileHeader, dst any) error {
	rv, err := bindTarget(dst)
	if err != nil {
		return err
	}

	setFileFields(rv, files)
	return nil
}

func setFileFields(rv reflect.Value, files map[string][]*multipart.FileHeader) {
	rt := rv.Type()

	for i := range rt.NumField() {
		field := rt.Field(i)
		fv := rv.Field(i)

		tag := field.Tag.Get("form")
		if tag == "" && field.Anonymous {
			if embedded, ok := embeddedStruct(fv); ok {
				setFileFields(embedded, files)
			}
			continue
		}

		if tag == "" || tag == "-" || !fv.CanSet() {
			continue
		}

		hdrs, ok := files[tag]
		if !ok || len(hdrs) == 0 {
			continue
		}

		switch fv.Type() {
		case fileHeaderPtrType:
			fv.Set(reflect.ValueOf(hdrs[0]))

		case fileHeaderSliceType:
			fv.Set(reflect.ValueOf(hdrs))
		}
	}
}

var (
	fileHeaderPtrType   = reflect.TypeFor[*multipart.FileHeader]()
	fileHeaderSliceType = reflect.TypeFor[[]*multipart.FileHeader]()
)

func isFileType(t reflect.Type) bool {
	return t == fileHeaderPtrType || t == fileHeaderSliceType
}
