package mc

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Java descarga y guarda un Java por versión mayor (Eclipse Temurin) en su propia carpeta.
// No se usa el Java del sistema: así cada servidor corre siempre con el que pide su versión,
// sin depender de lo que haya instalado en la máquina ni tocarlo.
type Java struct {
	Dir string

	mu    sync.Mutex
	locks map[int]*sync.Mutex
}

func NewJava(dir string) *Java { return &Java{Dir: dir, locks: map[int]*sync.Mutex{}} }

// Bin es la ruta del ejecutable de Java para esa versión mayor (exista o no).
func (j *Java) Bin(major int) string {
	return filepath.Join(j.Dir, strconv.Itoa(major), "bin", "java")
}

func (j *Java) Has(major int) bool {
	st, err := os.Stat(j.Bin(major))
	return err == nil && st.Mode()&0o111 != 0
}

// Installed lista las versiones mayores ya descargadas.
func (j *Java) Installed() []int {
	ents, _ := os.ReadDir(j.Dir)
	var out []int
	for _, e := range ents {
		if n, err := strconv.Atoi(e.Name()); err == nil && e.IsDir() && j.Has(n) {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

func (j *Java) lock(major int) *sync.Mutex {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.locks[major] == nil {
		j.locks[major] = &sync.Mutex{}
	}
	return j.locks[major]
}

func adoptiumArch() (string, error) {
	switch runtime.GOARCH {
	case "amd64":
		return "x64", nil
	case "arm64":
		return "aarch64", nil
	case "arm":
		return "arm", nil
	case "ppc64le":
		return "ppc64le", nil
	case "s390x":
		return "s390x", nil
	case "riscv64":
		return "riscv64", nil
	}
	return "", fmt.Errorf("no hay Java publicado para la arquitectura %s", runtime.GOARCH)
}

type adoptiumAsset struct {
	Binary struct {
		ImageType string `json:"image_type"`
		Package   struct {
			Name     string `json:"name"`
			Link     string `json:"link"`
			Checksum string `json:"checksum"`
			Size     int64  `json:"size"`
		} `json:"package"`
	} `json:"binary"`
	Version struct {
		Semver string `json:"semver"`
	} `json:"version"`
}

// JavaRelease es lo que se bajaría para una versión mayor.
type JavaRelease struct {
	Major   int
	Version string
	URL     string
	SHA256  string
	Size    int64
}

// Release pregunta a Adoptium por el último Temurin de esa versión mayor. Prefiere el JRE (más liviano);
// si para esa versión y arquitectura no lo hay, usa el JDK.
func (j *Java) Release(ctx context.Context, major int) (*JavaRelease, error) {
	arch, err := adoptiumArch()
	if err != nil {
		return nil, err
	}
	for _, image := range []string{"jre", "jdk"} {
		var assets []adoptiumAsset
		url := fmt.Sprintf("https://api.adoptium.net/v3/assets/latest/%d/hotspot?architecture=%s&image_type=%s&os=linux&vendor=eclipse", major, arch, image)
		if err := getJSON(ctx, url, &assets); err != nil {
			if notFound(err) {
				continue
			}
			return nil, err
		}
		for _, a := range assets {
			p := a.Binary.Package
			if strings.HasSuffix(p.Name, ".tar.gz") && p.Link != "" && p.Checksum != "" {
				return &JavaRelease{Major: major, Version: a.Version.Semver, URL: p.Link, SHA256: p.Checksum, Size: p.Size}, nil
			}
		}
	}
	return nil, fmt.Errorf("Adoptium no publica Java %d para %s", major, runtime.GOARCH)
}

// Ensure deja instalado Java `major` y devuelve la ruta del ejecutable. Si ya está, no hace nada.
// Dos instalaciones a la vez que piden la misma versión esperan a la primera en lugar de bajarla dos veces.
func (j *Java) Ensure(ctx context.Context, major int, progress Progress) (string, error) {
	l := j.lock(major)
	l.Lock()
	defer l.Unlock()
	if j.Has(major) {
		return j.Bin(major), nil
	}
	rel, err := j.Release(ctx, major)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(j.Dir, 0o750); err != nil {
		return "", err
	}
	archive := filepath.Join(j.Dir, fmt.Sprintf(".java-%d.tar.gz", major))
	defer os.Remove(archive)
	if err := Download(ctx, rel.URL, archive, Sum{"sha256", rel.SHA256}, progress); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(j.Dir, fmt.Sprintf(".java-%d-", major))
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := untarGz(archive, tmp, 1); err != nil {
		return "", fmt.Errorf("descomprimir Java %d: %w", major, err)
	}
	final := filepath.Join(j.Dir, strconv.Itoa(major))
	os.RemoveAll(final)
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	os.Chmod(final, 0o750)
	if out, err := exec.CommandContext(ctx, j.Bin(major), "-version").CombinedOutput(); err != nil {
		os.RemoveAll(final)
		return "", fmt.Errorf("Java %d se descargó pero no arranca: %s", major, strings.TrimSpace(string(out)))
	}
	return j.Bin(major), nil
}

// untarGz descomprime quitando los primeros `strip` niveles de cada ruta. Rechaza rutas que se salgan de dest.
func untarGz(file, dest string, strip int) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		parts := strings.Split(strings.TrimPrefix(h.Name, "./"), "/")
		if len(parts) <= strip {
			continue
		}
		rel := filepath.Join(parts[strip:]...)
		if rel == "." || rel == "" {
			continue
		}
		target := filepath.Join(dest, rel)
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("ruta no permitida en el archivo: %s", h.Name)
		}
		mode := os.FileMode(h.Mode) & 0o755
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, mode|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) {
				continue
			}
			resolved := filepath.Join(filepath.Dir(target), h.Linkname)
			if !strings.HasPrefix(resolved, filepath.Clean(dest)+string(os.PathSeparator)) {
				continue
			}
			os.MkdirAll(filepath.Dir(target), 0o750)
			os.Symlink(h.Linkname, target)
		}
	}
}
