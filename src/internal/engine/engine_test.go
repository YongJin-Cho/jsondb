package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := New(Options{Root: t.TempDir(), FsyncDisabled: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return e
}

func TestPutGetCRUD(t *testing.T) {
	e := newTestEngine(t)

	put1, err := e.Put("default", "spec/foo", map[string]any{"title": "v1"}, "")
	if err != nil {
		t.Fatalf("put1: %v", err)
	}
	if !put1.Created {
		t.Fatalf("expected created=true on first put")
	}
	if put1.Document.Rev() != "1" {
		t.Fatalf("expected rev=1, got %q", put1.Document.Rev())
	}
	if put1.Document.Path() != "spec/foo" {
		t.Fatalf("path mismatch: %q", put1.Document.Path())
	}
	if put1.Document.ID() == "" {
		t.Fatalf("missing id")
	}

	got, err := e.Get("default", "spec/foo", nil)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Rev() != "1" || got["title"] != "v1" {
		t.Fatalf("get returned %v", got)
	}

	put2, err := e.Put("default", "spec/foo", map[string]any{"title": "v2"}, "")
	if err != nil {
		t.Fatalf("put2: %v", err)
	}
	if put2.Created {
		t.Fatalf("expected created=false on replace")
	}
	if put2.Document.Rev() != "2" {
		t.Fatalf("expected rev=2 after replace, got %q", put2.Document.Rev())
	}
	if put2.Document.ID() != put1.Document.ID() {
		t.Fatalf("id changed across replace: %q -> %q", put1.Document.ID(), put2.Document.ID())
	}

	patched, err := e.Patch("default", "spec/foo", map[string]any{"status": "draft"}, "")
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if patched.Rev() != "3" {
		t.Fatalf("expected rev=3 after patch, got %q", patched.Rev())
	}
	if patched["status"] != "draft" || patched["title"] != "v2" {
		t.Fatalf("patch result wrong: %v", patched)
	}

	if err := e.Delete("default", "spec/foo", ""); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := e.Get("default", "spec/foo", nil); !isCode(err, CodeNotFound) {
		t.Fatalf("expected NOT_FOUND after delete, got %v", err)
	}
}

func TestProjection(t *testing.T) {
	e := newTestEngine(t)
	_, err := e.Put("default", "spec/foo", map[string]any{
		"title": "hello",
		"meta":  map[string]any{"tags": []any{"a", "b"}, "private": "x"},
	}, "")
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	got, err := e.Get("default", "spec/foo", []string{"/title", "/meta/tags"})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got["title"] != "hello" {
		t.Fatalf("title missing: %v", got)
	}
	meta, _ := got["meta"].(map[string]any)
	if _, ok := meta["private"]; ok {
		t.Fatalf("non-projected field included: %v", meta)
	}
	for _, k := range []string{"id", "path", "rev", "created_at", "updated_at"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("system field %q missing under projection", k)
		}
	}
}

func TestPutWithExpectedRevMissingDocument(t *testing.T) {
	e := newTestEngine(t)
	if _, err := e.Put("default", "spec/missing", map[string]any{"v": 1.0}, "1"); !isCode(err, CodeNotFound) {
		t.Fatalf("expected NOT_FOUND when expected_rev set but document absent, got %v", err)
	}
}

func TestOptimisticLock(t *testing.T) {
	e := newTestEngine(t)
	put1, err := e.Put("default", "spec/foo", map[string]any{"v": 1.0}, "")
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := e.Put("default", "spec/foo", map[string]any{"v": 2.0}, "999"); !isCode(err, CodeConflict) {
		t.Fatalf("expected CONFLICT for stale rev, got %v", err)
	}
	if _, err := e.Patch("default", "spec/foo", map[string]any{"v": 3.0}, "0"); !isCode(err, CodeConflict) {
		t.Fatalf("expected CONFLICT for stale rev on patch, got %v", err)
	}
	if err := e.Delete("default", "spec/foo", "0"); !isCode(err, CodeConflict) {
		t.Fatalf("expected CONFLICT for stale rev on delete, got %v", err)
	}
	patched, err := e.Patch("default", "spec/foo", map[string]any{"v": 3.0}, put1.Document.Rev())
	if err != nil {
		t.Fatalf("patch with correct rev: %v", err)
	}
	if patched.Rev() != "2" {
		t.Fatalf("expected rev=2, got %q", patched.Rev())
	}
}

func TestPatchSystemFieldsRejected(t *testing.T) {
	e := newTestEngine(t)
	_, err := e.Put("default", "spec/foo", map[string]any{"v": 1.0}, "")
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	for _, sys := range []string{"id", "path", "created_at", "rev", "updated_at"} {
		_, err := e.Patch("default", "spec/foo", map[string]any{sys: "x"}, "")
		if !isCode(err, CodeInvalidArgument) {
			t.Fatalf("expected INVALID_ARGUMENT for patching %q, got %v", sys, err)
		}
	}
}

func TestPathNormalization(t *testing.T) {
	e := newTestEngine(t)
	if _, err := e.Get("default", "spec//bad", nil); !isCode(err, CodeInvalidArgument) {
		t.Fatalf("expected INVALID_ARGUMENT for empty segment, got %v", err)
	}
	if _, err := e.Get("default", "../escape", nil); !isCode(err, CodeInvalidArgument) {
		t.Fatalf("expected INVALID_ARGUMENT for '..', got %v", err)
	}
	if _, err := e.Get("default", "trailing/", nil); !isCode(err, CodeInvalidArgument) {
		t.Fatalf("expected INVALID_ARGUMENT for trailing slash, got %v", err)
	}
	put1, err := e.Put("default", "/spec/foo", map[string]any{"v": 1.0}, "")
	if err != nil {
		t.Fatalf("put with leading /: %v", err)
	}
	if put1.Document.Path() != "spec/foo" {
		t.Fatalf("path not normalized: %q", put1.Document.Path())
	}
	if _, err := e.Get("default", "spec/foo", nil); err != nil {
		t.Fatalf("expected found after leading-slash put, got %v", err)
	}
}

