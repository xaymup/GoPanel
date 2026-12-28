package util

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// logPatterns are the only files the log viewer can read.
var logPatterns = []string{
	"/var/log/nginx/*.log",
	"/var/log/php*-fpm.log",
	"/var/log/mysql/*.log",
	"/var/log/mysql/*.err",
	"/var/log/cron.log",
	"/var/log/syslog",
}

const (
	maxLogLines = 2000
	// maxLogBytes bounds how much of a log is read, however long its lines are.
	maxLogBytes = 1 << 20
)

type LogFile struct {
	Path     string `json:"path"`
	Size     string `json:"size"`
	Modified string `json:"modified"`
}

func findLogs() []LogFile {
	logs := []LogFile{}
	for _, pattern := range logPatterns {
		paths, _ := filepath.Glob(pattern)
		for _, path := range paths {
			// Lstat: a link in a log directory could point anywhere
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			logs = append(logs, LogFile{path, formatSize(info.Size()), info.ModTime().Format(time.Stamp)})
		}
	}
	return logs
}

// tail returns up to n lines from the end of a file, oldest first.
func tail(path string, n int) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	start := max(info.Size()-maxLogBytes, 0)
	// Bounded, because the log may grow while it is being read
	data, err := io.ReadAll(io.NewSectionReader(file, start, maxLogBytes))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(string(data), "\n")
	if start > 0 {
		// Reading began mid-line, so drop the partial one
		if _, rest, found := strings.Cut(text, "\n"); found {
			text = rest
		}
	}
	if text == "" {
		return []string{}, nil
	}
	lines := strings.Split(text, "\n")
	return lines[max(len(lines)-n, 0):], nil
}

func ListLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, findLogs())
}

func ReadLog(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if !slices.ContainsFunc(findLogs(), func(l LogFile) bool { return l.Path == path }) {
		http.Error(w, "Log not found", http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || n < 1 || n > maxLogLines {
		http.Error(w, fmt.Sprintf("lines must be between 1 and %d", maxLogLines), http.StatusBadRequest)
		return
	}
	lines, err := tail(path, n)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, lines)
}
