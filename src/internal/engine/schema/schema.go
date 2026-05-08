// Package schema loads JSON Schema documents and validates JSON values
// against them.
//
// References:
//   - spec/spec-003-schema-based-validation.md
//   - arch/adr-011-schema-language-choice-json-schema-2020-12.md
//
// Scope:
//   - Schemas are stored in an in-process Registry (R6.1).
//   - Remote network fetch is never performed (R6.2).
//   - The validator covers the keywords the MVP relies on:
//     type, required, properties, additionalProperties, items, enum,
//     minLength, maxLength, minimum, maximum, pattern, const.
//     Other keywords are accepted but ignored (best-effort, MVP).
//   - $ref resolution is limited to: same-schema "#/path/to/def" pointers;
//     unsupported $ref forms produce a load failure (R6.3).
package schema

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Violation matches the spec-003 R4 wire format.
type Violation struct {
	Pointer  string `json:"pointer"`
	Message  string `json:"message"`
	Rule     string `json:"rule,omitempty"`
	Expected any    `json:"expected,omitempty"`
	Actual   any    `json:"actual,omitempty"`
}

// LoadError is reported by Validate when the schema id resolves but parsing or
// $ref resolution fails (spec-003 R5/R6.3). The single Violation is the same
// shape served to clients.
type LoadError struct {
	Violation Violation
}

func (e *LoadError) Error() string { return e.Violation.Message }

// Registry is an in-process map from schema id -> compiled schema.
type Registry struct {
	mu      sync.RWMutex
	schemas map[string]*compiled
	raw     map[string]any
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		schemas: map[string]*compiled{},
		raw:     map[string]any{},
	}
}

// Register compiles `schemaJSON` and stores it under `id`. Replacing an
// existing id is allowed.
func (r *Registry) Register(id string, schemaJSON []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(schemaJSON, &raw); err != nil {
		return fmt.Errorf("schema %q is not valid JSON: %w", id, err)
	}
	return r.RegisterMap(id, raw)
}

// RegisterMap is the in-memory variant of Register.
func (r *Registry) RegisterMap(id string, schema map[string]any) error {
	c := compile(schema)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.schemas[id] = c
	r.raw[id] = schema
	return nil
}

// Has reports whether `id` is registered.
func (r *Registry) Has(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.schemas[id]
	return ok
}

// Validate runs `value` against the schema registered under `id`. When the
// schema cannot be resolved, the function returns a LoadError; otherwise it
// returns the (possibly empty) violations slice.
func (r *Registry) Validate(id string, value any) ([]Violation, error) {
	r.mu.RLock()
	c, ok := r.schemas[id]
	r.mu.RUnlock()
	if !ok {
		return nil, &LoadError{
			Violation: Violation{
				Pointer: "/$schema",
				Message: "schema not found",
				Rule:    "$schema",
				Actual:  id,
			},
		}
	}
	root := c
	v := newValidator(root)
	v.validate(c, value, "")
	return v.violations, nil
}

// ----------------------------------------------------------------------------
// Compilation (lazy, structural).
// ----------------------------------------------------------------------------

type compiled struct {
	raw  map[string]any
	root *compiled
}

func compile(raw map[string]any) *compiled {
	c := &compiled{raw: raw}
	c.root = c
	return c
}

type validator struct {
	root       *compiled
	violations []Violation
}

func newValidator(root *compiled) *validator {
	return &validator{root: root}
}

func (v *validator) addf(pointer, rule, msg string, expected, actual any) {
	v.violations = append(v.violations, Violation{
		Pointer:  pointer,
		Message:  msg,
		Rule:     rule,
		Expected: expected,
		Actual:   actual,
	})
}

func (v *validator) validate(c *compiled, value any, pointer string) {
	c, err := v.resolveRef(c, pointer)
	if err != nil {
		// Surface ref-load failures inline so callers see a structured error
		// even mid-validation.
		v.addf(pointer, "$ref", err.Error(), nil, nil)
		return
	}
	schema := c.raw

	if t, ok := schema["type"]; ok {
		if !typeMatches(t, value) {
			v.addf(pointer, "type", "value does not match required type", t, jsonTypeName(value))
			return
		}
	}
	if cv, ok := schema["const"]; ok {
		if !deepEqual(cv, value) {
			v.addf(pointer, "const", "value does not equal const", cv, value)
		}
	}
	if enumVal, ok := schema["enum"].([]any); ok {
		matched := false
		for _, candidate := range enumVal {
			if deepEqual(candidate, value) {
				matched = true
				break
			}
		}
		if !matched {
			v.addf(pointer, "enum", "value not in enum", enumVal, value)
		}
	}

	switch tv := value.(type) {
	case map[string]any:
		v.validateObject(c, tv, pointer)
	case []any:
		v.validateArray(c, tv, pointer)
	case string:
		v.validateString(c, tv, pointer)
	case float64:
		v.validateNumber(c, tv, pointer)
	}
}

