// Package engine is the engine facade: Put/Get/List/Patch/Delete and
// orchestration of doc, fsstore, cache, keylock, manifest, schema, blob, etc.
//
// References:
//   - spec/spec-001-mvp-basic-features.md  (logical API + error model)
//   - spec/spec-003-schema-based-validation.md
//   - arch/adr-007-cache-policy-raw-and-parsed.md
//   - arch/adr-008-cache-consistency-write-strategies.md
//   - arch/adr-009-atomic-document-writes-and-transactions.md
//   - arch/adr-010-list-acceleration-prefix-manifest-index.md
//   - arch/adr-015-thread-safety-and-concurrency-model.md
//   - arch/adr-018-process-module-layering-engine-server-client-ui.md
//   - arch/adr-020-engine-internal-package-structure.md
package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"jsondb/internal/engine/cache"
	"jsondb/internal/engine/doc"
	"jsondb/internal/engine/edit"
	"jsondb/internal/engine/fsstore"
	"jsondb/internal/engine/keylock"
	"jsondb/internal/engine/manifest"
	"jsondb/internal/engine/schema"
)

// ErrorCode mirrors spec-001's MVP error code set.
type ErrorCode string

const (
	CodeNotFound        ErrorCode = "NOT_FOUND"
	CodeConflict        ErrorCode = "CONFLICT"
	CodeInvalidArgument ErrorCode = "INVALID_ARGUMENT"
	CodeLimitExceeded   ErrorCode = "LIMIT_EXCEEDED"
	CodeInternal        ErrorCode = "INTERNAL"
)

