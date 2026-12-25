package kori

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type nonFlusher struct {
	h      http.Header
	status int
}

func (n *nonFlusher) Header() http.Header       { return n.h }
func (n *nonFlusher) Write([]byte) (int, error) { return 0, nil }
func (n *nonFlusher) WriteHeader(status int)    { n.status = status }

type errWriter struct{ h http.Header }

func (e *errWriter) Header() http.Header       { return e.h }
func (e *errWriter) Write([]byte) (int, error) { return 0, errors.New("connection reset") }
func (e *errWriter) WriteHeader(int)           {}
func (e *errWriter) Flush()                    {}

func TestNewSSEWriter_SetsHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	s, err := NewSSEWriter(rec)
	if err != nil {
		t.Fatalf("NewSSEWriter: %v", err)
	}
	if s == nil {
		t.Fatal("SSEWriter is nil")
	}

	h := rec.Header()
	checks := map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
	}
	for k, want := range checks {
		if got := h.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	if got, ok := h["Connection"]; ok {
		t.Errorf("Connection = %q, want none: HTTP/2 forbids it", got)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

type wrappedWriter struct{ http.ResponseWriter }

func (w wrappedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestNewSSEWriter_WrappedWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	s, err := NewSSEWriter(wrappedWriter{wrappedWriter{rec}})
	if err != nil {
		t.Fatalf("NewSSEWriter: %v", err)
	}
	rec.Flushed = false
	if err := s.SendData("x"); err != nil {
		t.Fatal(err)
	}
	if !rec.Flushed || rec.Body.String() != "data: x\n\n" {
		t.Errorf("flushed = %v, body = %q", rec.Flushed, rec.Body)
	}
}

func TestNewSSEWriter_NoFlusher(t *testing.T) {
	w := &nonFlusher{h: http.Header{}}
	for _, w := range []http.ResponseWriter{w, wrappedWriter{w}} {
		_, err := NewSSEWriter(w)
		if !errors.Is(err, ErrStreamingNotSupported) {
			t.Errorf("err = %v, want ErrStreamingNotSupported", err)
		}
	}
	if len(w.h) != 0 || w.status != 0 {
		t.Errorf("response written before the error: status=%d header=%v", w.status, w.h)
	}
}

func TestNewSSEWriter_KeepsCacheControl(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Cache-Control", "no-cache, no-transform")
	if _, err := NewSSEWriter(rec); err != nil {
		t.Fatal(err)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache, no-transform" {
		t.Errorf("Cache-Control = %q, want the value set by the handler", got)
	}
}

// goneWriter behaves like a connection whose client left before the first flush.
type goneWriter struct{ *httptest.ResponseRecorder }

var errGone = errors.New("connection reset")

func (goneWriter) FlushError() error { return errGone }

func TestNewSSEWriter_ClientGoneIsNotAHandlerError(t *testing.T) {
	var handled, sendErr error
	mux := http.NewServeMux()
	GET(mux, "/events", func(w http.ResponseWriter, r *http.Request) error {
		s, err := NewSSEWriter(w)
		if err != nil {
			return err
		}
		sendErr = s.SendData("x")
		if err := s.Ping(); err != errGone {
			t.Errorf("Ping = %v, want %v", err, errGone)
		}
		return nil
	}, OnError(func(w http.ResponseWriter, r *http.Request, err error) { handled = err }))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(goneWriter{rec}, httptest.NewRequest("GET", "/events", nil))

	if handled != nil {
		t.Errorf("error handler got %v after the response started", handled)
	}
	if sendErr != errGone {
		t.Errorf("SendData = %v, want %v", sendErr, errGone)
	}
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("response = %d %q, want 200 without a body", rec.Code, rec.Body)
	}
}

func TestSSE_Send_FullEvent(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	err := s.Send(SSEEvent{
		ID:    "1",
		Event: "update",
		Data:  "hello",
		Retry: 3000,
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	want := "id: 1\nevent: update\nretry: 3000\ndata: hello\n\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("frame = %q, want %q", got, want)
	}
}

func TestSSE_Send_MultilineDataSplit(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	if err := s.SendData("a\nb\r\nc\rid: d"); err != nil {
		t.Fatal(err)
	}
	want := "data: a\ndata: b\ndata: c\ndata: id: d\n\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("frame = %q, want %q", got, want)
	}
}

func TestSSE_Send_RejectsLineBreaks(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	for _, br := range []string{"\n", "\r", "\r\n"} {
		for _, e := range []SSEEvent{{ID: "1" + br + "data: x"}, {Event: "a" + br + "data: x"}} {
			if err := s.Send(e); !errors.Is(err, ErrInvalidSSEEvent) {
				t.Errorf("Send(%#v) = %v, want ErrInvalidSSEEvent", e, err)
			}
		}
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want nothing", rec.Body)
	}
}

func TestSSE_SendData_Minimal(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	if err := s.SendData("x"); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != "data: x\n\n" {
		t.Errorf("frame = %q, want %q", got, "data: x\n\n")
	}
}

func TestSSE_SendJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	if err := s.SendJSON(map[string]int{"n": 7}); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != "data: {\"n\":7}\n\n" {
		t.Errorf("frame = %q", got)
	}
}

func TestSSE_SendJSON_MarshalError(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	err := s.SendJSON(make(chan int))
	if err == nil {
		t.Fatal("expected marshal error, got nil")
	}
	if strings.Contains(rec.Body.String(), "data:") {
		t.Errorf("unexpected data frame written: %q", rec.Body.String())
	}
}

func TestSSE_Ping(t *testing.T) {
	rec := httptest.NewRecorder()
	s, _ := NewSSEWriter(rec)

	if err := s.Ping(); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != ": ping\n\n" {
		t.Errorf("ping = %q, want %q", got, ": ping\n\n")
	}
}

func TestSSE_Send_WriteErrorPropagates(t *testing.T) {
	w := &errWriter{h: http.Header{}}
	s := &SSEWriter{w: w, rc: http.NewResponseController(w)}

	if err := s.Send(SSEEvent{Data: "x"}); err == nil {
		t.Error("expected write error to propagate from Send")
	}
	if err := s.SendData("y"); err == nil {
		t.Error("expected write error to propagate from SendData")
	}
	if err := s.Ping(); err == nil {
		t.Error("expected write error to propagate from Ping")
	}
}
