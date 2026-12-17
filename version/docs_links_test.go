package version_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var mdLink = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)`)

// TestDocLinksResolve pins inter-doc link integrity for the public
// docs (judgment-day verifier probe, adopted): every relative
// markdown link in README/CONTRACT/VERSIONING/CHANGELOG must resolve
// to an existing path from the linking file's directory.
func TestDocLinksResolve(t *testing.T) {
	files := []string{"../README.md", "../CONTRACT.md", "../VERSIONING.md"}
	cl, _ := filepath.Glob("../CHANGELOG/*.md")
	files = append(files, cl...)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mdLink.FindAllStringSubmatch(string(b), -1) {
			target := m[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "#") {
				continue
			}
			p := target
			if i := strings.Index(p, "#"); i >= 0 {
				p = p[:i]
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(f), p)); err != nil {
				t.Errorf("%s: link %q: %v", f, target, err)
			}
		}
	}
}
