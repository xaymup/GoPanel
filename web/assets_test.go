package web

import (
	"io"
	"testing"
)

func TestEveryPageRenders(t *testing.T) {
	pages, err := content.ReadDir("public")
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range pages {
		tmpl, err := Views(false).GetTemplate("/public/" + page.Name())
		if err != nil {
			t.Error(err)
			continue
		}
		if err := tmpl.Execute(io.Discard, nil, nil); err != nil {
			t.Errorf("%s: %v", page.Name(), err)
		}
	}
}
