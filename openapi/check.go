package openapi

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/douglasmai4/kori/internal/contract"
)

// TestingT is the part of *testing.T that Check uses.
type TestingT interface {
	Helper()
	Cleanup(func())
	Errorf(format string, args ...any)
}

// Check returns a handler that serves requests with h and fails t when a
// documented route reads or answers something its RouteConfig does not declare.
// Send it the requests your tests already make:
//
//	h := doc.Check(t, mux)
//	h.ServeHTTP(rec, httptest.NewRequest("GET", "/todos", nil))
//
// For requests, it compares the types passed to the kori.Bind functions with
// Params and Body. Values read directly from the request, as with r.PathValue,
// are not seen. For responses, it compares the status and the JSON sent with
// Responses, no matter how they were written.
//
// Only routes that receive a request are checked, and a list sent empty says
// nothing about its items. Each problem is reported once.
func (s *Spec) Check(t TestingT, h http.Handler) http.Handler {
	t.Helper()
	c := &checker{spec: s, t: t, seen: make(map[string]bool)}
	t.Cleanup(c.stop)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &contract.Recorder{}
		res := &responseRecorder{ResponseWriter: w}
		req := contract.Attach(r, rec)

		// net/http removes the temporary files of the original request only.
		defer func() {
			if r.MultipartForm == nil {
				r.MultipartForm = req.MultipartForm
			}
		}()

		h.ServeHTTP(res, req)
		c.check(rec, res, r.Method)
	})
}

// routeDocs is what Route leaves on a route for Check.
type routeDocs struct {
	spec         *Spec
	method, path string
	cfg          RouteConfig
	op           *Operation
}

type checker struct {
	spec *Spec

	mu      sync.Mutex
	t       TestingT
	seen    map[string]bool
	stopped bool
}

// stop drops later reports, since using t after its test ends panics.
func (c *checker) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
}

func (c *checker) check(rec *contract.Recorder, res *responseRecorder, method string) {
	for _, d := range rec.Docs() {
		route, ok := d.(*routeDocs)
		if !ok || route.spec != c.spec {
			continue
		}

		var problems []string
		binds := rec.Binds()
		problems = append(problems, c.checkParams(route, binds, res)...)
		problems = append(problems, c.checkBody(route, binds)...)
		if !res.hijacked {
			problems = append(problems, c.checkResponse(route, res, method)...)
		}
		c.report(route, problems)
	}
}

func (c *checker) report(route *routeDocs, problems []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}

	name := route.method + " " + route.path
	var msg strings.Builder
	for _, p := range problems {
		if key := name + "\n" + p; !c.seen[key] {
			c.seen[key] = true
			msg.WriteString("\n  " + strings.ReplaceAll(p, "\n", "\n    "))
		}
	}
	if msg.Len() > 0 {
		c.t.Errorf("%s does not match its documentation:%s", name, msg.String())
	}
}

func (c *checker) checkParams(route *routeDocs, binds []contract.Bind, res *responseRecorder) []string {
	key := func(p Parameter) string {
		if p.In == "header" {
			return p.In + " " + http.CanonicalHeaderKey(p.Name)
		}
		return p.In + " " + p.Name
	}

	documented := make(map[string]Parameter)
	for _, p := range route.op.Parameters {
		documented[key(p)] = p
	}

	var problems []string
	read := make(map[string]bool)
	bindsQuery := false

	for _, bind := range binds {
		reg := newRegistry()
		var lines []string

		for _, p := range extractParams(reflect.Zero(bind.Type).Interface(), reg) {
			if p.In != string(bind.Source) {
				continue
			}
			read[key(p)] = true
			bindsQuery = bindsQuery || p.In == "query"

			d, ok := documented[key(p)]
			if !ok {
				lines = append(lines, key(p)+": read but not documented")
				continue
			}
			if d.Required != p.Required {
				lines = append(lines, key(p)+": "+requiredMismatch(d.Required))
			}
			diff := &schemaDiff{documented: c.spec.reg, read: reg}
			diff.compare(key(p), d.Schema, p.Schema)
			lines = append(lines, diff.lines...)
		}

		if len(lines) > 0 {
			problems = append(problems, section(fmt.Sprintf("params: %s, handler binds %s",
				documentedAs(route.cfg.Params), bind.Type), lines))
		}
	}

	// A handler that failed may have stopped before its last Bind.
	if bindsQuery && res.code() < 300 {
		var unread []string
		for _, k := range slices.Sorted(maps.Keys(documented)) {
			if documented[k].In == "query" && !read[k] {
				unread = append(unread, k+": documented but not read by any Bind")
			}
		}
		if len(unread) > 0 {
			problems = append(problems, section("params: "+documentedAs(route.cfg.Params), unread))
		}
	}

	return problems
}

