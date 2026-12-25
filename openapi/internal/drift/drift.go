// Package drift connects openapitest, which observes requests, to the openapi
// package, which knows what each route documents.
package drift

import (
	"mime"
	"net/http"
	"strings"

	"github.com/douglasmai4/kori/internal/contract"
)

// Route is the documentation of a route, attached to it by openapi.Spec.Route.
type Route interface {
	// Spec returns the *openapi.Spec that documents the route.
	Spec() any
	// Name returns the method and path of the route.
	Name() string
	// Drift describes how a request departs from the documentation.
	Drift(binds []contract.Bind, res *Response) []string
}

// Response is what a handler sent.
type Response struct {
	Method      string // of the request
	Status      int
	ContentType string
	HasBody     bool
	Hijacked    bool

	// Body is only kept for JSON. It is nil if its encoding can't be read.
	Body []byte
}

// IsJSON reports whether the response declares a JSON body.
func (r *Response) IsJSON() bool { return IsJSON(r.ContentType) }

// IsJSON reports whether contentType is JSON, such as application/problem+json.
func IsJSON(contentType string) bool {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// Succeeded reports whether the status is below 300.
func (r *Response) Succeeded() bool { return r.Status < http.StatusMultipleChoices }
