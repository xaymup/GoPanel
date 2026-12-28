package util

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeNginx points the package at temporary directories and accepts any config.
func fakeNginx(t *testing.T) {
	t.Helper()
	oldDir, oldPanel, oldTest, oldReload := nginxDir, gopanelDir, testNginx, reloadNginx
	t.Cleanup(func() { nginxDir, gopanelDir, testNginx, reloadNginx = oldDir, oldPanel, oldTest, oldReload })
	nginxDir, gopanelDir = t.TempDir(), filepath.Join(t.TempDir(), "gopanel")
	testNginx = func() error { return nil }
	reloadNginx = func() error { return nil }
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func currentSites(t *testing.T) []NginxSite {
	t.Helper()
	files, err := readSites()
	if err != nil {
		t.Fatal(err)
	}
	var sites []NginxSite
	for _, f := range files {
		sites = append(sites, f.site)
	}
	return sites
}

var blog = NginxSite{
	SiteName:   "My blog",
	Domains:    []string{"example.com", "www.example.com"},
	Path:       "/var/www/blog",
	PHPVersion: "8.2",
}

func TestSiteRoundTrip(t *testing.T) {
	fakeNginx(t)
	if err := WriteNginxConf([]NginxSite{blog}); err != nil {
		t.Fatal(err)
	}
	sites := currentSites(t)
	if len(sites) != 1 || !sites[0].sameSettings(blog) || !sites[0].Managed || !sites[0].Redirects {
		t.Fatalf("got %+v", sites)
	}
	if !FileExists(filepath.Join(gopanelDir, "redirects.conf")) {
		t.Error("the site includes redirects.conf, but it was not created")
	}
	if err := WriteNginxConf([]NginxSite{}); err != nil {
		t.Fatal(err)
	}
	if sites := currentSites(t); len(sites) != 0 {
		t.Errorf("not deleted: %+v", sites)
	}
}

func TestCustomConfigsAreKept(t *testing.T) {
	fakeNginx(t)
	custom := "server {\n  server_name shop.example.com;\n  root /srv/shop;\n  gzip on;\n}\n"
	path := filepath.Join(nginxDir, "shop")
	write(t, path, custom)

	if err := WriteNginxConf(append(currentSites(t), blog)); err != nil {
		t.Fatal(err)
	}
	edited := currentSites(t)
	for i := range edited {
		edited[i].Path = "/srv/other"
	}
	if err := WriteNginxConf(edited); err == nil {
		t.Error("a custom config was regenerated")
	}
	if err := WriteNginxConf([]NginxSite{blog}); err == nil {
		t.Error("a custom config was deleted")
	}
	if read(t, path) != custom {
		t.Error("the custom config changed")
	}
}

func TestCertbotSitesAreNotRegenerated(t *testing.T) {
	site := parseSiteConfig("My_blog", renderSite(blog)+"ssl_certificate /etc/letsencrypt/x; # managed by Certbot\n")
	if site.Managed || !site.HTTPS || !site.Redirects {
		t.Errorf("got %+v", site)
	}
}

func TestCertbotSitesAreEditedInPlace(t *testing.T) {
	fakeNginx(t)
	path := filepath.Join(nginxDir, "My_blog")
	original := strings.Replace(renderSite(blog), "    listen 80;\n", "", 1) +
		"# root /not/this;\nserver {\n    listen 443 ssl; # managed by Certbot\n    ssl_certificate /etc/letsencrypt/x; # managed by Certbot\n}\n"
	write(t, path, original)

	edited := currentSites(t)
	edited[0].Path, edited[0].PHPVersion = "/var/www/moved", "8.9"
	if err := WriteNginxConf(edited); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(original, "root "+blog.Path+";", "root /var/www/moved;", 1)
	want = strings.Replace(want, "php"+blog.PHPVersion+"-fpm", "php8.9-fpm", 1)
	if got := read(t, path); got != want || got == original {
		t.Errorf("unexpected config:\n%s", got)
	}

	for name, change := range map[string]func(*NginxSite){
		"domains":   func(s *NginxSite) { s.Domains = []string{"other.example.com"} },
		"injection": func(s *NginxSite) { s.Path = "/var/www; autoindex on" },
	} {
		sites := currentSites(t)
		change(&sites[0])
		if WriteNginxConf(sites) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if WriteNginxConf([]NginxSite{}) == nil {
		t.Error("the site was deleted")
	}
	if read(t, path) != want {
		t.Error("a refused change was written")
	}

	// With two roots it isn't clear which one to change
	ambiguous := want + "server {\n    root /var/www/moved;\n}\n"
	write(t, path, ambiguous)
	sites := currentSites(t)
	sites[0].Path = "/var/www/again"
	if WriteNginxConf(sites) == nil || read(t, path) != ambiguous {
		t.Error("an ambiguous config was edited")
	}
}

func TestRejectedConfigIsRolledBack(t *testing.T) {
	fakeNginx(t)
	if err := WriteNginxConf([]NginxSite{blog}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "default")
	write(t, target, "server { listen 80 default_server; }")
	link := filepath.Join(nginxDir, "default")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	before := read(t, filepath.Join(nginxDir, "My_blog"))

	testNginx = func() error { return errors.New("bad config") }
	changed, added := blog, blog
	changed.Path, added.SiteName = "/var/www/other", "Second"
	if err := WriteNginxConf([]NginxSite{changed, added}); err == nil {
		t.Fatal("expected an error")
	}
	if read(t, filepath.Join(nginxDir, "My_blog")) != before {
		t.Error("the changed site was not restored")
	}
	if FileExists(filepath.Join(nginxDir, "Second")) {
		t.Error("the added site was left behind")
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Errorf("the symlink was not restored: %q, %v", got, err)
	}
}

func TestLegacySitesAreRepaired(t *testing.T) {
	fakeNginx(t)
	path := filepath.Join(nginxDir, "old")
	write(t, path, "server {\n  server_name old.example.com;\n  "+legacyInclude+"\n}\n")
	if err := WriteNginxConf(currentSites(t)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); strings.Contains(got, legacyInclude) || !strings.Contains(got, redirectsInclude()) {
		t.Errorf("not repaired:\n%s", got)
	}
}

func TestSiteValidation(t *testing.T) {
	for name, change := range map[string]func(*NginxSite){
		"traversal":        func(s *NginxSite) { s.SiteName = "../../x" },
		"no domains":       func(s *NginxSite) { s.Domains = nil },
		"domain injection": func(s *NginxSite) { s.Domains = []string{"a.com; return 200"} },
		"path injection":   func(s *NginxSite) { s.Path = "/var/www; autoindex on" },
		"root path":        func(s *NginxSite) { s.Path = "/./" },
		"php":              func(s *NginxSite) { s.PHPVersion = "8" },
	} {
		site := blog
		change(&site)
		if site.validate() == nil {
			t.Errorf("%s: accepted %+v", name, site)
		}
	}
}

func TestRedirects(t *testing.T) {
	fakeNginx(t)
	if err := saveRedirects([]Redirect{
		{"", "/old", "/new", 301},
		{"Example.com", "/old", "https://example.org/a?b=c", 302},
	}); err != nil {
		t.Fatal(err)
	}
	conf := read(t, filepath.Join(gopanelDir, "redirects.conf"))
	specific := strings.Index(conf, `if ($gopanel_url = "example.com/old") { return 302 "https://example.org/a?b=c"; }`)
	general := strings.Index(conf, `if ($uri = "/old") { return 301 "/new"; }`)
	if specific < 0 || general < specific {
		t.Errorf("unexpected config:\n%s", conf)
	}

	for _, bad := range [][]Redirect{
		{{"", "old", "/new", 301}},
		{{"", "/old", "javascript:alert(1)", 301}},
		{{"", `/old"; }`, "/new", 301}},
		{{"", "/old", "/$request_body", 301}},
		{{"", "/old", "/old", 301}},
		{{"", "/old", "/new", 200}},
		{{"", "/old", "/a", 301}, {"", "/old", "/b", 301}},
	} {
		if saveRedirects(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if read(t, filepath.Join(gopanelDir, "redirects.conf")) != conf {
		t.Error("a rejected list changed the config")
	}
}