func TestList(t *testing.T) {
	e := newTestEngine(t)
	for _, p := range []string{"spec/a", "spec/b", "arch/x"} {
		if _, err := e.Put("default", p, map[string]any{"title": p}, ""); err != nil {
			t.Fatalf("put %s: %v", p, err)
		}
	}
	res, err := e.List("default", "spec/", 0, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 items, got %d (%v)", len(res.Items), res.Items)
	}
	got := []string{res.Items[0].Path, res.Items[1].Path}
	if got[0] != "spec/a" || got[1] != "spec/b" {
		t.Fatalf("unexpected list result: %v", got)
	}

	// list with projection
	res, err = e.List("default", "spec/", 0, []string{"/title"})
	if err != nil {
		t.Fatalf("list w/ projection: %v", err)
	}
	if res.Items[0].Fields["title"] != "spec/a" {
		t.Fatalf("expected projected title, got %v", res.Items[0])
	}
}

func TestListLimit(t *testing.T) {
	e := newTestEngine(t)
	for i := 0; i < 5; i++ {
		if _, err := e.Put("default", "x/"+strconv.Itoa(i), map[string]any{}, ""); err != nil {
			t.Fatalf("put: %v", err)
		}
	}
	res, err := e.List("default", "x", 2, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 items by limit, got %d", len(res.Items))
	}
	if _, err := e.List("default", "x", 9999, nil); !isCode(err, CodeLimitExceeded) {
		t.Fatalf("expected LIMIT_EXCEEDED for big limit, got %v", err)
	}
}

func TestDocSizeLimit(t *testing.T) {
	e, err := New(Options{Root: t.TempDir(), FsyncDisabled: true,
		Limits: Limits{MaxDocBytes: 256}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	big := map[string]any{"v": string(make([]byte, 1024))}
	if _, err := e.Put("default", "spec/big", big, ""); !isCode(err, CodeLimitExceeded) {
		t.Fatalf("expected LIMIT_EXCEEDED, got %v", err)
	}
}

func TestSchemaValidation(t *testing.T) {
	e := newTestEngine(t)
	if err := e.Schemas().Register("x://user/v1", []byte(`{
		"type":"object",
		"required":["name"],
		"properties":{"name":{"type":"string"}}
	}`)); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := e.Put("default", "users/a", map[string]any{
		"$schema": "x://user/v1", "name": "drajin",
	}, ""); err != nil {
		t.Fatalf("valid put: %v", err)
	}
	if _, err := e.Put("default", "users/b", map[string]any{
		"$schema": "x://user/v1", "name": 7.0,
	}, ""); !isCode(err, CodeInvalidArgument) {
		t.Fatalf("expected INVALID_ARGUMENT for bad schema value, got %v", err)
	}
	if _, err := e.Put("default", "users/c", map[string]any{
		"$schema": "missing://schema", "name": "x",
	}, ""); !isCode(err, CodeInvalidArgument) {
		t.Fatalf("expected INVALID_ARGUMENT for missing schema, got %v", err)
	}
}

func TestFolderMetaAllowSchemas(t *testing.T) {
	e := newTestEngine(t)
	root := e.fs.Root
	if err := os.MkdirAll(filepath.Join(root, "default", "spec"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "default", "spec", "_meta.json"),
		[]byte(`{"allow_schemas":["spec/*"]}`), 0o644); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	_ = e.Schemas().Register("spec/foo", []byte(`{"type":"object"}`))
	_ = e.Schemas().Register("other/bar", []byte(`{"type":"object"}`))
	if _, err := e.Put("default", "spec/ok", map[string]any{"$schema": "spec/foo"}, ""); err != nil {
		t.Fatalf("expected allowed, got %v", err)
	}
	if _, err := e.Put("default", "spec/no", map[string]any{"$schema": "other/bar"}, ""); !isCode(err, CodeInvalidArgument) {
		t.Fatalf("expected INVALID_ARGUMENT for disallowed schema, got %v", err)
	}
}

func TestManifestUpdatedOnWrites(t *testing.T) {
	e := newTestEngine(t)
	if _, err := e.Put("default", "spec/a", map[string]any{}, ""); err != nil {
		t.Fatalf("put a: %v", err)
	}
	// First List builds the manifest.
	if _, err := e.List("default", "spec/", 0, nil); err != nil {
		t.Fatalf("list 1: %v", err)
	}
	if _, err := e.Put("default", "spec/b", map[string]any{}, ""); err != nil {
		t.Fatalf("put b: %v", err)
	}
	res, err := e.List("default", "spec/", 0, nil)
	if err != nil {
		t.Fatalf("list 2: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("manifest not updated on second put: %v", res.Items)
	}
	if err := e.Delete("default", "spec/a", ""); err != nil {
		t.Fatalf("delete: %v", err)
	}
	res, err = e.List("default", "spec/", 0, nil)
	if err != nil {
		t.Fatalf("list 3: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Path != "spec/b" {
		t.Fatalf("manifest not updated on delete: %v", res.Items)
	}
}

func isCode(err error, code ErrorCode) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	return e.Code == code
}
