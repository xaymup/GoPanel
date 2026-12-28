package web

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"sync"

	"github.com/CloudyKit/jet/v6"
)

//go:embed base.jet blocks public templates static
var content embed.FS

var embeddedViews = sync.OnceValue(func() *jet.Set {
	loader := jet.NewInMemLoader()
	err := fs.WalkDir(content, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == "static" {
				return fs.SkipDir
			}
			return nil
		}
		data, err := content.ReadFile(path)
		if err != nil {
			return err
		}
		loader.Set(path, string(data))
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	return jet.NewSet(loader)
})

// Views returns the page templates: the embedded ones, or in development the
// ones in ./web, reloaded on each use.
func Views(development bool) *jet.Set {
	if development {
		return jet.NewSet(jet.NewOSFileSystemLoader("./web"), jet.InDevelopmentMode())
	}
	return embeddedViews()
}

// Static serves the vendored scripts under /static/.
func Static() http.Handler {
	files := http.FileServerFS(content)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// File names carry their version, so they can be cached for good.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		files.ServeHTTP(w, r)
	})
}
