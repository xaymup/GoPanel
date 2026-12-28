package util

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// maxEditableSize keeps the editor from loading huge files into the browser.
const maxEditableSize = 5 << 20

type FileDetail struct {
	Name        string `json:"name"`
	Size        string `json:"size"`
	Type        string `json:"type"`
	Modified    string `json:"modified"`
	Owner       string `json:"owner"`
	Permissions string `json:"permissions"`
}

type FileRequest struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

type FileUpdateRequest struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

func FileExists(path string) bool {
	_, err := os.Stat(path)
	return !os.IsNotExist(err)
}

// cleanPath validates a path sent by the browser.
func cleanPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%q is not an absolute path", path)
	}
	return filepath.Clean(path), nil
}

// isTopLevel reports whether a clean path is / or directly below it, like /etc.
func isTopLevel(path string) bool {
	return filepath.Dir(path) == "/"
}

// isInside reports whether path is dir or something below it.
func isInside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func detectMimeType(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	buffer := make([]byte, 512)
	n, err := io.ReadFull(file, buffer)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	return http.DetectContentType(buffer[:n]), nil
}

// describeType returns "directory", a MIME type, or "special" for sockets,
// pipes and devices, where merely opening one could block.
func describeType(path string) string {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return "unknown"
	case info.IsDir():
		return "directory"
	case !info.Mode().IsRegular():
		return "special"
	}
	mimeType, err := detectMimeType(path)
	if err != nil {
		log.Println("Error detecting MIME type:", err)
		return "unknown"
	}
	return mimeType
}

func ListFiles(w http.ResponseWriter, r *http.Request) {
	// Parse the "path" query parameter
	queryPath := r.URL.Query().Get("path")
	if queryPath == "" {
		http.Error(w, "Path query parameter is required", http.StatusBadRequest)
		return
	}

	// Get the absolute path
	absPath, err := filepath.Abs(queryPath)
	if err != nil {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	// Open the directory
	dir, err := os.Open(absPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Unable to open directory: %v", err), http.StatusInternalServerError)
		return
	}
	defer dir.Close()

	// Read the directory contents
	fileInfos, err := dir.Readdir(-1)
	if err != nil {
		http.Error(w, fmt.Sprintf("Unable to read directory: %v", err), http.StatusInternalServerError)
		return
	}

	files := []FileDetail{}

	for _, fileInfo := range fileInfos {
		filePath := filepath.Join(absPath, fileInfo.Name())

		// Get the file owner
		stat := fileInfo.Sys().(*syscall.Stat_t)
		uid := stat.Uid
		fileOwner, err := user.LookupId(fmt.Sprint(uid))
		if err != nil {
			fileOwner = &user.User{Username: "unknown"}
		}

		// Get file permissions
		permissions := fileInfo.Mode().Perm()

		// Append file or directory details to the list
		files = append(files, FileDetail{
			Name:        fileInfo.Name(),
			Size:        formatSize(fileInfo.Size()),
			Type:        describeType(filePath),
			Modified:    fileInfo.ModTime().Format(time.Stamp),
			Owner:       fileOwner.Username,
			Permissions: fmt.Sprintf("%#o", permissions),
		})
	}

	// Directories first, then by name
	slices.SortFunc(files, func(a, b FileDetail) int {
		if (a.Type == "directory") != (b.Type == "directory") {
			if a.Type == "directory" {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	writeJSON(w, files)
}

func formatSize(bytes int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
		TB = GB * 1024
	)

	switch {
	case bytes >= TB:
		return fmt.Sprintf("%.2f TB", float64(bytes)/TB)
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/GB)
	case bytes >= MB:
		return fmt.Sprintf("%.2f MB", float64(bytes)/MB)
	case bytes >= KB:
		return fmt.Sprintf("%.2f KB", float64(bytes)/KB)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func UploadFile(w http.ResponseWriter, r *http.Request) {
	// Restricting the request method to POST
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Get the path parameter from the query string
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "Path parameter is missing", http.StatusBadRequest)
		return
	}

	// Create the destination directory if it doesn't exist
	if err := os.MkdirAll(path, 0755); err != nil {
		http.Error(w, "Could not create directory", http.StatusInternalServerError)
		return
	}

	// Create a multipart reader to handle file uploads without memory limits
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Could not create multipart reader", http.StatusBadRequest)
		return
	}

	// Iterate over each part of the multipart request
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break // No more parts
		}
		if err != nil {
			http.Error(w, "Error reading file part", http.StatusInternalServerError)
			return
		}

		// Skip form fields, process only the file part
		if part.FileName() == "" {
			continue
		}

		// Create destination file in the specified path
		filePath := filepath.Join(path, part.FileName())
		dst, err := os.Create(filePath)
		if err != nil {
			http.Error(w, "Could not save file", http.StatusInternalServerError)
			return
		}

		// Copy the uploaded file data to the destination file
		_, err = io.Copy(dst, part)
		if closeErr := dst.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			http.Error(w, "Could not copy file", http.StatusInternalServerError)
			return
		}

		fmt.Fprintf(w, "File uploaded successfully: %s\n", filePath)
	}
}

