//go:build !unix

package fsstore

// fsyncDir is a no-op on non-Unix platforms. Most file systems persist
// directory entries on rename without an explicit dir-fsync.
func fsyncDir(dir string) error { return nil }
