// Package fsstore maps (namespace, path) to files and performs atomic writes.
//
// Layout (per arch/adr-005-storage-layout-filesystem.md):
//
//	<root>/<namespace>/<path>.json    user document
//	<root>/<namespace>/__jsondb__/    system area (manifests, tmp, blobs)
//
// Write protocol (per arch/adr-009-atomic-document-writes-and-transactions.md):
//   - Stage a temporary file under `__jsondb__/tmp/` (spec-002) with a unique suffix.
//   - fsync(tmp) -> rename(tmp, final) -> fsync(parent dir of final).
//
// fsstore deals only in opaque bytes. JSON parsing/validation happens in the
// engine facade.
package fsstore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SystemDir is the per-namespace reserved directory.
const SystemDir = "__jsondb__"

// FileExt is the on-disk extension for user documents.
const FileExt = ".json"

// FolderMetaFile is the per-directory meta file (spec-002).
const FolderMetaFile = "_meta.json"

// Fingerprint captures the cheap stat-based identity used for cache invalidation
// per arch/adr-007-cache-policy-raw-and-parsed.md.
type Fingerprint struct {
	MtimeNS int64
	Size    int64
}

// IsZero reports whether the fingerprint is the zero value.
func (f Fingerprint) IsZero() bool { return f.MtimeNS == 0 && f.Size == 0 }

// Equals compares two fingerprints by both fields.
func (f Fingerprint) Equals(o Fingerprint) bool {
	return f.MtimeNS == o.MtimeNS && f.Size == o.Size
}

// ListEntry is a single result returned by ListPrefix when the manifest is not
// available or trusted.
type ListEntry struct {
	Path        string
	Fingerprint Fingerprint
}

// ErrNotFound is returned by Read/Stat when the document file is absent.
var ErrNotFound = errors.New("fsstore: document not found")

// Store is the filesystem backend. Concurrency is the caller's responsibility
// (engine via keylock).
type Store struct {
	Root string
	// FsyncDisabled, when true, skips fsync() calls. Tests/CI may opt-out for
	// speed; production must keep it enabled.
	FsyncDisabled bool
}

// New returns a Store rooted at `root`.
func New(root string) *Store { return &Store{Root: root} }

// DocPath returns the on-disk path for (namespace, path). It does NOT validate
// `path`; callers should pre-normalize via doc.NormalizePath.
func (s *Store) DocPath(namespace, path string) string {
	return filepath.Join(s.Root, namespace, filepath.FromSlash(path)+FileExt)
}

// SystemPath returns "<root>/<namespace>/__jsondb__/<sub...>".
func (s *Store) SystemPath(namespace string, sub ...string) string {
	parts := append([]string{s.Root, namespace, SystemDir}, sub...)
	return filepath.Join(parts...)
}

// MetaPath returns the folder meta file path for the given prefix.
// `prefix` must be a normalized prefix (no trailing "/").
func (s *Store) MetaPath(namespace, prefix string) string {
	dir := filepath.Join(s.Root, namespace)
	if prefix != "" {
		dir = filepath.Join(dir, filepath.FromSlash(prefix))
	}
	return filepath.Join(dir, FolderMetaFile)
}

// Stat returns the fingerprint of a document file.
func (s *Store) Stat(namespace, path string) (Fingerprint, error) {
	info, err := os.Stat(s.DocPath(namespace, path))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Fingerprint{}, ErrNotFound
		}
		return Fingerprint{}, err
	}
	return statToFingerprint(info), nil
}

// Read returns the raw document bytes plus the fingerprint of the on-disk file
// after the read completes.
func (s *Store) Read(namespace, path string) ([]byte, Fingerprint, error) {
	full := s.DocPath(namespace, path)
	data, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, Fingerprint{}, ErrNotFound
		}
		return nil, Fingerprint{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, Fingerprint{}, err
	}
	return data, statToFingerprint(info), nil
}

