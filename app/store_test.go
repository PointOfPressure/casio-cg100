package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readDump recognises the model and OS of a dump and says what isn't tested.
func TestReadDumpModel(t *testing.T) {
	dump := func(model, ver string) string {
		b := make([]byte, 16<<20)
		copy(b[0x300:], model)
		copy(b[824:], "CASIO")
		copy(b[0x20000:], "CASIOWIN")
		copy(b[0x20020:], ver)
		p := filepath.Join(t.TempDir(), model+".bin")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		model, ver string
		cg20       bool
		warn       string // "" = no warning, else a part of it
	}{
		{"810A", "03.60.0000", false, ""},
		{"810A", "03.80.0000", false, "OS 3.80"},
		{"755A", "03.12.0000", true, "fx-CG10/20 flash (OS 3.12)"},
	} {
		_, d, err := readDump(dump(c.model, c.ver))
		if err != nil {
			t.Fatal(err)
		}
		w := d.osWarning()
		if d.CG20 != c.cg20 || (c.warn == "") != (w == "") || !strings.Contains(w, c.warn) {
			t.Errorf("%s %s: CG20 %v, warning %q", c.model, c.ver, d.CG20, w)
		}
	}
}
