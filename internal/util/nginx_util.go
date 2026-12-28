package util

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var (
	nginxDir   = "/etc/nginx/sites-enabled"
	gopanelDir = "/etc/nginx/gopanel"
	phpSockets = "/run/php/php*-fpm.sock"

	// Variables so that tests can run without nginx.
	testNginx   = func() error { return run("nginx", "-t") }
	reloadNginx = func() error {
		if err := run("systemctl", "reload-or-restart", "nginx"); err != nil {
			log.Println("systemctl could not reload nginx, signalling it directly:", err)
			return run("nginx", "-s", "reload")
		}
		return nil
	}

	nginxMu sync.Mutex
)

const (
	managedMarker = "# Managed by GoPanel"

	// Sites written by earlier versions include this file. Nothing created it,
	// which stopped nginx from starting, so applying any change repoints them.
	legacyInclude = "include /etc/nginx/conf.d/redirects.conf;"
)

var (
	siteNamePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .-]*$`)
	domainPattern     = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	sitePathPattern   = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]+$`)
	phpVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	phpSocketPattern  = regexp.MustCompile(`php([0-9]+\.[0-9]+)-fpm\.sock`)

	// The lines of a site that can be changed without regenerating it.
	rootLine = regexp.MustCompile(`(?m)^([ \t]*root[ \t]+)([^;\n]+)(;)`)
	phpLine  = regexp.MustCompile(`(?m)^([ \t]*fastcgi_pass[ \t]+unix:[^;\s]*/php)([0-9]+\.[0-9]+)(-fpm\.sock;)`)
)

type NginxSite struct {
	SiteName   string   `json:"site_name"`
	Domains    []string `json:"domains"`
	Path       string   `json:"path"`
	PHPVersion string   `json:"php_version"`

	// Managed is false for configs written or extended by hand (or by certbot).
	// Regenerating those would lose what was added, so the panel won't.
	Managed bool `json:"managed"`
	// HTTPS is true for the panel's own sites after certbot extended them. Their
	// root directory and PHP version can still be changed, in place.
	HTTPS bool `json:"https"`
	// Redirects reports whether the site loads the panel's redirects.
	Redirects bool `json:"redirects"`
}

func (s NginxSite) sameSettings(o NginxSite) bool {
	return s.SiteName == o.SiteName && s.Path == o.Path &&
		s.PHPVersion == o.PHPVersion && slices.Equal(s.Domains, o.Domains)
}

func (s NginxSite) validate() error {
	if !siteNamePattern.MatchString(s.SiteName) {
		return fmt.Errorf("site name %q may only contain letters, digits, spaces, dots and dashes", s.SiteName)
	}
	if len(s.Domains) == 0 {
		return fmt.Errorf("%s: add at least one domain", s.SiteName)
	}
	for _, d := range s.Domains {
		if !domainPattern.MatchString(d) {
			return fmt.Errorf("%s: %q is not a valid domain", s.SiteName, d)
		}
	}
	if !sitePathPattern.MatchString(s.Path) || filepath.Clean(s.Path) == "/" {
		return fmt.Errorf("%s: root directory %q must be an absolute path without spaces or special characters", s.SiteName, s.Path)
	}
	if !phpVersionPattern.MatchString(s.PHPVersion) {
		return fmt.Errorf("%s: choose a PHP version", s.SiteName)
	}
	return nil
}

func redirectsInclude() string {
	return "include " + filepath.Join(gopanelDir, "redirects.conf") + ";"
}

func parseSiteConfig(name, content string) NginxSite {
	site := NginxSite{SiteName: strings.ReplaceAll(name, "_", " "), Domains: []string{}}
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, _, _ := strings.Cut(strings.Join(fields[1:], " "), ";")
		switch fields[0] {
		case "server_name":
			// Certbot adds a second server block repeating the same names.
			for _, d := range strings.Fields(value) {
				if !slices.Contains(site.Domains, d) {
					site.Domains = append(site.Domains, d)
				}
			}
		case "root":
			site.Path = value
		case "fastcgi_pass":
			if m := phpSocketPattern.FindStringSubmatch(value); m != nil {
				site.PHPVersion = m[1]
			}
		}
	}

	site.Redirects = strings.Contains(content, redirectsInclude()) || strings.Contains(content, legacyInclude)
	ours := strings.HasPrefix(content, managedMarker) || strings.Contains(content, legacyInclude)
	site.HTTPS = ours && strings.Contains(content, "ssl_certificate")
	site.Managed = ours && !site.HTTPS
	return site
}

