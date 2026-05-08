package schema

import (
	"errors"
	"testing"
)

func TestValidateOK(t *testing.T) {
	r := NewRegistry()
	if err := r.Register("x://user/v1", []byte(`{
		"type":"object",
		"required":["name"],
		"properties":{
			"name":{"type":"string","minLength":1},
			"age":{"type":"integer","minimum":0}
		},
		"additionalProperties":true
	}`)); err != nil {
		t.Fatalf("register: %v", err)
	}
	violations, err := r.Validate("x://user/v1", map[string]any{
		"name": "drajin",
		"age":  37.0,
	})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected no violations, got %v", violations)
	}
}

func TestValidateMissingRequired(t *testing.T) {
	r := NewRegistry()
	_ = r.Register("x", []byte(`{"type":"object","required":["name"]}`))
	violations, err := r.Validate("x", map[string]any{"age": 1.0})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(violations) == 0 || violations[0].Rule != "required" {
		t.Fatalf("expected required violation, got %v", violations)
	}
}

func TestValidateAdditionalPropertiesFalse(t *testing.T) {
	r := NewRegistry()
	_ = r.Register("x", []byte(`{
		"type":"object",
		"properties":{"a":{"type":"string"}},
		"additionalProperties":false
	}`))
	violations, _ := r.Validate("x", map[string]any{"a": "hi", "b": 1.0})
	if len(violations) == 0 {
		t.Fatalf("expected additionalProperties violation")
	}
}

func TestValidateLoadFailure(t *testing.T) {
	r := NewRegistry()
	_, err := r.Validate("missing://schema", map[string]any{})
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("expected *LoadError, got %T %v", err, err)
	}
	if loadErr.Violation.Pointer != "/$schema" {
		t.Fatalf("expected pointer '/$schema', got %q", loadErr.Violation.Pointer)
	}
}

func TestValidateRefInternal(t *testing.T) {
	r := NewRegistry()
	_ = r.Register("x", []byte(`{
		"type":"object",
		"required":["name"],
		"properties":{"name":{"$ref":"#/$defs/nonEmptyString"}},
		"$defs":{"nonEmptyString":{"type":"string","minLength":1}}
	}`))
	if v, _ := r.Validate("x", map[string]any{"name": "ok"}); len(v) != 0 {
		t.Fatalf("expected ok, got %v", v)
	}
	v, _ := r.Validate("x", map[string]any{"name": ""})
	if len(v) == 0 {
		t.Fatalf("expected minLength violation via $ref")
	}
}