func RenameFile(w http.ResponseWriter, r *http.Request) {
	// Ensure the method is POST
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	// Parse the incoming request body
	var req FileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request payload", http.StatusBadRequest)
		return
	}

	// Check if both paths are provided
	if req.Source == "" || req.Destination == "" {
		http.Error(w, "Both oldPath and newPath must be provided", http.StatusBadRequest)
		return
	}

	newFullPath := filepath.Clean(req.Destination)
	if newFullPath == filepath.Clean(req.Source) {
		return
	}
	newFullPath = generateFileName(newFullPath)

	// Rename the file
	err := os.Rename(req.Source, newFullPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error renaming file: %v", err), http.StatusInternalServerError)
		return
	}

	// Respond with success
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(fmt.Sprintf("File renamed from %s to %s", req.Source, newFullPath)))
}

func CopyFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	// Parse the request body
	var req FileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request payload", http.StatusBadRequest)
		return
	}

	if req.Source == "" || req.Destination == "" {
		http.Error(w, "Both source and destination paths are required", http.StatusBadRequest)
		return
	}

	if err := copyPath(req.Source, generateFileName(filepath.Clean(req.Destination))); err != nil {
		http.Error(w, fmt.Sprintf("Error copying file: %v", err), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte(fmt.Sprintf("File copied from %s to %s", req.Source, req.Destination)))
}

// copyPath copies a file, symlink or directory tree to a destination that
// doesn't exist yet, keeping permissions.
func copyPath(source, destination string) error {
	source = filepath.Clean(source)
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() && isInside(destination, source) {
		return errors.New("can't copy a directory into itself")
	}

	return filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}

		switch {
		case info.IsDir():
			return os.Mkdir(target, info.Mode().Perm()|0700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		default:
			return fmt.Errorf("%s is not a regular file", path)
		}
	})
}

func copyFile(source, destination string, perm fs.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeNewFile(destination, in, os.O_EXCL, perm)
}

func writeNewFile(path string, content io.Reader, flag int, perm fs.FileMode) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|flag, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, content)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

func generateFileName(destination string) string {
	// Check if the file exists
	if _, err := os.Lstat(destination); os.IsNotExist(err) {
		// File does not exist, return the original destination
		return destination
	}

	// Split the file name and extension
	dir := filepath.Dir(destination)
	ext := filepath.Ext(destination)
	baseName := strings.TrimSuffix(filepath.Base(destination), ext)

	// Try adding (1), (2), etc. until a non-existing file is found
	for i := 1; ; i++ {
		newFileName := fmt.Sprintf("%s(%d)%s", baseName, i, ext)
		newFilePath := filepath.Join(dir, newFileName)

		if _, err := os.Lstat(newFilePath); os.IsNotExist(err) {
			// If the file does not exist, return the new file name
			return newFilePath
		}
	}
}

func DownloadFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	// Get the file path from the query parameters
	filePath := r.URL.Query().Get("file")
	if filePath == "" {
		http.Error(w, "File path is required", http.StatusBadRequest)
		return
	}

	// Check if the file exists
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}

	// Serve the file as a downloadable attachment
	fileName := filepath.Base(filePath)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fileName}))
	http.ServeFile(w, r, filePath)
}

