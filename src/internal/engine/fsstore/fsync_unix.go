//go:build unix

package fsstore

import "os"

// fsyncDir opens the directory and calls Sync to persist the rename in the
// directory's metadata. On Unix, an O_RDONLY open is sufficient for fsync.
func fsyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return err
	}
	return nil
}
