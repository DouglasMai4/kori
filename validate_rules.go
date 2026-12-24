package kori

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/douglasmai4/kori/internal/rules"
)

// ruleFunc checks a value. It only receives nil values if onNil is set.
type ruleFunc struct {
	ok    func(x target) bool
	onNil bool
}

// ruleBuilder prepares a rule for a field of type t (never a pointer) in the
// struct parent. It fails if the rule does not support the type or the
// parameter.
type ruleBuilder func(param string, t, parent reflect.Type) (func(x target) bool, error)

var (
	stringerType = reflect.TypeFor[fmt.Stringer]()
	timeType     = reflect.TypeFor[time.Time]()
	durationType = reflect.TypeFor[time.Duration]()
)

var errUnsupportedType = errors.New("unsupported type")

// presenceRules also run on nil values.
var presenceRules = map[string]ruleBuilder{
	"required":             required,
	"required_if":          requiredIf,
	"required_unless":      requiredUnless,
	"required_with":        requiredBySiblings(func(present, total int) bool { return present > 0 }),
	"required_with_all":    requiredBySiblings(func(present, total int) bool { return present == total }),
	"required_without":     requiredBySiblings(func(present, total int) bool { return present < total }),
	"required_without_all": requiredBySiblings(func(present, total int) bool { return present == 0 }),
}

var valueRules = map[string]ruleBuilder{
	"min": ordered(func(c int) bool { return c >= 0 }),
	"max": ordered(func(c int) bool { return c <= 0 }),
	"gt":  ordered(func(c int) bool { return c > 0 }),
	"gte": ordered(func(c int) bool { return c >= 0 }),
	"lt":  ordered(func(c int) bool { return c < 0 }),
	"lte": ordered(func(c int) bool { return c <= 0 }),
	"len": length,
	"eq":  equal,
	"ne":  notEqual,

	"eqfield":  siblingEqual,
	"nefield":  siblingNotEqual,
	"gtfield":  siblingOrdered(func(c int) bool { return c > 0 }),
	"gtefield": siblingOrdered(func(c int) bool { return c >= 0 }),
	"ltfield":  siblingOrdered(func(c int) bool { return c < 0 }),
	"ltefield": siblingOrdered(func(c int) bool { return c <= 0 }),

	"oneof":  oneOf,
	"unique": unique,

	"email":     text(isEmail),
	"url":       text(isURL),
	"uri":       text(isURI),
	"http_url":  text(isHTTPURL),
	"uuid":      text(isUUID),
	"uuid3":     text(func(s string) bool { return isUUIDVersion(s, '3') }),
	"uuid4":     text(func(s string) bool { return isUUIDVersion(s, '4') }),
	"uuid5":     text(func(s string) bool { return isUUIDVersion(s, '5') }),
	"alpha":     text(func(s string) bool { return all(s, isLetter) }),
	"alphanum":  text(func(s string) bool { return all(s, isAlphanum) }),
	"lowercase": text(func(s string) bool { return s != "" && s == strings.ToLower(s) }),
	"uppercase": text(func(s string) bool { return s != "" && s == strings.ToUpper(s) }),
	"e164":      text(isE164),
	"ip":        text(func(s string) bool { return net.ParseIP(s) != nil }),
	"ipv4":      text(func(s string) bool { return net.ParseIP(s).To4() != nil }),
	"ipv6":      text(func(s string) bool { ip := net.ParseIP(s); return ip != nil && ip.To4() == nil }),
	"numeric":   textOr(isNumber, isNumeric),
	"number":    textOr(isNumber, func(s string) bool { return all(s, isDigit) }),
	"boolean": textOr(func(k reflect.Kind) bool { return k == reflect.Bool }, func(s string) bool {
		_, err := strconv.ParseBool(s)
		return err == nil
	}),

	"contains":   textParam(strings.Contains),
	"excludes":   textParam(func(s, param string) bool { return !strings.Contains(s, param) }),
	"startswith": textParam(strings.HasPrefix),
	"endswith":   textParam(strings.HasSuffix),
	"datetime": textParam(func(s, layout string) bool {
		_, err := time.Parse(layout, s)
		return err == nil
	}),
}