func DeleteFile(w http.ResponseWriter, r *http.Request) {
	// Only allow DELETE requests
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	// Get the file path from the query parameters
	filePath, err := cleanPath(r.URL.Query().Get("file"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if isTopLevel(filePath) {
		http.Error(w, "Refusing to delete a top-level path", http.StatusForbidden)
		return
	}

	// Try to remove the file
	err = os.RemoveAll(filePath)
	if err != nil {
		// If an error occurred, send an appropriate response
		if os.IsNotExist(err) {
			http.Error(w, "File not found", http.StatusNotFound)
		} else {
			http.Error(w, "Failed to delete file", http.StatusInternalServerError)
		}
		return
	}

	// Send a success message
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "File deleted successfully: %s", filePath)
}

func CompressFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	path, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if path == "/" {
		http.Error(w, "Refusing to compress the whole file system", http.StatusForbidden)
		return
	}

	zipPath := generateFileName(path + ".zip")
	if err := compress(path, zipPath); err != nil {
		os.Remove(zipPath)
		http.Error(w, fmt.Sprintf("Failed to compress: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, "Successfully compressed to: %s", zipPath)
}

func compress(source, zipPath string) error {
	out, err := os.OpenFile(zipPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	archive := zip.NewWriter(out)

	err = filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			log.Println("Not adding special file to archive:", path)
			return nil
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		if header.Name, err = filepath.Rel(filepath.Dir(source), path); err != nil {
			return err
		}
		if info.IsDir() {
			header.Name += "/"
			_, err := archive.CreateHeader(header)
			return err
		}
		header.Method = zip.Deflate
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(entry, in)
		return err
	})
	if err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return out.Close()
}

func ExtractFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	zipPath, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// A new directory next to the archive, so nothing gets overwritten
	dir := generateFileName(strings.TrimSuffix(zipPath, filepath.Ext(zipPath)))
	if err := extract(zipPath, dir); err != nil {
		http.Error(w, fmt.Sprintf("Failed to extract: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, "Successfully extracted ZIP file to: %s", dir)
}

func extract(zipPath, dir string) error {
	archive, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer archive.Close()

	// Names like ../../etc/cron.d/x would escape dir. Check them all up front,
	// so that a bad archive leaves nothing behind.
	for _, f := range archive.File {
		if !filepath.IsLocal(f.Name) {
			return fmt.Errorf("the archive contains an unsafe path: %q", f.Name)
		}
		if !f.Mode().IsDir() && !f.Mode().IsRegular() {
			return fmt.Errorf("the archive contains a link or special file: %q", f.Name)
		}
	}

	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	for _, f := range archive.File {
		target := filepath.Join(dir, f.Name)
		if f.Mode().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := extractEntry(f, target); err != nil {
			return err
		}
	}
	return nil
}

func extractEntry(f *zip.File, target string) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	perm := f.Mode().Perm()
	if perm == 0 {
		perm = 0644 // made by a tool that doesn't record permissions
	}
	return writeNewFile(target, in, os.O_TRUNC, perm)
}

// getFileContents reads and returns the contents of a file
func GetFile(w http.ResponseWriter, r *http.Request) {
	// Query parameter to get the file path
	filePath := r.URL.Query().Get("path")

	// Validate file path input
	if filePath == "" {
		http.Error(w, "File path is missing", http.StatusBadRequest)
		return
	}

	info, err := os.Stat(filePath)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	if !info.Mode().IsRegular() {
		http.Error(w, "Only regular files can be edited", http.StatusBadRequest)
		return
	}
	if info.Size() > maxEditableSize {
		http.Error(w, "File is too large to edit here, download it instead", http.StatusRequestEntityTooLarge)
		return
	}

	// Read the file contents
	data, err := os.ReadFile(filePath)
	if err != nil {
		http.Error(w, "Error reading file", http.StatusInternalServerError)
		return
	}

	// Send the file contents as the HTTP response
	w.Header().Set("Content-Type", "text/plain")
	w.Write(data)
}

func UpdateFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	var request FileUpdateRequest
	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	if request.FilePath == "" {
		http.Error(w, "File path cannot be empty", http.StatusBadRequest)
		return
	}

	err = os.WriteFile(request.FilePath, []byte(request.Content), 0644)
	if err != nil {
		http.Error(w, "Failed to write file", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("File updated successfully"))
}

type RequestPayload struct {
	Path string `json:"path"`
}

// webRoots are the directories under which websites conventionally live.
var webRoots = []string{"/var/www", "/srv"}

// checkWebPath makes sure path belongs to a website. Handing anything else to
// www-data, or dropping its execute bits, can break the whole server.
func checkWebPath(path string) (string, error) {
	path, err := cleanPath(path)
	if err != nil {
		return "", err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", err
	}
	for _, root := range webRoots {
		if path != root && isInside(path, root) {
			return path, nil
		}
	}
	nginxMu.Lock()
	files, err := readSites()
	nginxMu.Unlock()
	if err != nil {
		log.Println("Could not read the nginx sites:", err)
	}
	for _, f := range files {
		root, err := filepath.EvalSymlinks(f.site.Path)
		// At least two levels deep, in case a site is served from /home or /etc
		if err == nil && strings.Count(root, "/") >= 2 && isInside(path, root) {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s is not part of a website; open a site's directory first", path)
}

// FixPermissions gives a website to www-data with 755/644 permissions
func FixPermissions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	var payload RequestPayload
	err := json.NewDecoder(r.Body).Decode(&payload)
	if err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	path, err := checkWebPath(payload.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	// Perform the operations
	commands := []struct {
		cmd  string
		args []string
	}{
		{"chown", []string{"-hR", "www-data:www-data", path}},
		{"find", []string{path, "-type", "d", "-exec", "chmod", "755", "{}", "+"}},
		{"find", []string{path, "-type", "f", "-exec", "chmod", "644", "{}", "+"}},
	}

	for _, c := range commands {
		if err := run(c.cmd, c.args...); err != nil {
			http.Error(w, fmt.Sprintf("Command failed: %v", err), http.StatusInternalServerError)
			return
		}
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("File operations completed successfully"))
}