// Exists reports whether the document file exists.
func (s *Store) Exists(namespace, path string) (bool, error) {
	_, err := os.Stat(s.DocPath(namespace, path))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// WriteAtomic writes `data` to (namespace, path) using the standard
// write-temp -> fsync -> rename -> fsync(dir) protocol.
func (s *Store) WriteAtomic(namespace, path string, data []byte) (Fingerprint, error) {
	final := s.DocPath(namespace, path)
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return Fingerprint{}, err
	}
	tmpDir := s.SystemPath(namespace, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return Fingerprint{}, err
	}
	tmp, err := s.writeTemp(tmpDir, filepath.Base(final), data)
	if err != nil {
		return Fingerprint{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return Fingerprint{}, err
	}
	if !s.FsyncDisabled {
		if err := fsyncDir(filepath.Dir(final)); err != nil {
			return Fingerprint{}, err
		}
	}
	info, err := os.Stat(final)
	if err != nil {
		return Fingerprint{}, err
	}
	return statToFingerprint(info), nil
}

// WriteAtomicAt writes `data` to an arbitrary absolute path using the same
// atomic protocol. Used for non-document files (e.g. manifests).
func (s *Store) WriteAtomicAt(absPath string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return err
	}
	ns, err := s.namespaceLeadingSegment(absPath)
	if err != nil {
		return err
	}
	tmpDir := s.SystemPath(ns, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	tmp, err := s.writeTemp(tmpDir, filepath.Base(absPath), data)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, absPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if !s.FsyncDisabled {
		if err := fsyncDir(filepath.Dir(absPath)); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a document file. Returns ErrNotFound when the file is absent.
func (s *Store) Delete(namespace, path string) error {
	final := s.DocPath(namespace, path)
	err := os.Remove(final)
	if err == nil {
		if !s.FsyncDisabled {
			_ = fsyncDir(filepath.Dir(final))
		}
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

func (s *Store) writeTemp(dir, baseName string, data []byte) (string, error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	tmp := filepath.Join(dir, fmt.Sprintf("%s.tmp.%d.%s", baseName, os.Getpid(), hex.EncodeToString(rnd[:])))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if !s.FsyncDisabled {
		if err := f.Sync(); err != nil {
			f.Close()
			_ = os.Remove(tmp)
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// namespaceLeadingSegment returns the namespace (first path segment under Root)
// for any absolute stored path rooted at `<root>/<namespace>/...`.
func (s *Store) namespaceLeadingSegment(absPath string) (string, error) {
	ap, err := filepath.Abs(filepath.Clean(absPath))
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(filepath.Clean(s.Root))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, ap)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	if rel == "." {
		return "", fmt.Errorf("cannot infer namespace for %s", absPath)
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	if strings.HasPrefix(first, "..") {
		return "", fmt.Errorf("path %q escapes storage root", absPath)
	}
	if first == "" {
		return "", fmt.Errorf("cannot infer namespace for %s", absPath)
	}
	return first, nil
}

// ListPrefix walks the user tree under "<root>/<namespace>/<prefix>" and
// returns every *.json document file (excluding _meta.json and the system
// area). Order is sorted by path for determinism (spec-001 says undefined,
// but determinism is friendlier in tests/logs).
//
// `prefix` must be a normalized prefix (no trailing/leading "/").
// `limit` <= 0 means "no limit".
func (s *Store) ListPrefix(namespace, prefix string, limit int) ([]ListEntry, error) {
	nsRoot := filepath.Join(s.Root, namespace)
	startDir := nsRoot
	if prefix != "" {
		startDir = filepath.Join(nsRoot, filepath.FromSlash(prefix))
	}
	info, err := os.Stat(startDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}

	var entries []ListEntry
	err = filepath.WalkDir(startDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == SystemDir {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if name == FolderMetaFile {
			return nil
		}
		if !strings.HasSuffix(name, FileExt) {
			return nil
		}
		rel, err := filepath.Rel(nsRoot, path)
		if err != nil {
			return err
		}
		logical := strings.TrimSuffix(filepath.ToSlash(rel), FileExt)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, ListEntry{
			Path:        logical,
			Fingerprint: statToFingerprint(fi),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

// EnsureNamespace creates the namespace directory if missing.
func (s *Store) EnsureNamespace(namespace string) error {
	return os.MkdirAll(filepath.Join(s.Root, namespace), 0o755)
}

// FolderMeta is the parsed _meta.json (spec-002).
type FolderMeta struct {
	AllowSchemas []string       `json:"allow_schemas,omitempty"`
	IndexHints   map[string]any `json:"index_hints,omitempty"`
	Raw          map[string]any `json:"-"`
}

// ResolveFolderMeta walks parents of `path` and returns the deepest existing
// _meta.json. Returns (nil, nil) when no meta applies.
//
// `path` is a normalized document path; the search includes namespace root
// (`""` prefix) up to the deepest directory containing the document.
func (s *Store) ResolveFolderMeta(namespace, path string) (*FolderMeta, error) {
	dirs := metaSearchDirs(path)
	for _, dir := range dirs {
		full := s.MetaPath(namespace, dir)
		data, err := os.ReadFile(full)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		raw := map[string]any{}
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("invalid %s: %w", full, err)
		}
		meta := &FolderMeta{Raw: raw}
		if v, ok := raw["allow_schemas"].([]any); ok {
			for _, item := range v {
				if s, ok := item.(string); ok {
					meta.AllowSchemas = append(meta.AllowSchemas, s)
				}
			}
		}
		if v, ok := raw["index_hints"].(map[string]any); ok {
			meta.IndexHints = v
		}
		return meta, nil
	}
	return nil, nil
}

// metaSearchDirs returns the parent directory list for `path`, deepest first.
// Example: "a/b/c" -> ["a/b", "a", ""].
func metaSearchDirs(path string) []string {
	parts := strings.Split(path, "/")
	dirs := make([]string, 0, len(parts))
	for i := len(parts) - 1; i >= 1; i-- {
		dirs = append(dirs, strings.Join(parts[:i], "/"))
	}
	dirs = append(dirs, "")
	return dirs
}

func statToFingerprint(info fs.FileInfo) Fingerprint {
	return Fingerprint{
		MtimeNS: info.ModTime().UnixNano(),
		Size:    info.Size(),
	}
}