func (c *checker) checkBody(route *routeDocs, binds []contract.Bind) []string {
	mediaTypes := map[contract.Source]string{
		contract.JSON:      "application/json",
		contract.Form:      formMediaType,
		contract.Multipart: multipartMediaType,
	}

	var problems []string
	for _, bind := range binds {
		mediaType, ok := mediaTypes[bind.Source]
		if !ok {
			continue
		}

		if route.op.RequestBody == nil {
			p := fmt.Sprintf("request body: not documented, handler binds %s as %s", bind.Type, mediaType)
			if !bodyAllowed(route.method) {
				p += " (bodies of " + route.method + " routes are left out of the spec)"
			}
			problems = append(problems, p)
			continue
		}

		documented, ok := route.op.RequestBody.Content[mediaType]
		if !ok {
			problems = append(problems, fmt.Sprintf("request body: documented as %s, handler binds %s",
				strings.Join(slices.Collect(maps.Keys(route.op.RequestBody.Content)), ", "), mediaType))
			continue
		}

		reg := newRegistry()
		schemaFor := reg.schemaFor
		if bind.Source != contract.JSON {
			schemaFor = reg.formSchema
		}

		diff := &schemaDiff{documented: c.spec.reg, read: reg}
		diff.compare("", documented.Schema, schemaFor(bind.Type))
		if len(diff.lines) > 0 {
			problems = append(problems, section(fmt.Sprintf("request body: %s, handler binds %s",
				documentedAs(route.cfg.Body), bind.Type), diff.lines))
		}
	}
	return problems
}

func (c *checker) checkResponse(route *routeDocs, res *responseRecorder, method string) []string {
	if _, ok := route.op.Responses["default"]; ok {
		return nil
	}

	status := strconv.Itoa(res.code())
	name := "response " + status

	documented, ok := route.op.Responses[status]
	if !ok {
		return []string{fmt.Sprintf("%s: not documented, only %s", name,
			strings.Join(slices.Sorted(maps.Keys(route.op.Responses)), ", "))}
	}
	if method == http.MethodHead {
		return nil
	}

	content, hasBody := documented.Content["application/json"]
	if !hasBody {
		if res.isJSON() && res.body.Len() > 0 {
			p := name + ": documented without a body, handler sends JSON"
			if res.code() >= 400 {
				p += " (SetErrorEnvelope documents the body of errors declared as nil)"
			}
			return []string{p}
		}
		return nil
	}

	as := documentedAs(route.cfg.Responses[res.code()])
	if route.cfg.Responses[res.code()] == nil {
		as = "documented as the error envelope"
	}
	switch {
	case !res.written:
		return []string{name + ": " + as + ", handler sends no body"}
	case !res.isJSON():
		contentType := res.contentType
		if contentType == "" {
			contentType = "a body without a Content-Type"
		}
		return []string{name + ": " + as + " in application/json, handler sends " + contentType}
	}

	body, ok := res.decoded()
	if !ok {
		return nil
	}

	var v any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return []string{name + ": body is not a valid JSON document"}
	}

	check := &valueCheck{reg: c.spec.reg}
	check.value("", v, content.Schema)
	if len(check.lines) == 0 {
		return nil
	}
	return []string{section(name+": "+as, check.lines)}
}

func section(title string, lines []string) string {
	return title + "\n" + strings.Join(lines, "\n")
}

func requiredMismatch(documented bool) string {
	if documented {
		return "documented as required, but optional in the handler"
	}
	return "documented as optional, but required by the handler"
}

func documentedAs(v any) string {
	switch b := v.(type) {
	case encodedBody:
		v = b.v
	case rawBody:
		v = b.v
	}
	t := derefType(reflect.TypeOf(v))
	if t == nil {
		return "nothing documented"
	}
	return "documented as " + t.String()
}

