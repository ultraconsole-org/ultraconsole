package servers

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "mundo.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, body := range files {
		w, _ := z.Create(name)
		w.Write([]byte(body))
	}
	z.Close()
	f.Close()
	return p
}

func TestExtractWorldStripsWrapperFolder(t *testing.T) {
	src := writeZip(t, map[string]string{
		"MiMundo/level.dat":        "L",
		"MiMundo/region/r.0.0.mca": "R",
		"MiMundo/DIM-1/region/a":   "N",
		"__MACOSX/MiMundo/._x":     "basura",
	})
	dest := filepath.Join(t.TempDir(), "world")
	n, err := extractWorld(src, dest)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("archivos extraídos: %d", n)
	}
	for _, f := range []string{"level.dat", "region/r.0.0.mca", "DIM-1/region/a"} {
		if _, err := os.Stat(filepath.Join(dest, filepath.FromSlash(f))); err != nil {
			t.Errorf("falta %s", f)
		}
	}
}

func TestExtractWorldRejectsTraversal(t *testing.T) {
	src := writeZip(t, map[string]string{"level.dat": "L", "../../fuera.txt": "x"})
	dest := filepath.Join(t.TempDir(), "world")
	if _, err := extractWorld(src, dest); err == nil {
		t.Fatal("aceptó una ruta fuera del destino")
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{"Survival": "survival", "Creativo 2": "creativo-2", "Árbol Ñandú": "arbol-nandu", "  --x--  ": "x"}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, quería %q", in, got, want)
		}
	}
}