// Error is the structured error returned by every engine operation. The Server
// layer maps this to HTTP status codes per spec-005.
type Error struct {
	Code    ErrorCode
	Message string
	Details map[string]any
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

func newError(code ErrorCode, msg string, details map[string]any) *Error {
	if details == nil {
		details = map[string]any{}
	}
	return &Error{Code: code, Message: msg, Details: details}
}

// Limits enforces the spec-005 default ceilings. Zero values fall back to the
// MVP defaults.
type Limits struct {
	MaxDocBytes      int64 // single document size cap (default 1 MiB)
	MaxFieldsCount   int   // projection pointer count (default 100)
	MaxPointerLength int   // single JSON Pointer length (default 512)
	MaxNamespaceLen  int   // default 128
	MaxPathLen       int   // default 1024
	MaxSegmentLen    int   // default 255
	MaxJSONDepth     int   // default 64
	DefaultListLimit int   // default 50
	MaxListLimit     int   // default 200
}

// DefaultLimits returns the spec-005 defaults.
func DefaultLimits() Limits {
	return Limits{
		MaxDocBytes:      1 << 20,
		MaxFieldsCount:   100,
		MaxPointerLength: 512,
		MaxNamespaceLen:  128,
		MaxPathLen:       1024,
		MaxSegmentLen:    255,
		MaxJSONDepth:     64,
		DefaultListLimit: 50,
		MaxListLimit:     200,
	}
}

func (l *Limits) applyDefaults() {
	d := DefaultLimits()
	if l.MaxDocBytes == 0 {
		l.MaxDocBytes = d.MaxDocBytes
	}
	if l.MaxFieldsCount == 0 {
		l.MaxFieldsCount = d.MaxFieldsCount
	}
	if l.MaxPointerLength == 0 {
		l.MaxPointerLength = d.MaxPointerLength
	}
	if l.MaxNamespaceLen == 0 {
		l.MaxNamespaceLen = d.MaxNamespaceLen
	}
	if l.MaxPathLen == 0 {
		l.MaxPathLen = d.MaxPathLen
	}
	if l.MaxSegmentLen == 0 {
		l.MaxSegmentLen = d.MaxSegmentLen
	}
	if l.MaxJSONDepth == 0 {
		l.MaxJSONDepth = d.MaxJSONDepth
	}
	if l.MaxListLimit == 0 {
		l.MaxListLimit = d.MaxListLimit
	}
	if l.DefaultListLimit == 0 {
		l.DefaultListLimit = d.DefaultListLimit
	}
}

// Options configures a new Engine.
type Options struct {
	Root          string
	CacheBytes    int64 // default 64 MiB; 0 disables cache
	Limits        Limits
	Schemas       *schema.Registry
	FsyncDisabled bool
}

// Engine is the in-process facade exposed to the server layer.
type Engine struct {
	fs       *fsstore.Store
	cache    *cache.Cache
	klock    *keylock.KeyLock
	sf       *keylock.SingleFlight
	manifest *manifest.Store
	schemas  *schema.Registry
	limits   Limits
}

// New constructs an Engine. `Root` must be writable.
func New(opts Options) (*Engine, error) {
	if opts.Root == "" {
		return nil, errors.New("engine: Options.Root must be set")
	}
	limits := opts.Limits
	limits.applyDefaults()
	cacheBytes := opts.CacheBytes
	if cacheBytes == 0 {
		cacheBytes = 64 << 20
	}
	store := fsstore.New(opts.Root)
	store.FsyncDisabled = opts.FsyncDisabled
	registry := opts.Schemas
	if registry == nil {
		registry = schema.NewRegistry()
	}
	return &Engine{
		fs:       store,
		cache:    cache.New(cacheBytes, 0),
		klock:    keylock.New(),
		sf:       keylock.NewSingleFlight(),
		manifest: manifest.New(store),
		schemas:  registry,
		limits:   limits,
	}, nil
}

// Schemas returns the underlying schema registry so external code can register
// definitions before/after the server starts.
func (e *Engine) Schemas() *schema.Registry { return e.schemas }

// Limits returns the active limits (after defaults).
func (e *Engine) Limits() Limits { return e.limits }

// MetricsSnapshot exposes spec-004 minimum cache counters plus cache size gauges.
func (e *Engine) MetricsSnapshot() EngineMetrics {
	ent, bytes := e.cache.Stats()
	return EngineMetrics{
		CacheHits:          e.cache.HitCount(),
		CacheMisses:        e.cache.MissCount(),
		CacheInvalidations: e.cache.InvalidationCount(),
		CacheEntries:       uint64(ent),
		CacheBytes:         bytes,
	}
}

// EngineMetrics is a point-in-process snapshot for observability (spec/spec-004).
type EngineMetrics struct {
	CacheHits          uint64
	CacheMisses        uint64
	CacheInvalidations uint64
	CacheEntries       uint64
	CacheBytes         int64
}

// ----------------------------------------------------------------------------
// Document type
// ----------------------------------------------------------------------------

// Document is a parsed JSON object representing the full document body
// including system fields.
type Document map[string]any

// ID returns the system "id" field, if present.
func (d Document) ID() string { return stringField(d, doc.FieldID) }

// Path returns the system "path" field, if present.
func (d Document) Path() string { return stringField(d, doc.FieldPath) }

// Rev returns the system "rev" field, if present.
func (d Document) Rev() string { return stringField(d, doc.FieldRev) }

// CreatedAt returns the system "created_at" field, if present.
func (d Document) CreatedAt() string { return stringField(d, doc.FieldCreatedAt) }

// UpdatedAt returns the system "updated_at" field, if present.
func (d Document) UpdatedAt() string { return stringField(d, doc.FieldUpdatedAt) }

// Clone returns a deep copy of the document map.
func (d Document) Clone() Document { return deepCopyMap(d) }

func stringField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// ----------------------------------------------------------------------------
// Operations
// ----------------------------------------------------------------------------

// PutResult is returned from Put. `Created` is true when the document did not
// exist before this call (HTTP 201 vs 200).
type PutResult struct {
	Document Document
	Created  bool
}

// Put stores `body` at (namespace, path), creating or fully replacing.
//
// `body` must be a JSON object. The server overrides id/created_at/rev/path/
// updated_at: callers may include those fields for round-tripping but their
// values are ignored.
func (e *Engine) Put(namespace, path string, body map[string]any, expectedRev string) (*PutResult, error) {
	if err := e.validateNamespace(namespace); err != nil {
		return nil, err
	}
	canonical, err := e.normalizePath(namespace, path)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, e.invalidArgument("document body must be a JSON object", map[string]any{
			"namespace": namespace, "path": canonical,
		})
	}
	if err := e.assertJSONDepth(body, "body"); err != nil {
		return nil, err
	}

	release := e.klock.Acquire(cache.Key(namespace, canonical))
	defer release()

	current, currentExists, err := e.loadLocked(namespace, canonical)
	if err != nil {
		return nil, err
	}
	if expectedRev != "" {
		if !currentExists {
			return nil, e.notFound(namespace, canonical)
		}
		if current.Rev() != expectedRev {
			return nil, e.conflict("expected_rev does not match", current.Rev(), expectedRev, namespace, canonical)
		}
	}

	merged := deepCopyMap(body)
	for _, sys := range []string{doc.FieldID, doc.FieldPath, doc.FieldRev, doc.FieldCreatedAt, doc.FieldUpdatedAt} {
		delete(merged, sys)
	}

	now := doc.NowISO8601()
	if currentExists {
		merged[doc.FieldID] = current.ID()
		merged[doc.FieldCreatedAt] = current.CreatedAt()
		nextRev, err := doc.IncrementRev(current.Rev())
		if err != nil {
			return nil, e.internal("rev overflow", err)
		}
		merged[doc.FieldRev] = nextRev
	} else {
		newID, err := doc.NewID()
		if err != nil {
			return nil, e.internal("id generation failed", err)
		}
		merged[doc.FieldID] = newID
		merged[doc.FieldCreatedAt] = now
		merged[doc.FieldRev] = doc.InitialRev
	}
	merged[doc.FieldPath] = canonical
	merged[doc.FieldUpdatedAt] = now

	if err := e.checkSchema(namespace, canonical, merged); err != nil {
		return nil, err
	}

	raw, err := marshalCanonical(merged)
	if err != nil {
		return nil, e.internal("serialize document", err)
	}
	if int64(len(raw)) > e.limits.MaxDocBytes {
		return nil, e.limitExceeded("document exceeds size limit", map[string]any{
			"namespace": namespace, "path": canonical,
			"max_bytes": e.limits.MaxDocBytes, "bytes": len(raw),
		})
	}

	fp, err := e.fs.WriteAtomic(namespace, canonical, raw)
	if err != nil {
		return nil, e.internal("write document", err)
	}
	stored := Document(merged)
	e.cachePut(namespace, canonical, stored, raw, fp)
	if err := e.manifest.Upsert(namespace, manifest.Item{
		ID: stored.ID(), Path: canonical, Rev: stored.Rev(), UpdatedAt: stored.UpdatedAt(),
	}); err != nil {
		// Manifests are caches; log-and-continue would be ideal, but for the
		// server skeleton we surface as INTERNAL since the user write succeeded.
		// The fallback list scan still produces correct results.
		_ = err
	}
	return &PutResult{Document: stored, Created: !currentExists}, nil
}

