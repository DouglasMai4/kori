package kori

import (
	"cmp"
	"encoding"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/douglasmai4/kori/internal/rules"
)

// structPlans caches a *structPlan by struct type.
var structPlans sync.Map

type structPlan struct {
	fields []fieldPlan
}

type fieldPlan struct {
	index int
	name  string
	json  jsonField
	value *valuePlan
}

// jsonField is how encoding/json sees a field.
type jsonField struct {
	name    string
	ignored bool
	inlined bool // embedded, with its fields in the parent object
}

type valuePlan struct {
	checks []check
	dive   bool
	keys   *valuePlan
	elem   *valuePlan

	// dynamicDive is set instead of dive on interface fields, whose element
	// type is only known when validating.
	dynamicDive func(t reflect.Type) *valuePlan
}

type checkKind uint8

const (
	checkRule checkKind = iota
	checkOmitEmpty
	checkOmitNil
)

type check struct {
	kind  checkKind
	tag   string
	param string
	ruleFunc
}

// target is the value under validation, with pointers and interfaces already
// followed. It is still a pointer or an interface when nil.
type target struct {
	v      reflect.Value
	ptr    bool
	parent reflect.Value
}

func newTarget(v, parent reflect.Value) target {
	x := target{v: v, parent: parent}
	for (x.v.Kind() == reflect.Pointer || x.v.Kind() == reflect.Interface) && !x.v.IsNil() {
		x.v = x.v.Elem()
		x.ptr = true
	}
	return x
}

// isNil reports whether a pointer or interface is nil.
func (x target) isNil() bool {
	return x.v.Kind() == reflect.Pointer || x.v.Kind() == reflect.Interface
}

// present is the condition of "required": not nil, and not the zero value
// unless it came through a pointer.
func (x target) present() bool {
	if isNillable(x.v.Kind()) {
		return !x.v.IsNil()
	}
	return x.ptr || !x.v.IsZero()
}

func isNillable(k reflect.Kind) bool {
	switch k {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func:
		return true
	}
	return false
}

type validation struct {
	details []ValidationDetail

	// inJSON reports whether the current value is part of a JSON body, and
	// pointer is then its JSON Pointer.
	inJSON  bool
	pointer []byte
}

func (r *validation) structFields(v reflect.Value) {
	for _, f := range planFor(v.Type()).fields {
		inJSON, parent := r.inJSON, len(r.pointer)
		r.inJSON = inJSON && !f.json.ignored
		if r.inJSON && !f.json.inlined {
			r.push(f.json.name)
		}
		r.value(f.name, v.Field(f.index), v, f.value)
		r.inJSON, r.pointer = inJSON, r.pointer[:parent]
	}
}

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

func (r *validation) push(token string) {
	r.pointer = append(r.pointer, '/')
	r.pointer = append(r.pointer, pointerEscaper.Replace(token)...)
}

func (r *validation) value(name string, v, parent reflect.Value, p *valuePlan) {
	x := newTarget(v, parent)

	for _, c := range p.checks {
		switch c.kind {
		case checkOmitEmpty:
			if !x.present() {
				return
			}
		case checkOmitNil:
			if isNillable(x.v.Kind()) && x.v.IsNil() {
				return
			}
		default:
			if x.isNil() && !c.onNil || !c.ok(x) {
				r.fail(name, c.tag, c.param)
				return
			}
		}
	}

	if x.isNil() {
		if p.dive || p.dynamicDive != nil {
			r.fail(name, "dive", "")
		}
		return
	}

	if p.dynamicDive != nil {
		p = p.dynamicDive(x.v.Type())
	}

	switch {
	case p.dive && x.v.Kind() == reflect.Map:
		keys := x.v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int {
			return cmp.Compare(fmt.Sprint(a), fmt.Sprint(b))
		})
		for _, key := range keys {
			elemName := fmt.Sprintf("%s[%v]", name, key)
			parentLen := len(r.pointer)
			if r.inJSON {
				r.push(jsonKey(key))
			}
			if p.keys != nil {
				r.value(elemName, key, parent, p.keys)
			}
			r.value(elemName, x.v.MapIndex(key), parent, p.elem)
			r.pointer = r.pointer[:parentLen]
		}
	case p.dive:
		for i := range x.v.Len() {
			parentLen := len(r.pointer)
			if r.inJSON {
				r.pointer = strconv.AppendInt(append(r.pointer, '/'), int64(i), 10)
			}
			r.value(name+"["+strconv.Itoa(i)+"]", x.v.Index(i), parent, p.elem)
			r.pointer = r.pointer[:parentLen]
		}
	case isNestedStruct(x.v.Type()):
		r.structFields(x.v)
	}
}

func (r *validation) fail(field, tag, param string) {
	var pointer string
	if r.inJSON {
		pointer = string(r.pointer)
	}
	r.details = append(r.details, ValidationDetail{
		Field:   field,
		Pointer: pointer,
		Tag:     tag,
		Param:   param,
		Message: validationMessage(field, tag, param),
	})
}

func planFor(t reflect.Type) *structPlan {
	if p, ok := structPlans.Load(t); ok {
		return p.(*structPlan)
	}

	c := compiler{plans: map[reflect.Type]*structPlan{}}
	if err := c.structType(t); err != nil {
		panic(err)
	}
	for typ, p := range c.plans {
		structPlans.Store(typ, p)
	}
	return c.plans[t]
}

// compiler builds the plans of a struct type and of every struct it reaches, so
// that an invalid tag is reported the first time any of them is used.
type compiler struct {
	plans map[reflect.Type]*structPlan
}

