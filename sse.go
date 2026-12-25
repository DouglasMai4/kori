package kori

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ErrStreamingNotSupported is returned when neither the ResponseWriter nor any
// writer it wraps (see http.ResponseController) can flush, as SSE requires.
var ErrStreamingNotSupported = errors.New("kori: response writer does not support streaming (does not implement http.Flusher)")

// ErrInvalidSSEEvent is returned by Send when the ID or Event of an event has a
// line break, which would let its value add fields or events to the stream.
var ErrInvalidSSEEvent = errors.New("kori: SSE event ID and name must not contain line breaks")

// sseLineBreaks normalizes the three line breaks that SSE clients recognize.
var sseLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// SSEEvent represents a single Server-Sent Event.
// Data may have several lines; ID and Event may not.
type SSEEvent struct {
	ID    string
	Event string
	Data  string
	Retry int
}

// SSEWriter writes Server-Sent Events to an http.ResponseWriter.
type SSEWriter struct {
	w        http.ResponseWriter
	rc       *http.ResponseController
	startErr error
}

// NewSSEWriter creates an SSEWriter, sets the SSE headers, and flushes the
// initial response. A Cache-Control header that is already set is kept;
// otherwise it is "no-cache".
//
// The only error it returns is ErrStreamingNotSupported, before writing
// anything, if the ResponseWriter does not support flushing. A handler can
// return it as is. If the client is already gone, the first Send or Ping
// reports it.
func NewSSEWriter(w http.ResponseWriter) (*SSEWriter, error) {
	if !canFlush(w) {
		return nil, ErrStreamingNotSupported
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-cache")
	}
	h.Set("X-Accel-Buffering", "no")

	w.WriteHeader(http.StatusOK)

	s := &SSEWriter{w: w, rc: http.NewResponseController(w)}
	s.startErr = s.rc.Flush()
	return s, nil
}

// canFlush looks for a writer that http.ResponseController can flush, without
// flushing it, so that the response is still untouched if there is none.
func canFlush(w http.ResponseWriter) bool {
	for {
		switch t := w.(type) {
		case http.Flusher, interface{ FlushError() error }:
			return true
		case interface{ Unwrap() http.ResponseWriter }:
			w = t.Unwrap()
		default:
			return false
		}
	}
}

// Send writes event to the stream and flushes immediately.
//
// Returns ErrInvalidSSEEvent, without writing anything, if the ID or Event has
// a line break.
//
// Returns any other error if the underlying write fails, which usually means
// the client has disconnected. Callers should treat a write error as a
// normal end-of-stream signal rather than an application error:
//
//	if err := stream.Send(event); err != nil {
//	    return nil // client gone, stop the loop
//	}
func (s *SSEWriter) Send(event SSEEvent) error {
	if strings.ContainsAny(event.ID, "\r\n") || strings.ContainsAny(event.Event, "\r\n") {
		return ErrInvalidSSEEvent
	}

	var b strings.Builder

	if event.ID != "" {
		b.WriteString("id: ")
		b.WriteString(event.ID)
		b.WriteByte('\n')
	}

	if event.Event != "" {
		b.WriteString("event: ")
		b.WriteString(event.Event)
		b.WriteByte('\n')
	}

	if event.Retry > 0 {
		b.WriteString("retry: ")
		b.WriteString(strconv.Itoa(event.Retry))
		b.WriteByte('\n')
	}

	for line := range strings.SplitSeq(sseLineBreaks.Replace(event.Data), "\n") {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}

	b.WriteByte('\n') // blank line = end of event

	return s.write(b.String())
}

func (s *SSEWriter) write(frame string) error {
	if s.startErr != nil {
		return s.startErr
	}
	if _, err := fmt.Fprint(s.w, frame); err != nil {
		return err
	}
	return s.rc.Flush()
}

// SendData sends a data-only event.
// Shorthand for Send(SSEEvent{Data: data}).
//
//	stream.SendData("hello")
//	stream.SendData(`{"status":"processing"}`)
func (s *SSEWriter) SendData(data string) error {
	return s.Send(SSEEvent{Data: data})
}

// SendJSON encodes v as JSON and sends it as a data-only event.
// Ideal for structured streaming payloads (LLM tokens, progress updates, etc.).
//
//	stream.SendJSON(map[string]string{"text": token})
//
// To set an event name alongside JSON data, encode manually and use Send:
//
//	data, _ := json.Marshal(payload)
//	stream.Send(kori.SSEEvent{Event: "token", Data: string(data)})
func (s *SSEWriter) SendJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}

	return s.SendData(string(data))
}

// Ping sends an SSE comment line to keep the connection alive.
//
// Long-lived SSE connections can be silently dropped by proxies, load
// balancers, or firewalls that close idle TCP connections. Call Ping
// periodically (e.g. every 15–30 seconds) when no real events are
// being sent to prevent this.
//
//	ticker := time.NewTicker(15 * time.Second)
//	defer ticker.Stop()
//	for {
//	    select {
//	    case <-r.Context().Done():
//	        return nil
//	    case <-ticker.C:
//	        stream.Ping()
//	    case msg := <-messages:
//	        stream.SendJSON(msg)
//	    }
//	}
func (s *SSEWriter) Ping() error {
	return s.write(": ping\n\n")
}