func newRuleFunc(rule rules.Rule, t, parent reflect.Type) (ruleFunc, error) {
	if build, ok := presenceRules[rule.Name]; ok {
		fn, err := build(rule.Param, t, parent)
		return ruleFunc{ok: fn, onNil: true}, ruleError(rule, t, err)
	}

	build, ok := valueRules[rule.Name]
	if !ok {
		return ruleFunc{}, fmt.Errorf("unknown rule %q", rule.Name)
	}
	fn, err := forType(build, rule.Param, t, parent)
	return ruleFunc{ok: fn}, ruleError(rule, t, err)
}

// forType builds the rule now, or on each value if t is an interface.
func forType(build ruleBuilder, param string, t, parent reflect.Type) (func(x target) bool, error) {
	if t.Kind() != reflect.Interface {
		return build(param, t, parent)
	}

	return func(x target) bool {
		fn, err := build(param, x.v.Type(), parent)
		if err != nil {
			panic(fmt.Errorf("kori: invalid validate tag on %s: value of type %s: %w", parent, x.v.Type(), err))
		}
		return fn(x)
	}, nil
}

func ruleError(rule rules.Rule, t reflect.Type, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errUnsupportedType):
		return fmt.Errorf("%q does not support %s", rule.Name, t)
	default:
		return fmt.Errorf("%q: %w", rule.Name, err)
	}
}

func noParam(param string) error {
	if param != "" {
		return fmt.Errorf("unexpected parameter %q", param)
	}
	return nil
}

func required(param string, _, _ reflect.Type) (func(x target) bool, error) {
	return target.present, noParam(param)
}

func requiredIf(param string, _, parent reflect.Type) (func(x target) bool, error) {
	conditions, err := siblingConditions(param, parent)
	return func(x target) bool {
		for _, holds := range conditions {
			if !holds(x.parent) {
				return true
			}
		}
		return x.present()
	}, err
}

func requiredUnless(param string, _, parent reflect.Type) (func(x target) bool, error) {
	conditions, err := siblingConditions(param, parent)
	return func(x target) bool {
		for _, holds := range conditions {
			if holds(x.parent) {
				return true
			}
		}
		return x.present()
	}, err
}

func requiredBySiblings(needed func(present, total int) bool) ruleBuilder {
	return func(param string, _, parent reflect.Type) (func(x target) bool, error) {
		names := rules.Fields(param)
		if len(names) == 0 {
			return nil, errors.New("missing field names")
		}
		siblings := make([]sibling, len(names))
		for i, name := range names {
			var err error
			if siblings[i], err = newSibling(name, parent); err != nil {
				return nil, err
			}
		}

		return func(x target) bool {
			present := 0
			for _, s := range siblings {
				if s.of(x.parent).present() {
					present++
				}
			}
			return !needed(present, len(siblings)) || x.present()
		}, nil
	}
}

type sibling struct {
	index []int
	typ   reflect.Type
}

func newSibling(name string, parent reflect.Type) (sibling, error) {
	f, ok := parent.FieldByName(name)
	if !ok {
		return sibling{}, fmt.Errorf("unknown field %q", name)
	}
	return sibling{index: f.Index, typ: indirect(f.Type)}, nil
}

func (s sibling) of(parent reflect.Value) target {
	v, err := parent.FieldByIndexErr(s.index)
	if err != nil {
		// The field is behind a nil embedded pointer.
		v = reflect.Zero(reflect.PointerTo(s.typ))
	}
	return newTarget(v, parent)
}

