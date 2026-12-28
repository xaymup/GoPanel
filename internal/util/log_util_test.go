package util

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readLog(path, lines string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	query := url.Values{"path": {path}, "lines": {lines}}
	ReadLog(rec, httptest.NewRequest("GET", "/?"+query.Encode(), nil))
	return rec
}

func TestReadLog(t *testing.T) {
	old := logPatterns
	t.Cleanup(func() { logPatterns = old })
	dir := t.TempDir()
	logPatterns = []string{filepath.Join(dir, "*.log")}

	access := filepath.Join(dir, "access.log")
	write(t, access, "one\ntwo\nthree\n")
	private := filepath.Join(dir, "private.txt")
	write(t, private, "secret")
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}

	rec := readLog(access, "2")
	var lines []string
	if err := json.Unmarshal(rec.Body.Bytes(), &lines); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lines, []string{"two", "three"}) {
		t.Errorf("got %q", lines)
	}

	for _, path := range []string{"", private, link, dir + "/x.log/../private.txt"} {
		if rec := readLog(path, "10"); rec.Code != http.StatusNotFound {
			t.Errorf("%q: status %d", path, rec.Code)
		}
	}
	for _, n := range []string{"", "0", "-1", "2001", "x"} {
		if rec := readLog(access, n); rec.Code != http.StatusBadRequest {
			t.Errorf("lines=%q: status %d", n, rec.Code)
		}
	}
}

func TestTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	write(t, path, "")
	if lines, err := tail(path, 5); err != nil || len(lines) != 0 {
		t.Errorf("empty file: %q, %v", lines, err)
	}

	// Larger than maxLogBytes: only whole lines from the end come back
	line := strings.Repeat("x", 999)
	write(t, path, strings.Repeat(line+"\n", 1500)+"last\n")
	lines, err := tail(path, maxLogLines)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) < 1000 || len(lines) >= 1500 || lines[0] != line || lines[len(lines)-1] != "last" {
		t.Errorf("got %d lines", len(lines))
	}
}