type siteFile struct {
	path    string
	content string
	site    NginxSite
}

func readSites() ([]siteFile, error) {
	entries, err := os.ReadDir(nginxDir)
	if err != nil {
		return nil, err
	}
	var files []siteFile
	for _, entry := range entries {
		path := filepath.Join(nginxDir, entry.Name())
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		files = append(files, siteFile{path, string(data), parseSiteConfig(entry.Name(), string(data))})
	}
	return files, nil
}

func ListSites(w http.ResponseWriter, r *http.Request) {
	nginxMu.Lock()
	files, err := readSites()
	nginxMu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sites := []NginxSite{}
	for _, f := range files {
		sites = append(sites, f.site)
	}
	writeJSON(w, sites)
}

// ListPHPVersions lists the PHP versions with a running FPM service.
func ListPHPVersions(w http.ResponseWriter, r *http.Request) {
	versions := []string{}
	sockets, _ := filepath.Glob(phpSockets)
	for _, s := range sockets {
		if m := phpSocketPattern.FindStringSubmatch(s); m != nil {
			versions = append(versions, m[1])
		}
	}
	writeJSON(w, versions)
}

func renderSite(site NginxSite) string {
	fileName := strings.ReplaceAll(site.SiteName, " ", "_")
	return strings.NewReplacer(
		"{{marker}}", managedMarker,
		"{{domains}}", strings.Join(site.Domains, " "),
		"{{redirects}}", redirectsInclude(),
		"{{root}}", site.Path,
		"{{name}}", fileName,
		"{{php}}", site.PHPVersion,
	).Replace(`{{marker}}
server {
    listen 80;
    server_name {{domains}};

    {{redirects}}

    root {{root}};
    index index.php index.html index.htm;

    # Log files
    access_log /var/log/nginx/{{name}}_access.log;
    error_log /var/log/nginx/{{name}}_error.log;

    # Handle requests for static files
    location / {
        try_files $uri $uri/ /index.php?$args;
    }

    # Handle PHP files
    location ~ \.php$ {
        include snippets/fastcgi-php.conf;
        fastcgi_pass unix:/var/run/php/php{{php}}-fpm.sock;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        include fastcgi_params;
    }

    # Disable access to hidden files and directories
    location ~ /\. {
        deny all;
    }

    # Cache control for static files
    location ~* \.(jpg|jpeg|png|gif|ico|css|js|pdf)$ {
        expires 1d;
        log_not_found off;
    }
}
`)
}

// editSite changes the root directory and PHP version of an existing config, and
// leaves every other byte as it is.
func editSite(old siteFile, site NginxSite) (string, error) {
	if !slices.Equal(site.Domains, old.site.Domains) {
		return "", fmt.Errorf("%s: its certificate is tied to its domains; change them with certbot and in %s", site.SiteName, old.path)
	}
	content := strings.ReplaceAll(old.content, legacyInclude, redirectsInclude())
	for _, edit := range []struct {
		line     *regexp.Regexp
		from, to string
	}{
		{rootLine, old.site.Path, site.Path},
		{phpLine, old.site.PHPVersion, site.PHPVersion},
	} {
		if edit.from == edit.to {
			continue
		}
		found := edit.line.FindAllStringSubmatchIndex(content, -1)
		if len(found) != 1 || content[found[0][4]:found[0][5]] != edit.from {
			return "", fmt.Errorf("%s has a custom nginx config; edit %s in the file manager instead", site.SiteName, old.path)
		}
		content = content[:found[0][4]] + edit.to + content[found[0][5]:]
	}
	return content, nil
}

