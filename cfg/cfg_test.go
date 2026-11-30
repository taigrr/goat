package cfg

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	c, err := Parse(`\* comment
CONSTANTS N = 3 M = -2
  P = {p1, p2}  S = "x" B = TRUE
  F <- G  H(_, _) <- [Mod] K
(* block *) INIT Init NEXT Next
INVARIANT TypeOK Bad
INVARIANTS Other
PROPERTY Live
CHECK_DEADLOCK FALSE
SYMMETRY Perms VIEW View ALIAS Al
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, k := range c.Constants {
		switch {
		case k.Value != nil:
			got = append(got, k.Name+"="+k.Value.String())
		default:
			got = append(got, k.Name+"<-"+k.Module+"."+k.Subst)
		}
	}
	if s := strings.Join(got, " "); s != `N=3 M=-2 P={p1, p2} S="x" B=TRUE F<-.G H<-Mod.K` {
		t.Errorf("constants: %s", s)
	}
	if c.Init != "Init" || c.Next != "Next" || strings.Join(c.Invariants, ",") != "TypeOK,Bad,Other" ||
		c.Properties[0] != "Live" || c.CheckDeadlock == nil || *c.CheckDeadlock || c.Symmetry != "Perms" ||
		c.View != "View" || c.Alias != "Al" || c.Constants[6].Arity != 2 {
		t.Errorf("parsed: %+v", c)
	}
}

func TestCorpus(t *testing.T) {
	filepath.WalkDir("../testdata", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".cfg") {
			return nil
		}
		b, _ := os.ReadFile(p)
		if _, err := Parse(string(b)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		return nil
	})
}