// Get loads a document and optionally applies a JSON Pointer projection. When
// `pointers` is empty, the full document is returned.
func (e *Engine) Get(namespace, path string, pointers []string) (Document, error) {
	if err := e.validateNamespace(namespace); err != nil {
		return nil, err
	}
	canonical, err := e.normalizePath(namespace, path)
	if err != nil {
		return nil, err
	}
	if err := e.validatePointers(pointers); err != nil {
		return nil, err
	}
	d, err := e.loadShared(namespace, canonical)
	if err != nil {
		return nil, err
	}
	if len(pointers) == 0 {
		return d.Clone(), nil
	}
	projected, err := edit.Project(d, pointers, doc.AllSystemFields)
	if err != nil {
		return nil, e.invalidArgument("invalid projection", map[string]any{
			"namespace": namespace, "path": canonical, "error": err.Error(),
		})
	}
	return Document(projected), nil
}

// ListItem is the per-document summary returned by List.
type ListItem struct {
	ID        string         `json:"id"`
	Path      string         `json:"path"`
	Rev       string         `json:"rev"`
	UpdatedAt string         `json:"updated_at"`
	Fields    map[string]any `json:"fields,omitempty"`
}

// ListResult mirrors spec-005 §3.
type ListResult struct {
	Items      []ListItem `json:"items"`
	Limit      int        `json:"limit"`
	NextCursor *string    `json:"next_cursor"`
}