// WriteNginxConf makes the enabled sites match the given list. Only sites that
// were added, changed or removed are touched.
func WriteNginxConf(sites []NginxSite) error {
	nginxMu.Lock()
	defer nginxMu.Unlock()

	files, err := readSites()
	if err != nil {
		return err
	}
	existing := map[string]siteFile{}
	for _, f := range files {
		existing[f.site.SiteName] = f
	}

	changes := map[string]*string{}
	wanted := map[string]bool{}
	for _, site := range sites {
		if wanted[site.SiteName] {
			return fmt.Errorf("there are two sites named %q", site.SiteName)
		}
		wanted[site.SiteName] = true

		old, exists := existing[site.SiteName]
		if exists && site.sameSettings(old.site) {
			continue
		}
		if exists && !old.site.Managed && !old.site.HTTPS {
			return fmt.Errorf("%s has a custom nginx config; edit %s in the file manager instead", site.SiteName, old.path)
		}
		if err := site.validate(); err != nil {
			return err
		}
		path := old.path
		if !exists {
			path = filepath.Join(nginxDir, strings.ReplaceAll(site.SiteName, " ", "_"))
		}
		content := renderSite(site)
		if old.site.HTTPS {
			if content, err = editSite(old, site); err != nil {
				return err
			}
		}
		changes[path] = &content
	}

	for name, f := range existing {
		if wanted[name] {
			continue
		}
		info, err := os.Lstat(f.path)
		if err != nil {
			return err
		}
		// Removing a symlink only disables the site, but removing a custom file
		// would destroy work that the panel can't recreate.
		if !f.site.Managed && info.Mode().IsRegular() {
			return fmt.Errorf("%s has a custom nginx config; delete %s in the file manager instead", name, f.path)
		}
		changes[f.path] = nil
	}

	return applyNginx(files, changes)
}

func WriteSiteConf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	var sites []NginxSite
	if err := json.NewDecoder(r.Body).Decode(&sites); err != nil {
		http.Error(w, "Error parsing JSON", http.StatusBadRequest)
		return
	}
	if sites == nil {
		http.Error(w, "Expected a list of sites", http.StatusBadRequest)
		return
	}
	if err := WriteNginxConf(sites); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Write([]byte("Sites saved"))
}

// applyNginx writes the changes (nil deletes a file), has nginx check the
// result, and reloads it. If the check fails every file is put back. The caller
// holds nginxMu.
func applyNginx(files []siteFile, changes map[string]*string) (err error) {
	for _, f := range files {
		if _, changed := changes[f.path]; !changed && strings.Contains(f.content, legacyInclude) {
			content := strings.ReplaceAll(f.content, legacyInclude, redirectsInclude())
			changes[f.path] = &content
		}
	}
	redirects := filepath.Join(gopanelDir, "redirects.conf")
	if _, changed := changes[redirects]; !changed && !FileExists(redirects) {
		content := managedMarker + "\n"
		changes[redirects] = &content
	}

	if err := os.MkdirAll(gopanelDir, 0755); err != nil {
		return err
	}

	var undo []func() error
	defer func() {
		if err == nil {
			return
		}
		for _, restore := range slices.Backward(undo) {
			if restoreErr := restore(); restoreErr != nil {
				err = errors.Join(err, fmt.Errorf("restoring the previous config: %w", restoreErr))
			}
		}
	}()
	for path, content := range changes {
		restore, err := snapshot(path)
		if err != nil {
			return err
		}
		undo = append(undo, restore)
		if content == nil {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, []byte(*content), 0644)
		}
		if err != nil {
			return err
		}
	}

	if err := testNginx(); err != nil {
		return fmt.Errorf("nginx rejected the config, nothing was changed: %w", err)
	}
	if reloadErr := reloadNginx(); reloadErr != nil {
		undo = nil // the config itself is valid, keep it
		return fmt.Errorf("the config was saved, but nginx did not reload: %w", reloadErr)
	}
	return nil
}

// snapshot returns a function that puts path back as it is now.
func snapshot(path string) (func() error, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return func() error {
			if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	target := ""
	if info.Mode()&fs.ModeSymlink != 0 {
		if target, err = os.Readlink(path); err != nil {
			return nil, err
		}
	}
	return func() error {
		if target != "" && !FileExists(path) {
			if err := os.Symlink(target, path); err != nil {
				return err
			}
		}
		return os.WriteFile(path, data, info.Mode().Perm())
	}, nil
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Println("Encoding the response failed:", err)
	}
}
