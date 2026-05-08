package fsstore

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestAtomicWriteAndRead(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.FsyncDisabled = true
	fp1, err := s.WriteAtomic("ns", "spec/foo", []byte(`{"a":1}`))
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if fp1.Size != int64(len(`{"a":1}`)) {
		t.Fatalf("fingerprint size mismatch: %+v", fp1)
	}
	data, fp2, err := s.Read("ns", "spec/foo")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != `{"a":1}` {
		t.Fatalf("data mismatch: %q", data)
	}
	if !fp1.Equals(fp2) {
		t.Fatalf("fingerprints differ across read: %+v vs %+v", fp1, fp2)
	}
	if _, err := os.Stat(s.DocPath("ns", "spec/foo")); err != nil {
		t.Fatalf("expected doc file on disk: %v", err)
	}
}

func TestReadMissing(t *testing.T) {
	s := New(t.TempDir())
	s.FsyncDisabled = true
	if _, _, err := s.Read("ns", "nope"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestDelete(t *testing.T) {
	s := New(t.TempDir())
	s.FsyncDisabled = true
	if _, err := s.WriteAtomic("ns", "a", []byte("{}")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := s.Delete("ns", "a"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := s.Delete("ns", "a"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

func TestListPrefixSkipsSystemAndMeta(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.FsyncDisabled = true
	mustWrite(t, s, "ns", "spec/a", `{}`)
	mustWrite(t, s, "ns", "spec/b", `{}`)
	mustWrite(t, s, "ns", "arch/x", `{}`)
	if err := os.MkdirAll(filepath.Join(dir, "ns", SystemDir), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ns", SystemDir, "secret.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ns", "spec", FolderMetaFile), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write meta: %v", err)
	}

	entries, err := s.ListPrefix("ns", "spec", 0)
	if err != nil {
		t.Fatalf("list spec: %v", err)
	}
	got := paths(entries)
	want := []string{"spec/a", "spec/b"}
	sort.Strings(got)
	sort.Strings(want)
	if !equalSlice(got, want) {
		t.Fatalf("list spec returned %v want %v", got, want)
	}

	all, err := s.ListPrefix("ns", "", 0)
	if err != nil {
		t.Fatalf("list root: %v", err)
	}
	gotAll := paths(all)
	for _, p := range gotAll {
		if p == "secret" || p == "spec/_meta" || p == "_meta" {
			t.Fatalf("system/meta leaked into list: %v", gotAll)
		}
	}
}

func TestResolveFolderMetaDeepestWins(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.FsyncDisabled = true
	mustWrite(t, s, "ns", "a/b/c", `{}`)
	if err := os.WriteFile(filepath.Join(dir, "ns", "a", FolderMetaFile),
		[]byte(`{"allow_schemas":["x"]}`), 0o644); err != nil {
		t.Fatalf("write meta a: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ns", "a", "b", FolderMetaFile),
		[]byte(`{"allow_schemas":["y"]}`), 0o644); err != nil {
		t.Fatalf("write meta a/b: %v", err)
	}
	meta, err := s.ResolveFolderMeta("ns", "a/b/c")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if meta == nil {
		t.Fatalf("expected meta to be found")
	}
	if len(meta.AllowSchemas) != 1 || meta.AllowSchemas[0] != "y" {
		t.Fatalf("expected deepest meta to win, got %v", meta.AllowSchemas)
	}
}

func mustWrite(t *testing.T, s *Store, ns, path, data string) {
	t.Helper()
	if _, err := s.WriteAtomic(ns, path, []byte(data)); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func paths(entries []ListEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Path
	}
	return out
}

func equalSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