// siblingConditions parses "Field value Field value ...".
func siblingConditions(param string, parent reflect.Type) ([]func(parent reflect.Value) bool, error) {
	pairs := rules.Fields(param)
	if len(pairs) == 0 || len(pairs)%2 != 0 {
		return nil, errors.New("expected pairs of field name and value")
	}

	var conditions []func(parent reflect.Value) bool
	for pair := range slices.Chunk(pairs, 2) {
		s, err := newSibling(pair[0], parent)
		if err != nil {
			return nil, err
		}

		if pair[1] == "nil" {
			conditions = append(conditions, func(parent reflect.Value) bool {
				v := s.of(parent).v
				if isNillable(v.Kind()) {
					return v.IsNil()
				}
				return v.Kind() == reflect.String && v.String() == "nil"
			})
			continue
		}

		eq, err := forType(equal, pair[1], s.typ, parent)
		if err != nil {
			return nil, fmt.Errorf("cannot compare %s with %q", pair[0], pair[1])
		}
		conditions = append(conditions, func(parent reflect.Value) bool {
			x := s.of(parent)
			return !x.isNil() && eq(x)
		})
	}
	return conditions, nil
}

// comparator compares a value with a fixed reference. ok is false if they have
// no order, as with NaN.
type comparator func(v reflect.Value) (c int, ok bool)

// newComparator compares numbers and times by value, and strings, slices, and
// maps by length.
func newComparator(param string, t reflect.Type) (comparator, error) {
	if isTime(t) {
		return func(v reflect.Value) (int, bool) {
			return timeOf(v).Compare(time.Now()), true
		}, noParam(param)
	}

	switch t.Kind() {
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map:
		n, err := strconv.ParseInt(param, 0, 64)
		return func(v reflect.Value) (int, bool) {
			if v.Kind() == reflect.String {
				return cmp.Compare(int64(utf8.RuneCountInString(v.String())), n), true
			}
			return cmp.Compare(int64(v.Len()), n), true
		}, err

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(param, 0, 64)
		if d, derr := time.ParseDuration(param); t == durationType && derr == nil {
			n, err = int64(d), nil
		}
		return func(v reflect.Value) (int, bool) { return cmp.Compare(v.Int(), n), true }, err

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(param, 0, 64)
		return func(v reflect.Value) (int, bool) { return cmp.Compare(v.Uint(), n), true }, err

	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(param, t.Bits())
		return func(v reflect.Value) (int, bool) { return compareFloats(v.Float(), n) }, err
	}
	return nil, errUnsupportedType
}

func compareFloats(a, b float64) (int, bool) {
	return cmp.Compare(a, b), a == a && b == b
}

func ordered(accept func(c int) bool) ruleBuilder {
	return func(param string, t, _ reflect.Type) (func(x target) bool, error) {
		compare, err := newComparator(param, t)
		return func(x target) bool {
			c, ok := compare(x.v)
			return ok && accept(c)
		}, err
	}
}

func length(param string, t, parent reflect.Type) (func(x target) bool, error) {
	if isTime(t) {
		return nil, errUnsupportedType
	}
	return ordered(func(c int) bool { return c == 0 })(param, t, parent)
}

func equal(param string, t, parent reflect.Type) (func(x target) bool, error) {
	switch t.Kind() {
	case reflect.String:
		return func(x target) bool { return x.v.String() == param }, nil
	case reflect.Bool:
		want, err := strconv.ParseBool(param)
		return func(x target) bool { return x.v.Bool() == want }, err
	}
	return length(param, t, parent)
}

func notEqual(param string, t, parent reflect.Type) (func(x target) bool, error) {
	eq, err := equal(param, t, parent)
	return func(x target) bool { return !eq(x) }, err
}

func siblingEqual(param string, t, parent reflect.Type) (func(x target) bool, error) {
	s, err := newSibling(param, parent)
	if err != nil {
		return nil, err
	}

	var compare func(a, b reflect.Value) bool
	switch {
	case t.Kind() == reflect.String && s.typ.Kind() == reflect.String:
		compare = func(a, b reflect.Value) bool { return a.String() == b.String() }
	case t.Kind() == reflect.Bool && s.typ.Kind() == reflect.Bool:
		compare = func(a, b reflect.Value) bool { return a.Bool() == b.Bool() }
	default:
		return siblingOrdered(func(c int) bool { return c == 0 })(param, t, parent)
	}
	return func(x target) bool {
		other := s.of(x.parent)
		return !other.isNil() && compare(x.v, other.v)
	}, nil
}

