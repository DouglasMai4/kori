// Package rules parses `validate` struct tags. The kori module uses it to
// validate and the openapi module to document, so both read a tag the same way.
//
// The openapi module is versioned separately: keep this API backward compatible.
package rules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Tag is a parsed `validate` tag.
type Tag struct {
	Rules []Rule

	// Dive reports whether the tag has a "dive". Elem then holds the rules for
	// each element, and Keys the rules for each map key, if any.
	Dive bool
	Keys *Tag
	Elem *Tag
}

// Rule is one comma-separated rule. Any holds the alternatives of a rule such
// as "email|uuid", whose Name and Param are empty.
type Rule struct {
	Name  string
	Param string
	Any   []Rule
}

// Parse parses a `validate` tag. It checks the syntax, not the rule names.
func Parse(tag string) (*Tag, error) {
	if tag == "" || tag == "-" {
		return &Tag{}, nil
	}
	return parse(strings.Split(tag, ","))
}

func parse(parts []string) (*Tag, error) {
	t := &Tag{}
	for i, part := range parts {
		switch part {
		case "":
			return nil, errors.New("empty rule")
		case "keys":
			return nil, errors.New(`"keys" must come right after "dive"`)
		case "endkeys":
			return nil, errors.New(`"endkeys" without "keys"`)
		case "dive":
			return t, t.parseDive(parts[i+1:])
		}

		alternatives := strings.Split(part, "|")
		parsed := make([]Rule, len(alternatives))
		for j, alt := range alternatives {
			name, param, _ := strings.Cut(alt, "=")
			if name == "" {
				return nil, fmt.Errorf("empty rule in %q", part)
			}
			parsed[j] = Rule{Name: name, Param: unescape.Replace(param)}
		}

		if len(parsed) == 1 {
			t.Rules = append(t.Rules, parsed[0])
		} else {
			t.Rules = append(t.Rules, Rule{Any: parsed})
		}
	}
	return t, nil
}

func (t *Tag) parseDive(parts []string) (err error) {
	t.Dive = true

	if len(parts) > 0 && parts[0] == "keys" {
		end := slices.Index(parts, "endkeys")
		if end < 0 {
			return errors.New(`"keys" without "endkeys"`)
		}
		if t.Keys, err = parse(parts[1:end]); err != nil {
			return err
		}
		parts = parts[end+1:]
	}

	t.Elem, err = parse(parts)
	return err
}

var unescape = strings.NewReplacer("0x2C", ",", "0x7C", "|")

// Fields splits a space-separated parameter. Single quotes group words:
// "red 'light blue'" has two fields.
func Fields(param string) []string {
	var fields []string
	for {
		param = strings.TrimLeft(param, " \t")
		if param == "" {
			return fields
		}

		end := strings.IndexAny(param, " \t")
		if param[0] == '\'' {
			if n := strings.IndexByte(param[1:], '\''); n >= 0 {
				end = n + 2
			}
		}
		if end < 0 {
			end = len(param)
		}

		fields = append(fields, strings.ReplaceAll(param[:end], "'", ""))
		param = param[end:]
	}
}