func (c *compiler) structType(t reflect.Type) error {
	if _, ok := c.plans[t]; ok {
		return nil
	}
	p := &structPlan{}
	c.plans[t] = p

	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("validate")
		if !f.IsExported() && !f.Anonymous || tag == "-" {
			continue
		}

		value, err := c.field(tag, f.Type, t)
		if err != nil {
			if nested, ok := errors.AsType[*tagError](err); ok {
				return nested
			}
			return &tagError{typ: t, field: f.Name, tag: tag, err: err}
		}
		if value != nil {
			p.fields = append(p.fields, fieldPlan{index: i, name: fieldName(f), json: jsonFieldOf(f), value: value})
		}
	}
	return nil
}

type tagError struct {
	typ   reflect.Type
	field string
	tag   string
	err   error
}

func (e *tagError) Error() string {
	return fmt.Sprintf("kori: invalid validate tag %q on %s.%s: %v", e.tag, e.typ, e.field, e.err)
}

// field returns nil if there is nothing to validate.
func (c *compiler) field(tag string, t, parent reflect.Type) (*valuePlan, error) {
	if base := indirect(t); tag == "" && base.Kind() != reflect.Interface && !isNestedStruct(base) {
		return nil, nil
	}

	parsed, err := rules.Parse(tag)
	if err != nil {
		return nil, err
	}
	return c.value(parsed, t, parent)
}

func (c *compiler) value(tag *rules.Tag, t, parent reflect.Type) (*valuePlan, error) {
	t = indirect(t)
	p := &valuePlan{}

	for _, rule := range tag.Rules {
		ck, err := newCheck(rule, t, parent)
		if err != nil {
			return nil, err
		}
		p.checks = append(p.checks, ck)
	}

	if tag.Dive {
		if t.Kind() == reflect.Interface {
			p.dynamicDive = func(t reflect.Type) *valuePlan {
				nested := compiler{plans: map[reflect.Type]*structPlan{}}
				p, err := nested.value(&rules.Tag{Dive: true, Keys: tag.Keys, Elem: tag.Elem}, t, parent)
				if err != nil {
					panic(fmt.Errorf("kori: invalid validate tag on %s: %w", parent, err))
				}
				return p
			}
			return p, nil
		}
		return p, c.dive(p, tag, t, parent)
	}

	if isNestedStruct(t) {
		return p, c.structType(t)
	}
	return p, nil
}

func (c *compiler) dive(p *valuePlan, tag *rules.Tag, t, parent reflect.Type) (err error) {
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
	default:
		return fmt.Errorf("%q does not support %s", "dive", t)
	}

	p.dive = true
	if tag.Keys != nil {
		if t.Kind() != reflect.Map {
			return fmt.Errorf("%q does not support %s", "keys", t)
		}
		if p.keys, err = c.value(tag.Keys, t.Key(), parent); err != nil {
			return err
		}
	}
	p.elem, err = c.value(tag.Elem, t.Elem(), parent)
	return err
}

func newCheck(rule rules.Rule, t, parent reflect.Type) (check, error) {
	switch rule.Name {
	case "omitempty":
		return check{kind: checkOmitEmpty}, nil
	case "omitnil":
		return check{kind: checkOmitNil}, nil
	}

	if rule.Any == nil {
		fn, err := newRuleFunc(rule, t, parent)
		return check{tag: rule.Name, param: rule.Param, ruleFunc: fn}, err
	}

	names := make([]string, len(rule.Any))
	fns := make([]ruleFunc, len(rule.Any))
	for i, alt := range rule.Any {
		fn, err := newRuleFunc(alt, t, parent)
		if err != nil {
			return check{}, err
		}
		fns[i] = fn
		names[i] = alt.Name
		if alt.Param != "" {
			names[i] += "=" + alt.Param
		}
	}

	return check{
		tag:   strings.Join(names, "|"),
		param: rule.Any[len(rule.Any)-1].Param,
		ruleFunc: ruleFunc{
			onNil: true,
			ok: func(x target) bool {
				return slices.ContainsFunc(fns, func(fn ruleFunc) bool {
					return (!x.isNil() || fn.onNil) && fn.ok(x)
				})
			},
		},
	}, nil
}

// fieldName returns the name the client knows the field by.
func fieldName(f reflect.StructField) string {
	for _, tag := range []string{"json", "query", "path", "header", "form"} {
		name, _, _ := strings.Cut(f.Tag.Get(tag), ",")
		if name != "" && name != "-" {
			return name
		}
	}
	return f.Name
}

func jsonFieldOf(f reflect.StructField) jsonField {
	tag := f.Tag.Get("json")
	name, _, _ := strings.Cut(tag, ",")
	return jsonField{
		name:    cmp.Or(name, f.Name),
		ignored: tag == "-",
		inlined: f.Anonymous && name == "" && indirect(f.Type).Kind() == reflect.Struct,
	}
}

// jsonKey returns the JSON object key of a map key.
func jsonKey(key reflect.Value) string {
	if key.Kind() == reflect.String {
		return key.String()
	}
	if key.CanInterface() {
		if m, ok := key.Interface().(encoding.TextMarshaler); ok {
			if text, err := m.MarshalText(); err == nil {
				return string(text)
			}
		}
	}
	switch {
	case key.CanInt():
		return strconv.FormatInt(key.Int(), 10)
	case key.CanUint():
		return strconv.FormatUint(key.Uint(), 10)
	}
	return fmt.Sprint(key)
}

func indirect(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func isNestedStruct(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && !isTime(t)
}
