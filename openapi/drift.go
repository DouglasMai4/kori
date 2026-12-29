package openapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/douglasmai4/kori/internal/contract"
	"github.com/douglasmai4/kori/openapi/internal/drift"
)

// routeDocs is what Route leaves on a route for openapitest. It implements drift.Route.
type routeDocs struct {
	spec         *Spec
	method, path string
	cfg          RouteConfig
	op           *Operation
}

func (d *routeDocs) Spec() any    { return d.spec }
func (d *routeDocs) Name() string { return d.method + " " + d.path }

func (d *routeDocs) Drift(binds []contract.Bind, res *drift.Response) []string {
	problems := append(d.checkParams(binds, res), d.checkBody(binds)...)
	if !res.Hijacked {
		problems = append(problems, d.checkResponse(res)...)
	}
	return problems
}

func (d *routeDocs) checkParams(binds []contract.Bind, res *drift.Response) []string {
	key := func(p Parameter) string {
		if p.In == "header" {
			return p.In + " " + http.CanonicalHeaderKey(p.Name)
		}
		return p.In + " " + p.Name
	}

	documented := make(map[string]Parameter)
	for _, p := range d.op.Parameters {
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

			want, ok := documented[key(p)]
			if !ok {
				lines = append(lines, key(p)+": read but not documented")
				continue
			}
			if want.Required != p.Required {
				lines = append(lines, key(p)+": "+requiredMismatch(want.Required))
			}
			diff := &schemaDiff{documented: d.spec.reg, read: reg}
			diff.compare(key(p), want.Schema, p.Schema)
			lines = append(lines, diff.lines...)
		}

		if len(lines) > 0 {
			problems = append(problems, section(fmt.Sprintf("params: %s, handler binds %s",
				documentedAs(d.cfg.Params), bind.Type), lines))
		}
	}

	// A handler that failed may have stopped before its last Bind.
	if bindsQuery && res.Succeeded() {
		var unread []string
		for _, k := range slices.Sorted(maps.Keys(documented)) {
			if documented[k].In == "query" && !read[k] {
				unread = append(unread, k+": documented but not read by any Bind")
			}
		}
		if len(unread) > 0 {
			problems = append(problems, section("params: "+documentedAs(d.cfg.Params), unread))
		}
	}

	return problems
}

func (d *routeDocs) checkBody(binds []contract.Bind) []string {
	mediaTypes := map[contract.Source]string{
		contract.JSON:      jsonMediaType,
		contract.Form:      formMediaType,
		contract.Multipart: multipartMediaType,
	}

	var problems []string
	for _, bind := range binds {
		mediaType, ok := mediaTypes[bind.Source]
		if !ok {
			continue
		}

		if d.op.RequestBody == nil {
			p := fmt.Sprintf("request body: not documented, handler binds %s as %s", bind.Type, mediaType)
			if !bodyAllowed(d.method) {
				p += " (bodies of " + d.method + " routes are left out of the spec)"
			}
			problems = append(problems, p)
			continue
		}

		documented, ok := d.op.RequestBody.Content[mediaType]
		if !ok {
			problems = append(problems, fmt.Sprintf("request body: documented as %s, handler binds %s",
				strings.Join(slices.Collect(maps.Keys(d.op.RequestBody.Content)), ", "), mediaType))
			continue
		}

		reg := newRegistry()
		schemaFor := reg.schemaFor
		if bind.Source != contract.JSON {
			schemaFor = reg.formSchema
		}

		diff := &schemaDiff{documented: d.spec.reg, read: reg}
		diff.compare("", documented.Schema, schemaFor(bind.Type))
		if len(diff.lines) > 0 {
			problems = append(problems, section(fmt.Sprintf("request body: %s, handler binds %s",
				documentedAs(d.cfg.Body), bind.Type), diff.lines))
		}
	}
	return problems
}

func (d *routeDocs) checkResponse(res *drift.Response) []string {
	if _, ok := d.op.Responses["default"]; ok {
		return nil
	}

	status := strconv.Itoa(res.Status)
	name := "response " + status

	documented, ok := d.op.Responses[status]
	if !ok {
		return []string{fmt.Sprintf("%s: not documented, only %s", name,
			strings.Join(slices.Sorted(maps.Keys(d.op.Responses)), ", "))}
	}
	if res.Method == http.MethodHead {
		return nil
	}

	if len(documented.Content) == 0 {
		if res.IsJSON() && res.HasBody {
			p := name + ": documented without a body, handler sends JSON"
			if res.Status >= 400 && d.cfg.Responses[res.Status] == nil {
				p += " (SetErrorEnvelope documents the body of errors declared as nil)"
			}
			return []string{p}
		}
		return nil
	}

	var mediaType string
	var content MediaType
	for mediaType, content = range documented.Content {
	}

	as := documentedAs(d.cfg.Responses[res.Status])
	if unwrapBody(d.cfg.Responses[res.Status]).v == nil {
		as = "documented as the error envelope"
		if content.Schema == nil {
			as = "documented"
		}
	}
	if !res.HasBody {
		return []string{name + ": " + as + ", handler sends no body"}
	}

	var problems []string
	if !sameMediaType(res.ContentType, mediaType) {
		contentType := res.ContentType
		if contentType == "" {
			contentType = "a body without a Content-Type"
		}
		problems = append(problems, name+": "+as+" in "+mediaType+", handler sends "+contentType)
	}

	if !res.IsJSON() || res.Body == nil || content.Schema == nil || !drift.IsJSON(mediaType) {
		return problems
	}

	var v any
	dec := json.NewDecoder(bytes.NewReader(res.Body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return append(problems, name+": body is not a valid JSON document")
	}

	d.spec.mu.RLock()
	_, components := d.spec.published()
	d.spec.mu.RUnlock()

	check := &valueCheck{reg: &registry{schemas: components}}
	check.value("", v, sentSchema(content.Schema))
	if len(check.lines) > 0 {
		problems = append(problems, section(name+": "+as, check.lines))
	}
	return problems
}

func sameMediaType(a, b string) bool {
	a, _, _ = mime.ParseMediaType(a)
	b, _, _ = mime.ParseMediaType(b)
	return a == b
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
	default:
		v = unwrapBody(v).v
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
	documented, documentedNull := splitNullable(documented)
	read, readNull := splitNullable(read)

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
	if documentedNull != readNull {
		d.add(path, "documented as "+describeRef(documented, documentedNull)+", read as "+describeRef(read, readNull))
	}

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

func describeRef(s *Schema, nullable bool) string {
	if nullable {
		return describe(s) + " or null"
	}
	return describe(s)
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
	s, nullable := splitNullable(s)
	if v == nil && nullable {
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
