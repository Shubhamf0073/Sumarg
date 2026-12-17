package incidents

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

func formFile(t *testing.T, b []byte) huma.FormFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.jpg")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p) //nolint:gosec // test temp file
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return huma.FormFile{File: f, Size: int64(len(b)), IsSet: true, ContentType: "image/jpeg"}
}

func TestReadPhoto(t *testing.T) {
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{1}, 100)...)
	big := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{1}, maxPhotoBytes)...)
	for _, c := range []struct {
		name string
		b    []byte
		ok   bool
	}{
		{"small jpeg", jpeg, true},
		{"exactly 64 KB", big[:maxPhotoBytes], true},
		{"over 64 KB", big, false},
		{"png", []byte("\x89PNG\r\n\x1a\n...."), false},
		{"empty", nil, false},
	} {
		b, err := readPhoto(formFile(t, c.b))
		if c.ok && (err != nil || !bytes.Equal(b, c.b)) {
			t.Errorf("%s: err %v", c.name, err)
		}
		if !c.ok && !errors.Is(err, errPhoto) {
			t.Errorf("%s: err %v, want photo_invalid", c.name, err)
		}
	}
}