func (v *validator) validateObject(c *compiled, obj map[string]any, pointer string) {
	schema := c.raw
	if reqAny, ok := schema["required"]; ok {
		if reqs, ok := reqAny.([]any); ok {
			for _, r := range reqs {
				name, ok := r.(string)
				if !ok {
					continue
				}
				if _, present := obj[name]; !present {
					v.addf(pointer, "required", fmt.Sprintf("missing required property %q", name), name, nil)
				}
			}
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for name, val := range obj {
		if propSchema, ok := props[name].(map[string]any); ok {
			v.validate(&compiled{raw: propSchema, root: c.root}, val, pointer+"/"+escapePointerToken(name))
			continue
		}
		if ap, ok := schema["additionalProperties"]; ok {
			switch sub := ap.(type) {
			case bool:
				if !sub {
					v.addf(pointer+"/"+escapePointerToken(name), "additionalProperties", fmt.Sprintf("additional property %q is not allowed", name), false, name)
				}
			case map[string]any:
				v.validate(&compiled{raw: sub, root: c.root}, val, pointer+"/"+escapePointerToken(name))
			}
		}
	}
}

func (v *validator) validateArray(c *compiled, arr []any, pointer string) {
	schema := c.raw
	if itemsSchema, ok := schema["items"].(map[string]any); ok {
		for i, item := range arr {
			v.validate(&compiled{raw: itemsSchema, root: c.root}, item, fmt.Sprintf("%s/%d", pointer, i))
		}
	}
	if min, ok := numberOf(schema["minItems"]); ok {
		if float64(len(arr)) < min {
			v.addf(pointer, "minItems", fmt.Sprintf("array length %d less than minItems %v", len(arr), min), min, len(arr))
		}
	}
	if max, ok := numberOf(schema["maxItems"]); ok {
		if float64(len(arr)) > max {
			v.addf(pointer, "maxItems", fmt.Sprintf("array length %d greater than maxItems %v", len(arr), max), max, len(arr))
		}
	}
}

func (v *validator) validateString(c *compiled, s string, pointer string) {
	schema := c.raw
	if min, ok := numberOf(schema["minLength"]); ok {
		if float64(len([]rune(s))) < min {
			v.addf(pointer, "minLength", "string shorter than minLength", min, len([]rune(s)))
		}
	}
	if max, ok := numberOf(schema["maxLength"]); ok {
		if float64(len([]rune(s))) > max {
			v.addf(pointer, "maxLength", "string longer than maxLength", max, len([]rune(s)))
		}
	}
	if pattern, ok := schema["pattern"].(string); ok {
		re, err := regexp.Compile(pattern)
		if err != nil {
			v.addf(pointer, "pattern", "invalid regex pattern in schema", pattern, nil)
			return
		}
		if !re.MatchString(s) {
			v.addf(pointer, "pattern", "string does not match pattern", pattern, s)
		}
	}
}

func (v *validator) validateNumber(c *compiled, n float64, pointer string) {
	schema := c.raw
	if min, ok := numberOf(schema["minimum"]); ok {
		if n < min {
			v.addf(pointer, "minimum", "value less than minimum", min, n)
		}
	}
	if max, ok := numberOf(schema["maximum"]); ok {
		if n > max {
			v.addf(pointer, "maximum", "value greater than maximum", max, n)
		}
	}
	if t, ok := schema["type"]; ok {
		if s, ok := t.(string); ok && s == "integer" {
			if n != float64(int64(n)) {
				v.addf(pointer, "type", "value must be an integer", "integer", n)
			}
		}
	}
}

// resolveRef handles a single layer of $ref. Only "#/..." JSON Pointer refs are
// supported per spec-003 R6.3.
func (v *validator) resolveRef(c *compiled, pointer string) (*compiled, error) {
	ref, ok := c.raw["$ref"].(string)
	if !ok {
		return c, nil
	}
	if !strings.HasPrefix(ref, "#") {
		return nil, fmt.Errorf("schema load failed: unsupported $ref %q", ref)
	}
	tokens := strings.Split(strings.TrimPrefix(ref[1:], "/"), "/")
	if ref == "#" || ref == "#/" {
		return c.root, nil
	}
	cur := any(c.root.raw)
	for _, raw := range tokens {
		if raw == "" {
			continue
		}
		t := unescapePointerToken(raw)
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[t]
			if !ok {
				return nil, fmt.Errorf("schema load failed: $ref %q not found", ref)
			}
			cur = next
		default:
			return nil, fmt.Errorf("schema load failed: $ref %q traverses non-object", ref)
		}
	}
	subSchema, ok := cur.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("schema load failed: $ref %q does not point to a schema", ref)
	}
	return &compiled{raw: subSchema, root: c.root}, nil
}

// ----------------------------------------------------------------------------
// helpers
// ----------------------------------------------------------------------------

func typeMatches(t any, value any) bool {
	switch typ := t.(type) {
	case string:
		return matchesSingleType(typ, value)
	case []any:
		for _, item := range typ {
			if name, ok := item.(string); ok && matchesSingleType(name, value) {
				return true
			}
		}
		return false
	}
	return true
}

func matchesSingleType(name string, value any) bool {
	switch name {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	case "number":
		_, ok := value.(float64)
		return ok
	case "integer":
		f, ok := value.(float64)
		if !ok {
			return false
		}
		return f == float64(int64(f))
	}
	return true
}

func jsonTypeName(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if v == float64(int64(v)) {
			return "integer"
		}
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	}
	return "unknown"
}

func numberOf(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := strconv.ParseFloat(string(n), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func deepEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			if !deepEqual(v, bv[k]) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !deepEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

func escapePointerToken(s string) string {
	if !strings.ContainsAny(s, "~/") {
		return s
	}
	s = strings.ReplaceAll(s, "~", "~0")
	s = strings.ReplaceAll(s, "/", "~1")
	return s
}

func unescapePointerToken(s string) string {
	if !strings.Contains(s, "~") {
		return s
	}
	s = strings.ReplaceAll(s, "~1", "/")
	s = strings.ReplaceAll(s, "~0", "~")
	return s
}
