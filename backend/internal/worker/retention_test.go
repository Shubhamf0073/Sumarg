package worker

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPartitionKeepDays(t *testing.T) {
	cases := []struct {
		name    string
		schools []RetentionSchool
		want    int
	}{
		{"no schools: the default", nil, 30},
		{"the longest retention wins", []RetentionSchool{{PositionDays: 7}, {PositionDays: 90}, {PositionDays: 30}}, 90},
		{"all short", []RetentionSchool{{PositionDays: 7}, {PositionDays: 10}}, 10},
		{"never under the floor", []RetentionSchool{{PositionDays: 3}}, 7},
	}
	for _, c := range cases {
		if got := PartitionKeepDays(c.schools); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestRetentionCutoff(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if got := RetentionCutoff(now, 7); !got.Equal(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("cutoff = %s", got)
	}
}

func TestRemoveFile(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep.jpg")
	key := "101/boarding_photo/2026-11-01/a.jpg"
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(key)), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, key), outside} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := removeFile(root, key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, key)); !os.IsNotExist(err) {
		t.Fatal("file not removed")
	}
	if err := removeFile(root, key); err != nil {
		t.Fatalf("already gone: %v", err)
	}
	rel, _ := filepath.Rel(dir, outside)
	for _, bad := range []string{filepath.ToSlash(rel), outside, "../x.jpg"} {
		if err := removeFile(root, bad); err == nil {
			t.Errorf("key %q outside the files directory accepted", bad)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("a file outside the files directory was removed")
	}
	if err := removeFile(nil, key); err != nil {
		t.Fatalf("no files directory: %v", err)
	}
}

func TestOpenFiles(t *testing.T) {
	if _, err := (Retention{}).openFiles(); err == nil {
		t.Fatal("empty FILES_DIR accepted")
	}
	root, err := Retention{FilesDir: filepath.Join(t.TempDir(), "missing")}.openFiles()
	if root != nil || err != nil {
		t.Fatalf("missing directory: %v %v", root, err)
	}
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Retention{FilesDir: f}).openFiles(); err == nil {
		t.Fatal("a file as FILES_DIR accepted")
	}
}

func TestCutoffs(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	rows, latest := Cutoffs([]RetentionSchool{{TenantID: 1, PositionDays: 30, PhotoDays: 3},
		{TenantID: 2, PositionDays: 7, PhotoDays: 30}}, now)
	if len(rows) != 2 || rows[0].TenantID != 1 || !rows[0].Cutoff.Equal(now.AddDate(0, 0, -30)) ||
		!rows[0].PhotoCutoff.Equal(now.AddDate(0, 0, -3)) || !rows[1].Cutoff.Equal(now.AddDate(0, 0, -7)) {
		t.Fatalf("rows = %+v", rows)
	}
	if !latest.Equal(now.AddDate(0, 0, -7)) {
		t.Fatalf("latest = %s, want the shortest retention's cutoff", latest)
	}
}
