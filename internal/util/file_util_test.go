package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsTopLevel(t *testing.T) {
	for path, want := range map[string]bool{
		"/": true, "/etc": true, "/var/www": false, "/var/www/site": false,
	} {
		if got := isTopLevel(path); got != want {
			t.Errorf("isTopLevel(%q) = %v", path, got)
		}
	}
}

func TestCleanPath(t *testing.T) {
	for _, path := range []string{"", "relative", "../up"} {
		if _, err := cleanPath(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if got, _ := cleanPath("/var/www/../../etc/"); got != "/etc" {
		t.Errorf("got %q", got)
	}
}

func TestCopyPath(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "a")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "f"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", filepath.Join(source, "link")); err != nil {
		t.Fatal(err)
	}
	if copyPath(source, filepath.Join(source, "a")) == nil {
		t.Error("copied a directory into itself")
	}
	if copyPath(filepath.Join(dir, "missing"), filepath.Join(dir, "b")) == nil {
		t.Error("copied a missing file")
	}
	if err := copyPath(source, filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(filepath.Join(dir, "b", "link")); got != "f" {
		t.Errorf("symlink copied as %q", got)
	}
}