func siblingNotEqual(param string, t, parent reflect.Type) (func(x target) bool, error) {
	eq, err := siblingEqual(param, t, parent)
	return func(x target) bool { return !eq(x) }, err
}

func siblingOrdered(accept func(c int) bool) ruleBuilder {
	return func(param string, t, parent reflect.Type) (func(x target) bool, error) {
		s, err := newSibling(param, parent)
		if err != nil {
			return nil, err
		}
		compare := valueComparator(t, s.typ)
		if compare == nil {
			return nil, fmt.Errorf("cannot compare %s with %s", t, s.typ)
		}

		return func(x target) bool {
			other := s.of(x.parent)
			if other.isNil() {
				return false
			}
			c, ok := compare(x.v, other.v)
			return ok && accept(c)
		}, nil
	}
}

func valueComparator(a, b reflect.Type) func(a, b reflect.Value) (int, bool) {
	switch {
	case isTime(a) && isTime(b):
		return func(a, b reflect.Value) (int, bool) { return timeOf(a).Compare(timeOf(b)), true }
	case a.Kind() != b.Kind() || !isNumber(a.Kind()):
		return nil
	case reflect.Zero(a).CanInt():
		return func(a, b reflect.Value) (int, bool) { return cmp.Compare(a.Int(), b.Int()), true }
	case reflect.Zero(a).CanUint():
		return func(a, b reflect.Value) (int, bool) { return cmp.Compare(a.Uint(), b.Uint()), true }
	default:
		return func(a, b reflect.Value) (int, bool) { return compareFloats(a.Float(), b.Float()) }
	}
}

func oneOf(param string, t, _ reflect.Type) (func(x target) bool, error) {
	options := rules.Fields(param)
	if len(options) == 0 {
		return nil, errors.New("missing options")
	}

	zero := reflect.Zero(t)
	switch {
	case t.Kind() == reflect.String:
		return func(x target) bool { return slices.Contains(options, x.v.String()) }, nil
	case zero.CanInt():
		return func(x target) bool { return slices.Contains(options, strconv.FormatInt(x.v.Int(), 10)) }, nil
	case zero.CanUint():
		return func(x target) bool { return slices.Contains(options, strconv.FormatUint(x.v.Uint(), 10)) }, nil
	}
	return nil, errUnsupportedType
}

func unique(param string, t, _ reflect.Type) (func(x target) bool, error) {
	if err := noParam(param); err != nil {
		return nil, err
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
	default:
		return nil, errUnsupportedType
	}
	if elem := indirect(t.Elem()); elem.Kind() == reflect.Interface || !elem.Comparable() {
		return nil, errUnsupportedType
	}

	return func(x target) bool {
		seen := make(map[any]struct{}, x.v.Len())
		for _, v := range x.v.Seq2() {
			var key any
			if elem := newTarget(v, x.parent); !elem.isNil() {
				key = elem.v.Interface()
			}
			if _, ok := seen[key]; ok {
				return false
			}
			seen[key] = struct{}{}
		}
		return true
	}, nil
}

// textOf reads strings and types with a String method, such as UUIDs.
func textOf(t reflect.Type) (func(v reflect.Value) string, error) {
	switch {
	case t.Kind() == reflect.String:
		return reflect.Value.String, nil
	case t.Implements(stringerType) && !isTime(t):
		return func(v reflect.Value) string { return v.Interface().(fmt.Stringer).String() }, nil
	}
	return nil, errUnsupportedType
}

func text(accept func(s string) bool) ruleBuilder {
	return func(param string, t, _ reflect.Type) (func(x target) bool, error) {
		if err := noParam(param); err != nil {
			return nil, err
		}
		read, err := textOf(t)
		return func(x target) bool { return accept(read(x.v)) }, err
	}
}

