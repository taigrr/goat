package parser

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taigrr/everystate-go/tla/ast"
)

// TestCorpus parses every module of the compat corpus.
func TestCorpus(t *testing.T) {
	root := "../../testdata"
	seen := map[string]bool{}
	var fails []string
	n := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tla") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if seen[string(b)] {
			return nil
		}
		seen[string(b)] = true
		n++
		if _, err := ParseModule(string(b)); err != nil {
			fails = append(fails, p+": "+err.Error())
		}
		return nil
	})
	for _, f := range fails {
		t.Log(f)
	}
	t.Logf("%d/%d distinct modules parse", n-len(fails), n)
	allowed := map[string]bool{"PrecConflict.tla": true, "PrecConflict2.tla": true}
	for _, f := range fails {
		name := filepath.Base(strings.SplitN(f, ":", 2)[0])
		if !allowed[name] {
			t.Errorf("unexpected failure: %s", f)
		}
	}
}

// TestRoundTrip prints every definition body of the corpus, reparses the text and checks that
// printing it again gives the same text.
func TestRoundTrip(t *testing.T) {
	n := 0
	filepath.WalkDir("../../testdata", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tla") {
			return nil
		}
		b, _ := os.ReadFile(p)
		m, err := ParseModule(string(b))
		if err != nil {
			return nil
		}
		for _, u := range m.Units {
			def, ok := u.(*ast.OpDef)
			if !ok {
				continue
			}
			s1 := ast.String(def.Body)
			e, err := ParseExpr(s1)
			if err != nil {
				t.Errorf("%s: %s: reparse %q: %v", p, def.Name, s1, err)
				continue
			}
			if s2 := ast.String(e); s1 != s2 {
				t.Errorf("%s: %s:\n %s\n %s", p, def.Name, s1, s2)
			}
			n++
		}
		return nil
	})
	t.Logf("%d definitions round-trip", n)
}