// resolve follows a reference to a component.
func (r *registry) resolve(s *Schema) *Schema {
	if s == nil {
		return &Schema{}
	}
	name, ok := strings.CutPrefix(s.Ref, "#/components/schemas/")
	if !ok {
		return s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if target := r.schemas[name]; target != nil {
		return target
	}
	return &Schema{}
}

// schemaDiff lists the differences between the documented schema of a request
// and the one of the type the handler binds.
type schemaDiff struct {
	documented, read *registry
	visited          map[[2]string]bool
	lines            []string
}

func (d *schemaDiff) add(path, msg string) {
	if path != "" {
		msg = path + ": " + msg
	}
	d.lines = append(d.lines, msg)
}

func (d *schemaDiff) compare(path string, documented, read *Schema) {
	if documented != nil && read != nil && documented.Ref != "" && read.Ref != "" {
		refs := [2]string{documented.Ref, read.Ref}
		if d.visited[refs] {
			return
		}
		if d.visited == nil {
			d.visited = make(map[[2]string]bool)
		}
		d.visited[refs] = true
	}

	documented, read = d.documented.resolve(documented), d.read.resolve(read)

	if want, got := describe(documented), describe(read); want != got {
		d.add(path, "documented as "+want+", read as "+got)
		return
	}

	names := make(map[string]bool)
	for name := range documented.Properties {
		names[name] = true
	}
	for name := range read.Properties {
		names[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		field := joinPath(path, name)
		want, isDocumented := documented.Properties[name]
		got, isRead := read.Properties[name]
		switch {
		case !isRead:
			d.add(field, "documented but not read")
		case !isDocumented:
			d.add(field, "read but not documented")
		default:
			required := slices.Contains(documented.Required, name)
			if required != slices.Contains(read.Required, name) {
				d.add(field, requiredMismatch(required))
			}
			d.compare(field, want, got)
		}
	}

	if documented.Items != nil && read.Items != nil {
		d.compare(path+"[]", documented.Items, read.Items)
	}
	want, _ := documented.AdditionalProperties.(*Schema)
	got, _ := read.AdditionalProperties.(*Schema)
	if want != nil && got != nil {
		d.compare(joinPath(path, "*"), want, got)
	}
}

// describe renders the type and limits of a schema, leaving out nested schemas
// and what does not change the accepted values. Pattern comes from the route.
func describe(s *Schema) string {
	leaf := *s
	leaf.Description, leaf.Example, leaf.Deprecated, leaf.Pattern = "", nil, false, ""
	leaf.Properties, leaf.Required, leaf.Items, leaf.AdditionalProperties = nil, nil, nil, nil

	data, err := json.Marshal(leaf)
	if err != nil || string(data) == "{}" {
		return "any value"
	}
	if t, ok := leaf.Type.(string); ok && string(data) == `{"type":"`+t+`"}` {
		return t
	}
	return string(data)
}

// valueCheck lists where a decoded JSON value departs from its schema. It looks
// at fields and types only: limits come from `validate` tags, which describe input.
type valueCheck struct {
	reg   *registry
	lines []string
}

func (c *valueCheck) add(path, msg string) {
	if path != "" {
		msg = path + ": " + msg
	}
	if !slices.Contains(c.lines, msg) {
		c.lines = append(c.lines, msg)
	}
}

func (c *valueCheck) value(path string, v any, s *Schema) {
	// A reference has no room for null, so the spec can't tell *T from T.
	if v == nil && s != nil && s.Ref != "" {
		return
	}

	s = c.reg.resolve(s)
	types := schemaTypes(s)
	if len(types) == 0 {
		return
	}
	if !matchesType(v, types) {
		c.add(path, "documented as "+strings.Join(types, " or ")+", sent as "+jsonType(v))
		return
	}

	switch v := v.(type) {
	case []any:
		for _, item := range v {
			c.value(path+"[]", item, s.Items)
		}
	case map[string]any:
		c.object(path, v, s)
	}
}

func (c *valueCheck) object(path string, v map[string]any, s *Schema) {
	for _, name := range slices.Sorted(maps.Keys(v)) {
		if prop, ok := s.Properties[name]; ok {
			c.value(joinPath(path, name), v[name], prop)
			continue
		}
		switch extra := s.AdditionalProperties.(type) {
		case *Schema:
			c.value(joinPath(path, "*"), v[name], extra)
		case nil:
			c.add(joinPath(path, name), "sent but not documented")
		}
	}

	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		_, sent := v[name]
		if !sent && (slices.Contains(s.Required, name) || slices.Contains(s.alwaysSent, name)) {
			c.add(joinPath(path, name), "documented but not sent")
		}
	}
}

func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func schemaTypes(s *Schema) []string {
	switch t := s.Type.(type) {
	case string:
		return []string{t}
	case []string:
		return t
	}
	return nil
}

func matchesType(v any, types []string) bool {
	got := jsonType(v)
	return slices.Contains(types, got) || got == "integer" && slices.Contains(types, "number")
}

func jsonType(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		if f, err := v.Float64(); err == nil && f == float64(int64(f)) {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	}
	return "object"
}

// responseRecorder passes a response through, keeping what Check needs.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	contentType string
	encoding    string
	written     bool
	hijacked    bool
	body        bytes.Buffer
}

func (w *responseRecorder) WriteHeader(status int) {
	// 1xx responses, except for 101, come before the actual one.
	final := status >= 200 || status == http.StatusSwitchingProtocols
	if w.status == 0 && final {
		w.status = status
		w.contentType = w.Header().Get("Content-Type")
		w.encoding = w.Header().Get("Content-Encoding")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	w.written = w.written || len(b) > 0
	if w.isJSON() {
		w.body.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *responseRecorder) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	w.hijacked = w.hijacked || err == nil
	return conn, rw, err
}

func (w *responseRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseRecorder) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *responseRecorder) isJSON() bool {
	mediaType, _, _ := mime.ParseMediaType(w.contentType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// decoded returns the body without gzip, or false for encodings it can't read.
func (w *responseRecorder) decoded() ([]byte, bool) {
	switch w.encoding {
	case "", "identity":
		return w.body.Bytes(), true
	case "gzip":
		zr, err := gzip.NewReader(&w.body)
		if err != nil {
			return nil, false
		}
		data, err := io.ReadAll(zr)
		return data, err == nil
	}
	return nil, false
}
