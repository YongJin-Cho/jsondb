// Package doc holds document model types, path normalization, and rev semantics (no I/O).
//
// References:
//   - spec/spec-001-mvp-basic-features.md (data model, path rules, system fields)
//   - arch/adr-002-path-key-vs-document-id.md
//   - arch/adr-003-document-id-format-uuidv7.md
//   - arch/adr-013-rev-format.md
package doc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// System field names. These are reserved at the top level of every document.
const (
	FieldID        = "id"
	FieldPath      = "path"
	FieldRev       = "rev"
	FieldCreatedAt = "created_at"
	FieldUpdatedAt = "updated_at"
	FieldSchema    = "$schema"
)

// SystemFields enumerates the immutable/server-managed top-level keys.
// "id", "path", "created_at" are immutable after creation.
// "rev", "updated_at" are server-managed (must not be set by clients in Put/Patch).
var (
	ImmutableSystemFields = []string{FieldID, FieldPath, FieldCreatedAt}
	ManagedSystemFields   = []string{FieldRev, FieldUpdatedAt}
	AllSystemFields       = []string{FieldID, FieldPath, FieldRev, FieldCreatedAt, FieldUpdatedAt}
)

// IsSystemField reports whether the top-level key is a reserved system field.
func IsSystemField(key string) bool {
	switch key {
	case FieldID, FieldPath, FieldRev, FieldCreatedAt, FieldUpdatedAt:
		return true
	}
	return false
}

// IsImmutableSystemField reports whether the top-level key is immutable after creation
// (id, path, created_at). $schema is mutable per spec-003.
func IsImmutableSystemField(key string) bool {
	switch key {
	case FieldID, FieldPath, FieldCreatedAt:
		return true
	}
	return false
}

// IsManagedSystemField reports whether the field is set by the server only (rev, updated_at).
func IsManagedSystemField(key string) bool {
	switch key {
	case FieldRev, FieldUpdatedAt:
		return true
	}
	return false
}

// ----------------------------------------------------------------------------
// Path normalization (spec-001 §path 정규화)
// ----------------------------------------------------------------------------

// ErrInvalidPath is returned when the input path violates normalization rules.
type ErrInvalidPath struct {
	Path   string
	Reason string
}

func (e *ErrInvalidPath) Error() string {
	return fmt.Sprintf("invalid path %q: %s", e.Path, e.Reason)
}

// NormalizePath validates and normalizes a document path.
//
// Rules (spec-001):
//   - separator is "/"
//   - empty segments ("//") are forbidden
//   - "." and ".." segments are forbidden
//   - trailing "/" is forbidden
//   - leading "/" is allowed but stripped in canonical form
//   - empty path is forbidden for single-document operations (the caller
//     should reject "" before calling, or treat the empty result accordingly)
func NormalizePath(p string) (string, error) {
	if p == "" {
		return "", &ErrInvalidPath{Path: p, Reason: "empty path"}
	}
	stripped := strings.TrimPrefix(p, "/")
	if strings.HasSuffix(stripped, "/") {
		return "", &ErrInvalidPath{Path: p, Reason: "trailing slash not allowed"}
	}
	if stripped == "" {
		return "", &ErrInvalidPath{Path: p, Reason: "empty path after stripping leading slash"}
	}
	segments := strings.Split(stripped, "/")
	for _, seg := range segments {
		if seg == "" {
			return "", &ErrInvalidPath{Path: p, Reason: "empty segment ('//') not allowed"}
		}
		if seg == "." || seg == ".." {
			return "", &ErrInvalidPath{Path: p, Reason: "'.' and '..' segments are not allowed"}
		}
		if strings.ContainsAny(seg, "\x00\\") {
			return "", &ErrInvalidPath{Path: p, Reason: "segment contains invalid character"}
		}
	}
	return stripped, nil
}

// NormalizePrefix normalizes a List prefix.
//
// Rules:
//   - empty prefix is allowed (means "root")
//   - leading "/" is stripped
//   - trailing "/" is allowed (and stripped in canonical form)
//   - empty/'.'/'..' segments are forbidden
//   - returns canonical prefix without leading or trailing "/"
func NormalizePrefix(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	stripped := strings.TrimPrefix(p, "/")
	stripped = strings.TrimSuffix(stripped, "/")
	if stripped == "" {
		return "", nil
	}
	for _, seg := range strings.Split(stripped, "/") {
		if seg == "" {
			return "", &ErrInvalidPath{Path: p, Reason: "empty segment ('//') not allowed in prefix"}
		}
		if seg == "." || seg == ".." {
			return "", &ErrInvalidPath{Path: p, Reason: "'.' and '..' segments are not allowed in prefix"}
		}
		if strings.ContainsAny(seg, "\x00\\") {
			return "", &ErrInvalidPath{Path: p, Reason: "prefix segment contains invalid character"}
		}
	}
	return stripped, nil
}

// ValidateNamespace performs the minimum sanity check on a namespace identifier.
// (Length cap is enforced at REST layer per spec-005.)
func ValidateNamespace(ns string) error {
	if ns == "" {
		return errors.New("namespace must not be empty")
	}
	if strings.ContainsAny(ns, "/\\\x00") {
		return errors.New("namespace contains invalid character")
	}
	if ns == "." || ns == ".." {
		return errors.New("namespace must not be '.' or '..'")
	}
	return nil
}

// ----------------------------------------------------------------------------
// Revision (rev) — monotonically increasing integer serialized as a string.
// ----------------------------------------------------------------------------

// InitialRev is the rev assigned to a freshly created document.
const InitialRev = "1"

// IncrementRev parses the current rev string and returns the next one.
// Per ADR-013, comparison must use string equality, but the server bumps the
// numeric value by 1 on every successful Put/Patch.
func IncrementRev(current string) (string, error) {
	n, err := strconv.ParseUint(current, 10, 64)
	if err != nil {
		return "", fmt.Errorf("invalid rev %q: %w", current, err)
	}
	return strconv.FormatUint(n+1, 10), nil
}

// ----------------------------------------------------------------------------
// UUIDv7 (RFC 9562) — minimal in-package implementation.
// 48-bit unix_ts_ms | 4-bit version (=7) | 12-bit rand_a | 2-bit variant (=10) | 62-bit rand_b
// ----------------------------------------------------------------------------

// NewID returns a new UUIDv7 string in canonical 36-char hex form.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	ms := uint64(time.Now().UnixMilli())
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b), nil
}

func formatUUID(b [16]byte) string {
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}

// ----------------------------------------------------------------------------
// Timestamp helper — ISO 8601 UTC with seconds precision.
// ----------------------------------------------------------------------------

// NowISO8601 returns the current time in `YYYY-MM-DDTHH:MM:SSZ` format (UTC).
func NowISO8601() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}
