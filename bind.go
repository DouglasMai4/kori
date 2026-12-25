package kori

import (
	"encoding"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/douglasmai4/kori/internal/contract"
)

// ErrInvalidBindTarget is returned when the Bind destination is not a non-nil pointer to a struct.
var ErrInvalidBindTarget = errors.New("kori: bind target must be a non-nil pointer to a struct")

var maxBodyBytes atomic.Int64

func init() {
	maxBodyBytes.Store(4 << 20)
}

// SetMaxBodyBytes sets the default maximum size of a JSON request body, 4 MB
// if not called. MaxBodyBytes overrides it for a router, group or route.
func SetMaxBodyBytes(n int64) {
	maxBodyBytes.Store(n)
}

// BindQuery decodes URL query parameters into dst and validates it.
// dst must be a pointer to a struct with `query` tags.
//
//	var params ListUsersParams
//	kori.BindQuery(r, &params)
func BindQuery(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.Query)
	if err := decodeQuery(r, dst); err != nil {
		return err
	}

	return validateStruct(dst)
}

// BindPath decodes path parameters (http.Request.PathValue) into dst and validates it.
// dst must be a pointer to a struct with `path` tags.
//
//	var params UserParams
//	kori.BindPath(r, &params)
func BindPath(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.Path)
	if err := decodePath(r, dst); err != nil {
		return err
	}

	return validateStruct(dst)
}

// BindHeader decodes HTTP headers into dst and validates it.
// dst must be a pointer to a struct with `header` tags.
func BindHeader(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.Header)
	if err := decodeHeader(r, dst); err != nil {
		return err
	}

	return validateStruct(dst)
}

// BindJSON decodes the request body as JSON into dst and validates it.
// Body is limited to 4 MB by default; configure it with
// MaxBodyBytes or SetMaxBodyBytes.
// Returns a 413 HTTPError if the body exceeds the limit and a 422 HTTPError
// on validation failure.
func BindJSON(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.JSON)
	if _, err := bindTarget(dst); err != nil {
		return err
	}

	if r.Body == nil || r.Body == http.NoBody {
		return validateStruct(dst)
	}

	limit := maxBodyBytes.Load()
	if n := settingsOf(r).maxBodyBytes; n != nil {
		limit = *n
	}

	data, err := io.ReadAll(limitBody(r, limit))
	defer r.Body.Close()

	if err != nil {
		return bodyError("cannot read request body", err)
	}

	if len(data) == 0 {
		return validateStruct(dst)
	}

	if err := json.Unmarshal(data, dst); err != nil {
		return BadRequest("invalid JSON body", err.Error())
	}

	return validateStruct(dst)
}

// Bind decodes path, query, and header params into dst and validates it.
// Convenience wrapper around BindPath + BindQuery + BindHeader.
func Bind(r *http.Request, dst any) error {
	contract.RecordBind(r, dst, contract.Path, contract.Query, contract.Header)
	if err := decodePath(r, dst); err != nil {
		return err
	}

	if err := decodeQuery(r, dst); err != nil {
		return err
	}

	if err := decodeHeader(r, dst); err != nil {
		return err
	}

	return validateStruct(dst)
}

type source struct {
	tag       string
	errPrefix string
	get       func(key string) (string, bool)
	values    func(key string) []string
}

func decodePath(r *http.Request, dst any) error {
	return decodeStruct(dst, source{
		tag:       "path",
		errPrefix: "invalid path param: ",
		get: func(key string) (string, bool) {
			v := r.PathValue(key)
			return v, v != ""
		},
	})
}

func decodeQuery(r *http.Request, dst any) error {
	q := r.URL.Query()
	return decodeStruct(dst, source{
		tag:       "query",
		errPrefix: "invalid query param: ",
		get: func(key string) (string, bool) {
			v := q.Get(key)
			return v, v != ""
		},
		values: func(key string) []string { return q[key] },
	})
}

func decodeHeader(r *http.Request, dst any) error {
	return decodeStruct(dst, source{
		tag:       "header",
		errPrefix: "invalid header param: ",
		get: func(key string) (string, bool) {
			v := r.Header.Get(key)
			return v, v != ""
		},
	})
}

func bindTarget(dst any) (reflect.Value, error) {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, ErrInvalidBindTarget
	}

	return rv.Elem(), nil
}

func decodeStruct(dst any, src source) error {
	rv, err := bindTarget(dst)
	if err != nil {
		return err
	}

	return decodeFields(rv, src)
}

func decodeFields(rv reflect.Value, src source) error {
	rt := rv.Type()

	for i := range rt.NumField() {
		field := rt.Field(i)
		fv := rv.Field(i)

		tag := field.Tag.Get(src.tag)
		if tag == "-" {
			continue
		}

		if tag == "" {
			if field.Anonymous {
				if err := decodeEmbedded(fv, src); err != nil {
					return err
				}
			}
			continue
		}

		if !fv.CanSet() || isFileType(fv.Type()) {
			continue
		}

		if err := decodeField(fv, tag, src); err != nil {
			return BadRequest(src.errPrefix+tag, err.Error())
		}
	}

	return nil
}

func decodeEmbedded(fv reflect.Value, src source) error {
	if fv, ok := embeddedStruct(fv); ok {
		return decodeFields(fv, src)
	}

	return nil
}

// embeddedStruct returns the struct whose fields fv promotes, allocating it if
// fv is a nil pointer.
func embeddedStruct(fv reflect.Value) (reflect.Value, bool) {
	if fv.Kind() == reflect.Pointer {
		if fv.Type().Elem().Kind() != reflect.Struct {
			return fv, false
		}

		if fv.IsNil() {
			if !fv.CanSet() {
				return fv, false
			}
			fv.Set(reflect.New(fv.Type().Elem()))
		}

		fv = fv.Elem()
	}

	return fv, fv.Kind() == reflect.Struct && !isTextUnmarshaler(fv.Type())
}

func decodeField(fv reflect.Value, key string, src source) error {
	if fv.Kind() == reflect.Slice && !isTextUnmarshaler(fv.Type()) {
		if src.values == nil {
			return nil
		}

		vals := splitValues(src.values(key))
		if len(vals) == 0 {
			return nil
		}

		return setSlice(fv, vals)
	}

	raw, ok := src.get(key)
	if !ok {
		return nil
	}

	return setScalar(fv, raw)
}

func splitValues(raw []string) []string {
	var vals []string
	for _, v := range raw {
		for part := range strings.SplitSeq(v, ",") {
			if s := strings.TrimSpace(part); s != "" {
				vals = append(vals, s)
			}
		}
	}

	return vals
}

var textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()

func isTextUnmarshaler(t reflect.Type) bool {
	return reflect.PointerTo(t).Implements(textUnmarshalerType)
}

func setScalar(fv reflect.Value, raw string) error {
	if fv.Kind() == reflect.Pointer {
		fv.Set(reflect.New(fv.Type().Elem()))
		fv = fv.Elem()
	}

	if isTextUnmarshaler(fv.Type()) {
		return fv.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw))
	}

	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetInt(n)

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetUint(n)

	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetFloat(n)

	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	}

	return nil
}

func setSlice(fv reflect.Value, vals []string) error {
	elemType := fv.Type().Elem()
	slice := reflect.MakeSlice(fv.Type(), len(vals), len(vals))

	for i, v := range vals {
		elem := reflect.New(elemType).Elem()
		if err := setScalar(elem, v); err != nil {
			return err
		}
		slice.Index(i).Set(elem)
	}

	fv.Set(slice)
	return nil
}
