package util

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Redirect sends one path to another URL. An empty Domain applies to all of them.
type Redirect struct {
	Domain string `json:"domain"`
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"`
}

// Both values end up inside quoted nginx strings, where these characters could
// end the string or expand a variable.
var unsafeInNginx = regexp.MustCompile(`["'\\$\s[:cntrl:]]`)

func (r Redirect) validate() error {
	if r.Domain != "" && (!domainPattern.MatchString(r.Domain) || strings.HasPrefix(r.Domain, "*")) {
		return fmt.Errorf("%q is not a valid domain", r.Domain)
	}
	if !strings.HasPrefix(r.From, "/") || strings.ContainsAny(r.From, "?#") || unsafeInNginx.MatchString(r.From) {
		return fmt.Errorf("%q must be a path such as /old-page, without a query, quotes, spaces or $", r.From)
	}
	if unsafeInNginx.MatchString(r.To) {
		return fmt.Errorf("%q can't contain quotes, backslashes, spaces or $", r.To)
	}
	u, err := url.Parse(r.To)
	if err != nil || !(strings.HasPrefix(r.To, "/") || (u.Scheme == "http" || u.Scheme == "https") && u.Host != "") {
		return fmt.Errorf("%q must be a path or an http(s) URL", r.To)
	}
	if r.To == r.From {
		return fmt.Errorf("%s redirects to itself", r.From)
	}
	if r.Status != http.StatusMovedPermanently && r.Status != http.StatusFound {
		return fmt.Errorf("status must be 301 or 302, not %d", r.Status)
	}
	return nil
}

// renderRedirects produces the file every site includes. The first match wins,
// so rules for one domain come before those for all domains.
func renderRedirects(redirects []Redirect) string {
	var specific, general strings.Builder
	for _, r := range redirects {
		if r.Domain != "" {
			fmt.Fprintf(&specific, "if ($gopanel_url = \"%s%s\") { return %d \"%s\"; }\n",
				strings.ToLower(r.Domain), r.From, r.Status, r.To)
		} else {
			fmt.Fprintf(&general, "if ($uri = \"%s\") { return %d \"%s\"; }\n", r.From, r.Status, r.To)
		}
	}
	return managedMarker + ": edit redirects in the panel, changes here are overwritten.\n" +
		"set $gopanel_url \"$host$uri\";\n" + specific.String() + general.String()
}

func redirectsStore() string {
	return filepath.Join(gopanelDir, "redirects.json")
}

func ListRedirects(w http.ResponseWriter, r *http.Request) {
	redirects := []Redirect{}
	nginxMu.Lock()
	data, err := os.ReadFile(redirectsStore())
	nginxMu.Unlock()
	if err == nil {
		err = json.Unmarshal(data, &redirects)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, redirects)
}

func saveRedirects(redirects []Redirect) error {
	type key struct{ domain, from string }
	seen := map[key]bool{}
	for _, r := range redirects {
		if err := r.validate(); err != nil {
			return err
		}
		k := key{strings.ToLower(r.Domain), r.From}
		if seen[k] {
			return fmt.Errorf("%s%s is redirected twice", r.Domain, r.From)
		}
		seen[k] = true
	}
	data, err := json.MarshalIndent(redirects, "", "  ")
	if err != nil {
		return err
	}

	nginxMu.Lock()
	defer nginxMu.Unlock()
	files, err := readSites()
	if err != nil {
		return err
	}
	stored, conf := string(data), renderRedirects(redirects)
	return applyNginx(files, map[string]*string{
		redirectsStore(): &stored,
		filepath.Join(gopanelDir, "redirects.conf"): &conf,
	})
}

// WriteRedirects replaces the whole list of redirects.
func WriteRedirects(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	var redirects []Redirect
	if err := json.NewDecoder(r.Body).Decode(&redirects); err != nil || redirects == nil {
		http.Error(w, "Expected a list of redirects", http.StatusBadRequest)
		return
	}
	if err := saveRedirects(redirects); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Write([]byte("Redirects saved"))
}
