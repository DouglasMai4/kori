package kori

import (
	"context"
	"errors"
	"io"
	"net/http"
)

// settings holds the per-route configuration. Nil fields fall back to the
// enclosing route, if any, and then to the package-level defaults.
type settings struct {
	errorHandler       ErrorHandler
	maxBodyBytes       *int64
	maxMultipartMemory *int64
}

// OnError sets the handler for errors returned by the routes it applies to,
// overriding the default set with SetErrorHandler.
//
//	api := kori.With(mux, kori.OnError(writeAPIError))
//	kori.GET(api, "/users/{id}", getUser)
//
// Middlewares can report errors to the same handler with HandleError.
func OnError(h ErrorHandler) Option {
	return func(ri *RouteInfo) { ri.settings.errorHandler = h }
}

// MaxBodyBytes limits the request body read by BindJSON, BindForm and
// BindMultipart, uploaded files included. A larger body returns a 413 HTTPError.
//
// Without it, only JSON bodies follow SetMaxBodyBytes: URL-encoded forms have
// the 10 MB limit of net/http, and multipart bodies have no limit.
//
//	api := kori.With(mux, kori.MaxBodyBytes(1<<20))
//	kori.POST(api, "/avatar", uploadAvatar, kori.MaxBodyBytes(20<<20))
func MaxBodyBytes(n int64) Option {
	return func(ri *RouteInfo) { ri.settings.maxBodyBytes = &n }
}

// MaxMultipartMemory sets how much of a multipart body BindMultipart keeps in
// memory, overriding SetMaxMultipartMemory. The rest goes to temporary files;
// use MaxBodyBytes to limit the total size.
func MaxMultipartMemory(n int64) Option {
	return func(ri *RouteInfo) { ri.settings.maxMultipartMemory = &n }
}

type settingsKey struct{}

func settingsOf(r *http.Request) settings {
	s, _ := r.Context().Value(settingsKey{}).(settings)
	return s
}

// wrap makes s available to everything that handles the request in next.
func (s settings) wrap(next http.Handler) http.Handler {
	if s.errorHandler == nil && s.maxBodyBytes == nil && s.maxMultipartMemory == nil {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		merged := settingsOf(r)
		if s.errorHandler != nil {
			merged.errorHandler = s.errorHandler
		}
		if s.maxBodyBytes != nil {
			merged.maxBodyBytes = s.maxBodyBytes
		}
		if s.maxMultipartMemory != nil {
			merged.maxMultipartMemory = s.maxMultipartMemory
		}

		req := r.WithContext(context.WithValue(r.Context(), settingsKey{}, merged))
		// net/http removes the temporary files of the original request only.
		defer func() {
			if r.MultipartForm == nil {
				r.MultipartForm = req.MultipartForm
			}
		}()
		next.ServeHTTP(w, req)
	})
}

func limitBody(r *http.Request, n int64) io.ReadCloser {
	return http.MaxBytesReader(nil, r.Body, n)
}

// limitFormBody applies MaxBodyBytes, if set, before net/http parses the form.
func limitFormBody(r *http.Request) {
	if n := settingsOf(r).maxBodyBytes; n != nil && r.Body != nil {
		r.Body = limitBody(r, *n)
	}
}

func bodyError(msg string, err error) *HTTPError {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return NewError(http.StatusRequestEntityTooLarge, "request body too large")
	}
	return BadRequest(msg, err.Error())
}
