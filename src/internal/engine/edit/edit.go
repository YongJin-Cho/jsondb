// Package edit implements JSON Pointer projection (RFC 6901) and JSON Merge
// Patch application (RFC 7396).
//
// References:
//   - arch/adr-004-field-selector-json-pointer.md
//   - spec/spec-001-mvp-basic-features.md (Get fields / Patch semantics)
package edit

import (
	"fmt"
	"strconv"
	"strings"
)

// ----------------------------------------------------------------------------
// JSON Pointer (RFC 6901)
// ----------------------------------------------------------------------------

// ErrInvalidPointer is returned when a JSON Pointer string is malformed.
type ErrInvalidPointer struct {
	Pointer string
	Reason  string
}

func (e *ErrInvalidPointer) Error() string {
	return fmt.Sprintf("invalid json pointer %q: %s", e.Pointer, e.Reason)
}

// ParsePointer parses a JSON Pointer string into its decoded reference tokens.
// The empty pointer "" denotes the whole document and yields zero tokens.
func ParsePointer(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	if !strings.HasPrefix(p, "/") {
		return nil, &ErrInvalidPointer{Pointer: p, Reason: "must begin with '/' or be empty"}
	}
	raw := strings.Split(p[1:], "/")
	out := make([]string, len(raw))
	for i, seg := range raw {
		out[i] = unescapeToken(seg)
	}
	return out, nil
}

// ValidatePointer reports an error if p is not a syntactically valid JSON Pointer.
func ValidatePointer(p string) error {
	_, err := ParsePointer(p)
	return err
}

func unescapeToken(s string) string {
	if !strings.Contains(s, "~") {
		return s
	}
	// Per RFC 6901, decode "~1" -> "/", then "~0" -> "~".
	s = strings.ReplaceAll(s, "~1", "/")
	s = strings.ReplaceAll(s, "~0", "~")
	return s
}

func escapeToken(s string) string {
	if !strings.ContainsAny(s, "~/") {
		return s
	}
	s = strings.ReplaceAll(s, "~", "~0")
	s = strings.ReplaceAll(s, "/", "~1")
	return s
}

// EncodePointer builds a JSON Pointer from the given reference tokens.
func EncodePointer(tokens ...string) string {
	if len(tokens) == 0 {
		return ""
	}
	var b strings.Builder
	for _, t := range tokens {
		b.WriteByte('/')
		b.WriteString(escapeToken(t))
	}
	return b.String()
}

// Lookup returns (value, true) if the pointer resolves in the document, or
// (nil, false) when any segment is missing. Type errors (e.g. addressing a
// scalar) also yield (nil, false).
func Lookup(doc any, pointer string) (any, bool) {
	tokens, err := ParsePointer(pointer)
	if err != nil {
		return nil, false
	}
	cur := doc
	for _, tok := range tokens {
		switch v := cur.(type) {
		case map[string]any:
			next, ok := v[tok]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(tok)
			if err != nil || idx < 0 || idx >= len(v) {
				return nil, false
			}
			cur = v[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// ----------------------------------------------------------------------------
// Projection (Get?fields=...)
// ----------------------------------------------------------------------------

// Project returns a new document containing only the keys covered by `pointers`,
// plus the fields listed in `alwaysInclude` (top-level keys that must always be
// present, e.g. system fields).
//
// Behavior (per spec-001 + spec-005 edge cases):
//   - The result preserves the structure along each requested pointer.
//   - Missing pointers are silently skipped.
//   - When `pointers` is empty, the original document is returned (caller's job
//     to decide whether projection should run at all).
//
// Only the case where `doc` is a JSON object (map[string]any) is supported,
// because every JSON DB document is a JSON object per spec-001.
func Project(doc map[string]any, pointers []string, alwaysInclude []string) (map[string]any, error) {
	if len(pointers) == 0 && len(alwaysInclude) == 0 {
		return doc, nil
	}
	out := map[string]any{}
	for _, key := range alwaysInclude {
		if v, ok := doc[key]; ok {
			out[key] = v
		}
	}
	for _, ptr := range pointers {
		tokens, err := ParsePointer(ptr)
		if err != nil {
			return nil, err
		}
		if len(tokens) == 0 {
			return doc, nil
		}
		val, ok := Lookup(doc, ptr)
		if !ok {
			continue
		}
		if err := setAtPath(out, tokens, val); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func setAtPath(out map[string]any, tokens []string, value any) error {
	if len(tokens) == 1 {
		out[tokens[0]] = value
		return nil
	}
	head := tokens[0]
	existing, ok := out[head]
	if !ok {
		nested := map[string]any{}
		out[head] = nested
		return setAtPath(nested, tokens[1:], value)
	}
	nested, ok := existing.(map[string]any)
	if !ok {
		return fmt.Errorf("cannot project: conflicting types at %q", head)
	}
	return setAtPath(nested, tokens[1:], value)
}

// ----------------------------------------------------------------------------
// JSON Merge Patch (RFC 7396)
// ----------------------------------------------------------------------------

// ApplyMergePatch applies a JSON Merge Patch to `target` and returns the
// result (a new value). Per RFC 7396:
//   - If `patch` is not a JSON object, the result is `patch`.
//   - Otherwise:
//   - If `target` is not a JSON object, replace it with an empty object.
//   - For each (k, v) in `patch`:
//   - if v is null, delete k from the merged object.
//   - else, set k to ApplyMergePatch(target[k], v).
func ApplyMergePatch(target, patch any) any {
	patchMap, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	merged, ok := target.(map[string]any)
	if !ok {
		merged = map[string]any{}
	}
	out := make(map[string]any, len(merged)+len(patchMap))
	for k, v := range merged {
		out[k] = v
	}
	for k, v := range patchMap {
		if v == nil {
			delete(out, k)
			continue
		}
		out[k] = ApplyMergePatch(out[k], v)
	}
	return out
}

// MergePatchTouchesKeys reports whether a JSON Merge Patch attempts to modify
// any of the supplied top-level keys (set or delete).
func MergePatchTouchesKeys(patch any, keys []string) (string, bool) {
	patchMap, ok := patch.(map[string]any)
	if !ok {
		return "", false
	}
	for _, key := range keys {
		if _, present := patchMap[key]; present {
			return key, true
		}
	}
	return "", false
}