// textOr also accepts every value of the given kinds.
func textOr(kind func(k reflect.Kind) bool, accept func(s string) bool) ruleBuilder {
	return func(param string, t, parent reflect.Type) (func(x target) bool, error) {
		if kind(t.Kind()) {
			return func(target) bool { return true }, noParam(param)
		}
		return text(accept)(param, t, parent)
	}
}

func textParam(accept func(s, param string) bool) ruleBuilder {
	return func(param string, t, _ reflect.Type) (func(x target) bool, error) {
		if param == "" {
			return nil, errors.New("missing parameter")
		}
		read, err := textOf(t)
		return func(x target) bool { return accept(read(x.v), param) }, err
	}
}

func isTime(t reflect.Type) bool {
	return t.ConvertibleTo(timeType)
}

func timeOf(v reflect.Value) time.Time {
	return v.Convert(timeType).Interface().(time.Time)
}

func isNumber(k reflect.Kind) bool {
	return k >= reflect.Int && k <= reflect.Float64
}

func isDigit(r rune) bool    { return '0' <= r && r <= '9' }
func isLetter(r rune) bool   { return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' }
func isAlphanum(r rune) bool { return isLetter(r) || isDigit(r) }

func all(s string, accept func(r rune) bool) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return !accept(r) })
}

func isNumeric(s string) bool {
	if s != "" && (s[0] == '-' || s[0] == '+') {
		s = s[1:]
	}
	whole, fraction, found := strings.Cut(s, ".")
	return all(whole, isDigit) && (!found || all(fraction, isDigit))
}

func isE164(s string) bool {
	s = strings.TrimPrefix(s, "+")
	return len(s) >= 8 && len(s) <= 15 && s[0] != '0' && all(s, isDigit)
}

// isInternational accepts the non-ASCII characters allowed in email addresses.
func isInternational(r rune) bool {
	return r >= 0xA0 && r <= 0xD7FF || r >= 0xF900 && r <= 0xFDCF || r >= 0xFDF0 && r <= 0xFFEF
}

// isEmail accepts addresses such as "user.name+tag@example.com". Quoted local
// parts and domains without a dot are rejected.
func isEmail(s string) bool {
	at := strings.LastIndexByte(s, '@')
	if at < 0 {
		return false
	}

	for atom := range strings.SplitSeq(s[:at], ".") {
		if !all(atom, func(r rune) bool {
			return isAlphanum(r) || isInternational(r) || strings.ContainsRune("!#$%&'*+-/=?^_`{|}~", r)
		}) {
			return false
		}
	}

	labels := strings.Split(s[at+1:], ".")
	for _, label := range labels {
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") ||
			!all(label, func(r rune) bool { return isAlphanum(r) || isInternational(r) || r == '-' }) {
			return false
		}
	}

	tld := labels[len(labels)-1]
	return len(labels) > 1 && !isDigit(rune(tld[0])) && !isDigit(rune(tld[len(tld)-1]))
}

func isURL(s string) bool {
	u, err := url.Parse(strings.ToLower(s))
	if err != nil || u.Scheme == "" {
		return false
	}
	if u.Scheme == "file" {
		return u.Path != "" && u.Path != "/"
	}
	return u.Host != "" || u.Fragment != "" || u.Opaque != ""
}

func isURI(s string) bool {
	s, _, _ = strings.Cut(s, "#")
	_, err := url.ParseRequestURI(s)
	return err == nil
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(strings.ToLower(s))
	return err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		switch c := s[i]; i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isDigit(rune(c)) && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}

// isUUIDVersion accepts only lowercase digits, as go-playground/validator does.
func isUUIDVersion(s string, version byte) bool {
	return isUUID(s) && s == strings.ToLower(s) && s[14] == version &&
		(version == '3' || strings.IndexByte("89ab", s[19]) >= 0)
}
