// Package manifest maintains prefix manifests for List acceleration.
//
// References:
//   - arch/adr-010-list-acceleration-prefix-manifest-index.md
//   - spec/spec-002-manifest-and-meta-file-conventions.md
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"jsondb/internal/engine/fsstore"
)

// Version is the schema version embedded in every manifest file.
const Version = 1

// RootKey is the prefix_key used for the empty (root) prefix.
const RootKey = "__root__"

// Item is the per-document summary stored in a manifest.
type Item struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Rev       string `json:"rev"`
	UpdatedAt string `json:"updated_at"`
}

// File is the on-disk JSON shape (spec-002 §매니페스트 포맷).
type File struct {
	Version   int    `json:"version"`
	Namespace string `json:"namespace"`
	Prefix    string `json:"prefix"`
	BuiltAt   string `json:"built_at"`
	Items     []Item `json:"items"`
}

// Store provides per-prefix manifest read/update with atomic writes.
//
// Each (namespace, prefix) pair is serialized via an internal mutex so two
// concurrent updates do not race the read-modify-write loop. Disk writes use
// fsstore's atomic protocol.
type Store struct {
	fs *fsstore.Store

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// New returns a manifest store backed by `fs`.
func New(fs *fsstore.Store) *Store {
	return &Store{fs: fs, locks: map[string]*sync.Mutex{}}
}

// EncodePrefixKey applies the spec-002 reversible encoding:
//
//	"_" -> "_u"
//	"/" -> "_s"
//
// trailing "/" is stripped before encoding; the empty (root) prefix is
// represented as "__root__".
func EncodePrefixKey(prefix string) string {
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return RootKey
	}
	var b strings.Builder
	b.Grow(len(prefix) * 2)
	for i := 0; i < len(prefix); i++ {
		switch prefix[i] {
		case '_':
			b.WriteString("_u")
		case '/':
			b.WriteString("_s")
		default:
			b.WriteByte(prefix[i])
		}
	}
	return b.String()
}

// DecodePrefixKey reverses EncodePrefixKey. Returns the empty string for the
// root key.
func DecodePrefixKey(key string) (string, error) {
	if key == RootKey {
		return "", nil
	}
	var b strings.Builder
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c != '_' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(key) {
			return "", fmt.Errorf("invalid prefix_key %q: trailing '_'", key)
		}
		next := key[i+1]
		switch next {
		case 'u':
			b.WriteByte('_')
		case 's':
			b.WriteByte('/')
		default:
			return "", fmt.Errorf("invalid prefix_key %q: bad escape '_%c'", key, next)
		}
		i++
	}
	return b.String(), nil
}

// Path returns the on-disk manifest file path for the prefix.
// `prefix` is normalized (no trailing "/").
func (s *Store) Path(namespace, prefix string) string {
	return s.fs.SystemPath(namespace, "manifests", EncodePrefixKey(prefix)+".json")
}

// Load reads and parses the manifest. Returns (nil, nil) when the file does
// not exist (manifest is a cache; absence is a normal state).
func (s *Store) Load(namespace, prefix string) (*File, error) {
	data, err := os.ReadFile(s.Path(namespace, prefix))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var file File
	if err := json.Unmarshal(data, &file); err != nil {
		// Treat corrupted manifests as missing per ADR-010 fallback model.
		return nil, nil
	}
	return &file, nil
}

// Save atomically writes the manifest to disk. Items are sorted by path for
// determinism (spec-002 allows builder-defined order).
func (s *Store) Save(namespace, prefix string, items []Item) error {
	sorted := append([]Item(nil), items...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	file := File{
		Version:   Version,
		Namespace: namespace,
		Prefix:    canonicalPrefix(prefix),
		BuiltAt:   time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Items:     sorted,
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return s.fs.WriteAtomicAt(s.Path(namespace, prefix), data)
}

// Upsert applies a single (path, rev, updated_at) item across all prefixes
// that already have a manifest file and that "cover" the supplied path.
//
// Per ADR-010 §3, the implementation only refreshes manifests that already
// exist on disk (on-demand). Missing manifests will be built lazily by the
// first List call that needs them.
func (s *Store) Upsert(namespace string, item Item) error {
	keys, err := s.existingPrefixKeys(namespace)
	if err != nil {
		return err
	}
	for _, key := range keys {
		prefix, err := DecodePrefixKey(key)
		if err != nil {
			continue
		}
		if !pathMatchesPrefix(item.Path, prefix) {
			continue
		}
		if err := s.updateOne(namespace, prefix, func(items []Item) []Item {
			return upsertItems(items, item)
		}); err != nil {
			return err
		}
	}
	return nil
}

// Remove deletes a path from all relevant manifests.
func (s *Store) Remove(namespace, path string) error {
	keys, err := s.existingPrefixKeys(namespace)
	if err != nil {
		return err
	}
	for _, key := range keys {
		prefix, err := DecodePrefixKey(key)
		if err != nil {
			continue
		}
		if !pathMatchesPrefix(path, prefix) {
			continue
		}
		if err := s.updateOne(namespace, prefix, func(items []Item) []Item {
			return removeItems(items, path)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) existingPrefixKeys(namespace string) ([]string, error) {
	dir := s.fs.SystemPath(namespace, "manifests")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		out = append(out, strings.TrimSuffix(name, ".json"))
	}
	return out, nil
}

func (s *Store) updateOne(namespace, prefix string, fn func([]Item) []Item) error {
	mu := s.lockFor(namespace, prefix)
	mu.Lock()
	defer mu.Unlock()
	file, err := s.Load(namespace, prefix)
	if err != nil {
		return err
	}
	var items []Item
	if file != nil {
		items = file.Items
	}
	items = fn(items)
	return s.Save(namespace, prefix, items)
}

func (s *Store) lockFor(namespace, prefix string) *sync.Mutex {
	key := namespace + "\x00" + prefix
	s.mu.Lock()
	defer s.mu.Unlock()
	mu, ok := s.locks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.locks[key] = mu
	}
	return mu
}

func canonicalPrefix(p string) string {
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return ""
	}
	return p + "/"
}

func pathMatchesPrefix(path, prefix string) bool {
	if prefix == "" {
		return true
	}
	if path == prefix {
		return true
	}
	return strings.HasPrefix(path, prefix+"/")
}

func upsertItems(items []Item, item Item) []Item {
	for i, existing := range items {
		if existing.Path == item.Path {
			items[i] = item
			return items
		}
	}
	return append(items, item)
}

func removeItems(items []Item, path string) []Item {
	out := items[:0]
	for _, item := range items {
		if item.Path == path {
			continue
		}
		out = append(out, item)
	}
	return out
}