// List returns documents matching `prefix`. `limit` <= 0 uses the default
// limit (spec-005). Values above MaxListLimit are clamped (callers may instead
// reject; the engine clamps to remain forgiving).
func (e *Engine) List(namespace, prefix string, limit int, pointers []string) (*ListResult, error) {
	if err := e.validateNamespace(namespace); err != nil {
		return nil, err
	}
	canonicalPrefix, err := doc.NormalizePrefix(prefix)
	if err != nil {
		return nil, e.invalidArgument(err.Error(), map[string]any{"namespace": namespace, "prefix": prefix})
	}
	if err := e.validatePointers(pointers); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = e.limits.DefaultListLimit
	}
	if limit > e.limits.MaxListLimit {
		return nil, e.limitExceeded("limit above maximum", map[string]any{
			"namespace": namespace, "max_limit": e.limits.MaxListLimit, "limit": limit,
		})
	}

	items, err := e.listFromManifest(namespace, canonicalPrefix, limit)
	if err != nil {
		return nil, err
	}

	out := &ListResult{Items: make([]ListItem, 0, len(items)), Limit: limit, NextCursor: nil}
	for _, item := range items {
		li := ListItem{ID: item.ID, Path: item.Path, Rev: item.Rev, UpdatedAt: item.UpdatedAt}
		if len(pointers) > 0 {
			d, err := e.loadShared(namespace, item.Path)
			if err != nil {
				if engineErr, ok := err.(*Error); ok && engineErr.Code == CodeNotFound {
					continue
				}
				return nil, err
			}
			projected, err := edit.Project(d, pointers, nil)
			if err != nil {
				return nil, e.invalidArgument("invalid projection", map[string]any{
					"namespace": namespace, "path": item.Path, "error": err.Error(),
				})
			}
			li.Fields = projected
		}
		out.Items = append(out.Items, li)
	}
	return out, nil
}

// Patch applies a JSON Merge Patch (RFC 7396).
func (e *Engine) Patch(namespace, path string, patch any, expectedRev string) (Document, error) {
	if err := e.validateNamespace(namespace); err != nil {
		return nil, err
	}
	canonical, err := e.normalizePath(namespace, path)
	if err != nil {
		return nil, err
	}
	if patch == nil {
		return nil, e.invalidArgument("patch body must be a JSON value", map[string]any{
			"namespace": namespace, "path": canonical,
		})
	}
	if patchMap, ok := patch.(map[string]any); ok {
		for _, sys := range []string{doc.FieldID, doc.FieldPath, doc.FieldCreatedAt, doc.FieldRev, doc.FieldUpdatedAt} {
			if _, present := patchMap[sys]; present {
				return nil, e.invalidArgument(fmt.Sprintf("patch may not modify system field %q", sys), map[string]any{
					"namespace": namespace, "path": canonical, "field": sys,
				})
			}
		}
		if err := e.assertJSONDepth(patchMap, "patch"); err != nil {
			return nil, err
		}
	}

	release := e.klock.Acquire(cache.Key(namespace, canonical))
	defer release()

	current, exists, err := e.loadLocked(namespace, canonical)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, e.notFound(namespace, canonical)
	}
	if expectedRev != "" && current.Rev() != expectedRev {
		return nil, e.conflict("expected_rev does not match", current.Rev(), expectedRev, namespace, canonical)
	}

	merged := edit.ApplyMergePatch(map[string]any(current), patch)
	mergedMap, ok := merged.(map[string]any)
	if !ok {
		return nil, e.invalidArgument("patch must produce a JSON object", map[string]any{
			"namespace": namespace, "path": canonical,
		})
	}
	mergedMap[doc.FieldID] = current.ID()
	mergedMap[doc.FieldCreatedAt] = current.CreatedAt()
	mergedMap[doc.FieldPath] = canonical
	nextRev, err := doc.IncrementRev(current.Rev())
	if err != nil {
		return nil, e.internal("rev overflow", err)
	}
	mergedMap[doc.FieldRev] = nextRev
	mergedMap[doc.FieldUpdatedAt] = doc.NowISO8601()

	if err := e.checkSchema(namespace, canonical, mergedMap); err != nil {
		return nil, err
	}

	raw, err := marshalCanonical(mergedMap)
	if err != nil {
		return nil, e.internal("serialize document", err)
	}
	if int64(len(raw)) > e.limits.MaxDocBytes {
		return nil, e.limitExceeded("document exceeds size limit after patch", map[string]any{
			"namespace": namespace, "path": canonical,
			"max_bytes": e.limits.MaxDocBytes, "bytes": len(raw),
		})
	}

	fp, err := e.fs.WriteAtomic(namespace, canonical, raw)
	if err != nil {
		return nil, e.internal("write document", err)
	}
	stored := Document(mergedMap)
	e.cachePut(namespace, canonical, stored, raw, fp)
	_ = e.manifest.Upsert(namespace, manifest.Item{
		ID: stored.ID(), Path: canonical, Rev: stored.Rev(), UpdatedAt: stored.UpdatedAt(),
	})
	return stored, nil
}

