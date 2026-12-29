package kori

import (
	"net/http"
	"reflect"
	"sync/atomic"
)

var customValidator atomic.Pointer[func(v any) error]

// SetValidator replaces the built-in validator used by every Bind function.
// fn receives the bind destination, and its error is returned as is: return an
// *HTTPError to control the response. A nil fn restores the built-in validator.
func SetValidator(fn func(v any) error) {
	if fn == nil {
		customValidator.Store(nil)
		return
	}
	customValidator.Store(&fn)
}

// ValidationDetail describes a single field validation error.
// Returned as Details in the 422 HTTPError response.
//
// Field is the name of the field alone. Pointer locates it in the request body
// as a JSON Pointer (RFC 6901), such as /items/1/quantity. Only BindJSON sets
// it, and only for fields that are part of the JSON.
type ValidationDetail struct {
	Field   string `json:"field"`
	Pointer string `json:"pointer,omitempty"`
	Tag     string `json:"tag"`
	Param   string `json:"param,omitempty"`
	Message string `json:"message"`
}

func validateStruct(v any) error { return validate(v, false) }

// validateJSON is validateStruct for values decoded from a JSON body.
func validateJSON(v any) error { return validate(v, true) }

// validate panics if a `validate` tag is invalid, since that is a bug in
// the program and ignoring the tag would let bad input through.
func validate(v any, isJSON bool) error {
	if fn := customValidator.Load(); fn != nil {
		return (*fn)(v)
	}

	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}

	run := validation{inJSON: isJSON}
	run.structFields(rv)

	if len(run.details) == 0 {
		return nil
	}

	return &HTTPError{
		Status:  http.StatusUnprocessableEntity,
		Message: "validation failed",
		Details: run.details,
	}
}

func validationMessage(field, tag, param string) string {
	switch tag {
	case "required", "required_if", "required_unless", "required_with",
		"required_with_all", "required_without", "required_without_all":
		return field + " is required"
	case "min":
		return field + " must be at least " + param
	case "max":
		return field + " must be at most " + param
	case "email":
		return field + " must be a valid email address"
	case "uuid", "uuid3", "uuid4", "uuid5":
		return field + " must be a valid UUID"
	case "oneof":
		return field + " must be one of: " + param
	case "url", "uri", "http_url":
		return field + " must be a valid URL"
	case "gt", "gtfield":
		return field + " must be greater than " + orNow(param)
	case "gte", "gtefield":
		return field + " must be greater than or equal to " + orNow(param)
	case "lt", "ltfield":
		return field + " must be less than " + orNow(param)
	case "lte", "ltefield":
		return field + " must be less than or equal to " + orNow(param)
	case "len":
		return field + " must have exactly " + param + " characters"
	case "eq", "eqfield":
		return field + " must be equal to " + param
	case "ne", "nefield":
		return field + " must not be equal to " + param
	case "alpha":
		return field + " must contain only letters"
	case "alphanum":
		return field + " must contain only letters and numbers"
	case "numeric", "number":
		return field + " must be a number"
	case "boolean":
		return field + " must be a boolean"
	case "lowercase":
		return field + " must be lowercase"
	case "uppercase":
		return field + " must be uppercase"
	case "contains":
		return field + " must contain " + param
	case "excludes":
		return field + " must not contain " + param
	case "startswith":
		return field + " must start with " + param
	case "endswith":
		return field + " must end with " + param
	case "datetime":
		return field + " must match the format " + param
	case "e164":
		return field + " must be a valid E.164 phone number"
	case "ip", "ipv4", "ipv6":
		return field + " must be a valid IP address"
	case "unique":
		return field + " must not have duplicates"
	default:
		return field + " is invalid"
	}
}

// orNow names the reference of time comparisons, which take no parameter.
func orNow(param string) string {
	if param == "" {
		return "the current time"
	}
	return param
}
