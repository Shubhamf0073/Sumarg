// Package filestore writes photos and documents under FILES_DIR (docs/02 A11): ingest's tap photos and the driver
// app's incident photos. Host Nginx serves them via X-Accel after the API authorises the request.
package filestore

import (
	"os"
	"path/filepath"
)

// WriteDurably writes b to path durably: a temp file in the same directory, fsync, rename. A rewrite of the same path
// (a resend) replaces it whole.
func WriteDurably(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".photo-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) //nolint:errcheck // gone after a successful rename
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	//nolint:gosec // G302: group-readable on purpose — host Nginx (web-server group) serves it via X-Accel
	if err := os.Chmod(tmp, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
