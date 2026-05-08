// Package blob stores large payloads outside JSON documents (content-addressed
// files in the per-namespace system area).
//
// MVP scope (per arch/adr-014-large-values-blob-storage-strategy.md):
//   - Blobs are NOT exposed via the document API.
//   - This package owns the on-disk layout under
//     "<root>/<namespace>/__jsondb__/blobs/" and the canonical "$blob"
//     reference shape used inside JSON documents.
//   - Upload/download/streaming/GC are deferred to a follow-up spec.
//
// The minimal helpers here are wired so that future blob endpoints can plug in
// without changing the storage layout convention.
package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"jsondb/internal/engine/fsstore"
)

// RefKey is the reserved field name used inside JSON documents to point to a
// blob (per ADR-014 §3).
const RefKey = "$blob"

// Ref is the canonical document-side blob reference.
type Ref struct {
	Digest   string `json:"digest"`             // e.g. "sha256:<hex>"
	Bytes    int64  `json:"bytes,omitempty"`    // optional size hint
	Mime     string `json:"mime,omitempty"`     // optional MIME type
	Filename string `json:"filename,omitempty"` // optional original filename
}

// Store wraps the namespace blob area on disk.
type Store struct {
	fs *fsstore.Store
}

// New returns a Store backed by `fs`.
func New(fs *fsstore.Store) *Store { return &Store{fs: fs} }

// Path returns the absolute path of a blob given its digest (e.g. "sha256:abc").
// The hex part is sharded into two-character directories to keep any single
// directory small (`ab/cdef...`).
func (s *Store) Path(namespace, digest string) (string, error) {
	algo, hexPart, ok := splitDigest(digest)
	if !ok {
		return "", fmt.Errorf("invalid digest %q", digest)
	}
	if len(hexPart) < 4 {
		return "", fmt.Errorf("digest hex part too short: %q", digest)
	}
	return s.fs.SystemPath(namespace, "blobs", algo, hexPart[:2], hexPart[2:]), nil
}

// Digest computes the canonical "sha256:<hex>" digest for `data`.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func splitDigest(digest string) (algo, hexPart string, ok bool) {
	for i := 0; i < len(digest); i++ {
		if digest[i] == ':' {
			if i == 0 || i == len(digest)-1 {
				return "", "", false
			}
			return digest[:i], digest[i+1:], true
		}
	}
	return "", "", false
}