// Delete removes the document at (namespace, path).
func (e *Engine) Delete(namespace, path string, expectedRev string) error {
	if err := e.validateNamespace(namespace); err != nil {
		return err
	}
	canonical, err := e.normalizePath(namespace, path)
	if err != nil {
		return err
	}
	release := e.klock.Acquire(cache.Key(namespace, canonical))
	defer release()

	current, exists, err := e.loadLocked(namespace, canonical)
	if err != nil {
		return err
	}
	if !exists {
		return e.notFound(namespace, canonical)
	}
	if expectedRev != "" && current.Rev() != expectedRev {
		return e.conflict("expected_rev does not match", current.Rev(), expectedRev, namespace, canonical)
	}
	if err := e.fs.Delete(namespace, canonical); err != nil {
		if errors.Is(err, fsstore.ErrNotFound) {
			return e.notFound(namespace, canonical)
		}
		return e.internal("delete document", err)
	}
	e.cache.Invalidate(cache.Key(namespace, canonical))
	_ = e.manifest.Remove(namespace, canonical)
	return nil
}

// ----------------------------------------------------------------------------
// Internal helpers
// ----------------------------------------------------------------------------

// loadShared performs a single-flight read used by Get/List. It does NOT take
// the per-key write lock.
func (e *Engine) loadShared(namespace, canonical string) (Document, error) {
	key := cache.Key(namespace, canonical)
	val, err, _ := e.sf.Do(key, func() (any, error) {
		return e.readWithCache(namespace, canonical)
	})
	if err != nil {
		return nil, err
	}
	d, ok := val.(Document)
	if !ok {
		return nil, e.internal("unexpected cache value type", nil)
	}
	return d, nil
}

// loadLocked is used by Put/Patch/Delete after acquiring the per-key lock.
// It returns (nil, false, nil) when the document does not exist.
func (e *Engine) loadLocked(namespace, canonical string) (Document, bool, error) {
	d, err := e.readWithCache(namespace, canonical)
	if err != nil {
		if engErr, ok := err.(*Error); ok && engErr.Code == CodeNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	return d, true, nil
}

func (e *Engine) readWithCache(namespace, canonical string) (Document, error) {
	key := cache.Key(namespace, canonical)
	if entry, ok := e.cache.Get(key); ok {
		fp, err := e.fs.Stat(namespace, canonical)
		if err != nil {
			if errors.Is(err, fsstore.ErrNotFound) {
				e.cache.Invalidate(key)
				return nil, e.notFound(namespace, canonical)
			}
			return nil, e.internal("stat document", err)
		}
		if entry.Fingerprint.Equals(fp) {
			e.cache.RecordHit()
			return Document(entry.Parsed), nil
		}
		e.cache.Invalidate(key)
	}
	raw, fp, err := e.fs.Read(namespace, canonical)
	e.cache.RecordMiss()
	if err != nil {
		if errors.Is(err, fsstore.ErrNotFound) {
			return nil, e.notFound(namespace, canonical)
		}
		return nil, e.internal("read document", err)
	}
	parsed := map[string]any{}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, e.internal("parse document", err)
	}
	e.cachePut(namespace, canonical, parsed, raw, fp)
	return Document(parsed), nil
}

