package layout_test

import (
	"go/build"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A program that lays out one kind of document must not link the models of the
// others.
func TestHubsLinked(t *testing.T) {
	const module = "recursiveai.org/go/onedocument/"
	for _, c := range []struct {
		pkg  string
		hubs []string
	}{
		{"layout", nil},
		{"layout/pages", []string{"document"}},
		{"layout/slides", []string{"presentation"}},
		{"layout/sheets", []string{"spreadsheet"}},
		{"smartart", nil},
	} {
		var hubs []string
		seen := map[string]bool{}
		for queue := []string{c.pkg}; len(queue) > 0; queue = queue[1:] {
			p, err := build.ImportDir(filepath.Join("..", filepath.FromSlash(queue[0])), 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range p.Imports {
				rel, ours := strings.CutPrefix(path, module)
				if !ours || seen[rel] {
					continue
				}
				seen[rel] = true
				queue = append(queue, rel)
				if rel == "document" || rel == "spreadsheet" || rel == "presentation" {
					hubs = append(hubs, rel)
				}
			}
		}
		slices.Sort(hubs)
		if !slices.Equal(hubs, c.hubs) {
			t.Errorf("%s links the hubs %v, want %v", c.pkg, hubs, c.hubs)
		}
	}
}
