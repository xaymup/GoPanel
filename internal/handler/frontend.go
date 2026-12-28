package handler

import (
	"bytes"
	"log"
	"net/http"
	"strings"

	"gopanel/internal/util"
	"gopanel/web"
)

// Development makes templates load from ./web on every request.
var Development bool

func FrontendHandler(w http.ResponseWriter, r *http.Request) {
	var name string
	switch {
	case !util.CheckStack():
		name = "install"
	case !util.FileExists(util.SecretPath):
		name = "account"
	case !Authenticated(r):
		name = "login"
	default:
		// Only the first path segment picks the page: /sites/example -> sites
		name, _, _ = strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		switch name {
		case "":
			name = "home"
		case "install", "account", "login":
			// Done already, and only shown by the cases above
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
	}

	tmpl, err := web.Views(Development).GetTemplate("/public/" + name + ".jet")
	if err != nil {
		if Development {
			log.Println("Template error:", err)
		}
		if r.URL.Path == "/" {
			http.Error(w, "Page unavailable", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	var page bytes.Buffer
	if err := tmpl.Execute(&page, nil, nil); err != nil {
		log.Println("Template error:", err)
		http.Error(w, "Page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	page.WriteTo(w)
}