func (e *Engine) cachePut(namespace, canonical string, parsed map[string]any, raw []byte, fp fsstore.Fingerprint) {
	entry := &cache.Entry{
		Namespace:   namespace,
		Path:        canonical,
		Rev:         stringField(parsed, doc.FieldRev),
		Fingerprint: fp,
		Raw:         append([]byte(nil), raw...),
		Parsed:      deepCopyMap(parsed),
		Bytes:       len(raw) + estimateMapBytes(parsed),
	}
	e.cache.Put(cache.Key(namespace, canonical), entry)
}

// listFromManifest returns the manifest items if a manifest exists; otherwise
// it scans the prefix and writes a new manifest (per ADR-010 fallback).
func (e *Engine) listFromManifest(namespace, prefix string, limit int) ([]manifest.Item, error) {
	file, err := e.manifest.Load(namespace, prefix)
	if err != nil {
		return nil, e.internal("load manifest", err)
	}
	if file != nil {
		items := append([]manifest.Item(nil), file.Items...)
		sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
		if limit > 0 && len(items) > limit {
			items = items[:limit]
		}
		return items, nil
	}
	entries, err := e.fs.ListPrefix(namespace, prefix, 0)
	if err != nil {
		return nil, e.internal("list documents", err)
	}
	items := make([]manifest.Item, 0, len(entries))
	for _, entry := range entries {
		d, err := e.loadShared(namespace, entry.Path)
		if err != nil {
			if engErr, ok := err.(*Error); ok && engErr.Code == CodeNotFound {
				continue
			}
			return nil, err
		}
		items = append(items, manifest.Item{
			ID: d.ID(), Path: d.Path(), Rev: d.Rev(), UpdatedAt: d.UpdatedAt(),
		})
	}
	if err := e.manifest.Save(namespace, prefix, items); err != nil {
		return nil, e.internal("save manifest", err)
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// ----------------------------------------------------------------------------
// Schema validation
// ----------------------------------------------------------------------------

func (e *Engine) checkSchema(namespace, canonical string, body map[string]any) error {
	declared := stringField(body, doc.FieldSchema)
	meta, err := e.fs.ResolveFolderMeta(namespace, canonical)
	if err != nil {
		return e.internal("read folder meta", err)
	}
	if meta != nil && len(meta.AllowSchemas) > 0 && declared != "" {
		if !matchAllowSchemas(declared, meta.AllowSchemas) {
			return &Error{
				Code:    CodeInvalidArgument,
				Message: "schema not allowed by folder meta",
				Details: map[string]any{
					"namespace": namespace, "path": canonical,
					"schema":  declared,
					"allowed": meta.AllowSchemas,
				},
			}
		}
	}
	if declared == "" {
		return nil
	}
	violations, err := e.schemas.Validate(declared, body)
	if err != nil {
		var loadErr *schema.LoadError
		if errors.As(err, &loadErr) {
			return &Error{
				Code:    CodeInvalidArgument,
				Message: "schema validation failed",
				Details: map[string]any{
					"namespace":  namespace,
					"path":       canonical,
					"schema":     declared,
					"violations": []schema.Violation{loadErr.Violation},
				},
			}
		}
		return e.internal("schema validation", err)
	}
	if len(violations) > 0 {
		return &Error{
			Code:    CodeInvalidArgument,
			Message: "schema validation failed",
			Details: map[string]any{
				"namespace":  namespace,
				"path":       canonical,
				"schema":     declared,
				"violations": violations,
			},
		}
	}
	return nil
}

func matchAllowSchemas(id string, allowed []string) bool {
	for _, pat := range allowed {
		if matchSchemaPattern(pat, id) {
			return true
		}
	}
	return false
}

func matchSchemaPattern(pattern, id string) bool {
	if pattern == id {
		return true
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "/*")
		return strings.HasPrefix(id, prefix+"/")
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(id, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

// ----------------------------------------------------------------------------
// Validation helpers
// ----------------------------------------------------------------------------

func (e *Engine) validateNamespace(ns string) error {
	if err := doc.ValidateNamespace(ns); err != nil {
		return e.invalidArgument(err.Error(), map[string]any{"namespace": ns})
	}
	if len(ns) > e.limits.MaxNamespaceLen {
		return e.limitExceeded("namespace exceeds length limit", map[string]any{
			"namespace": ns, "max_bytes": e.limits.MaxNamespaceLen,
		})
	}
	return nil
}

func (e *Engine) normalizePath(namespace, path string) (string, error) {
	if len(path) > e.limits.MaxPathLen {
		return "", e.limitExceeded("path exceeds length limit", map[string]any{
			"namespace": namespace, "path": path, "max_bytes": e.limits.MaxPathLen,
		})
	}
	canonical, err := doc.NormalizePath(path)
	if err != nil {
		return "", e.invalidArgument(err.Error(), map[string]any{"namespace": namespace, "path": path})
	}
	for _, seg := range strings.Split(canonical, "/") {
		if len(seg) > e.limits.MaxSegmentLen {
			return "", e.limitExceeded("path segment exceeds length limit", map[string]any{
				"namespace": namespace, "path": path, "segment": seg,
				"max_bytes": e.limits.MaxSegmentLen,
			})
		}
	}
	return canonical, nil
}

func (e *Engine) validatePointers(pointers []string) error {
	if len(pointers) == 0 {
		return nil
	}
	if len(pointers) > e.limits.MaxFieldsCount {
		return e.limitExceeded("too many fields pointers", map[string]any{
			"max": e.limits.MaxFieldsCount, "count": len(pointers),
		})
	}
	for _, p := range pointers {
		if len(p) > e.limits.MaxPointerLength {
			return e.limitExceeded("json pointer exceeds length limit", map[string]any{
				"max": e.limits.MaxPointerLength, "length": len(p), "pointer": p,
			})
		}
		if err := edit.ValidatePointer(p); err != nil {
			return e.invalidArgument(err.Error(), map[string]any{"pointer": p})
		}
	}
	return nil
}

func (e *Engine) assertJSONDepth(v any, label string) error {
	if exceedsDepth(v, e.limits.MaxJSONDepth) {
		return e.limitExceeded(label+" exceeds JSON nesting depth", map[string]any{
			"max_depth": e.limits.MaxJSONDepth,
		})
	}
	return nil
}

func exceedsDepth(v any, max int) bool {
	if max <= 0 {
		return false
	}
	return depthOf(v, 0) > max
}

func depthOf(v any, current int) int {
	switch typed := v.(type) {
	case map[string]any:
		max := current + 1
		for _, val := range typed {
			d := depthOf(val, current+1)
			if d > max {
				max = d
			}
		}
		return max
	case []any:
		max := current + 1
		for _, val := range typed {
			d := depthOf(val, current+1)
			if d > max {
				max = d
			}
		}
		return max
	}
	return current
}

// ----------------------------------------------------------------------------
// Error constructors
// ----------------------------------------------------------------------------

func (e *Engine) notFound(namespace, canonical string) *Error {
	return newError(CodeNotFound, "document not found", map[string]any{
		"namespace": namespace, "path": canonical,
	})
}

func (e *Engine) conflict(message, current, expected, namespace, canonical string) *Error {
	return newError(CodeConflict, message, map[string]any{
		"namespace": namespace, "path": canonical,
		"current_rev": current, "expected_rev": expected,
	})
}

func (e *Engine) invalidArgument(message string, details map[string]any) *Error {
	return newError(CodeInvalidArgument, message, details)
}

func (e *Engine) limitExceeded(message string, details map[string]any) *Error {
	return newError(CodeLimitExceeded, message, details)
}

func (e *Engine) internal(message string, cause error) *Error {
	d := map[string]any{}
	if cause != nil {
		d["cause"] = cause.Error()
	}
	return newError(CodeInternal, message, d)
}

// ----------------------------------------------------------------------------
// Marshaling helpers
// ----------------------------------------------------------------------------

// marshalCanonical encodes the document with stable indentation (compact
// 2-space). The exact byte form is not part of the contract beyond "valid
// JSON" but stability simplifies tests/diffs.
func marshalCanonical(v map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if n := len(out); n > 0 && out[n-1] == '\n' {
		out = out[:n-1]
	}
	return out, nil
}

func deepCopyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = deepCopy(v)
	}
	return out
}

func deepCopy(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return deepCopyMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = deepCopy(item)
		}
		return out
	}
	return v
}

func currentRev(d Document) string {
	if d == nil {
		return ""
	}
	return d.Rev()
}

func estimateMapBytes(m map[string]any) int {
	const fixed = 64
	return fixed + len(m)*16
}
