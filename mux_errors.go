package kori

import "net/http"

// MuxErrors serves mux, writing its 404 and 405 responses in Kori's error
// format instead of plain text. They go to onError if given, or else to the
// default handler set with SetErrorHandler.
//
//	http.ListenAndServe(":8080", kori.MuxErrors(mux))
//	http.ListenAndServe(":8080", kori.MuxErrors(mux, writeAPIError))
//
// Only requests that match no route are affected: errors written by handlers
// stay as they are. A mux with a "/" route matches everything, so it never
// answers 404 or 405 by itself.
func MuxErrors(mux *http.ServeMux, onError ...ErrorHandler) http.Handler {
	handleError := HandleError
	if len(onError) > 0 {
		handleError = onError[0]
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}

		// Without a pattern, h is the mux's own response: 404, 405 or a redirect.
		res := &muxResponse{header: make(http.Header)}
		h.ServeHTTP(res, r)

		switch res.status {
		case http.StatusNotFound:
			handleError(w, r, NotFound("not found"))
		case http.StatusMethodNotAllowed:
			w.Header()["Allow"] = res.header["Allow"]
			handleError(w, r, NewError(http.StatusMethodNotAllowed, "method not allowed"))
		default:
			mux.ServeHTTP(w, r)
		}
	})
}

// muxResponse records the status and headers of a response and drops its body.
type muxResponse struct {
	header http.Header
	status int
}

func (m *muxResponse) Header() http.Header         { return m.header }
func (m *muxResponse) Write(b []byte) (int, error) { return len(b), nil }
func (m *muxResponse) WriteHeader(status int)      { m.status = status }
