// Package mc sabe de Minecraft: de dónde se descarga cada software, qué Java pide cada versión,
// cómo se lee una carpeta de servidor y cómo se habla con uno en marcha. No guarda nada en la base.
package mc

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// UserAgent identifica al panel ante las APIs de descarga (PaperMC lo pide). No lleva datos de quien lo usa.
var UserAgent = "UltraConsole (panel autoalojado de Minecraft)"

var client = &http.Client{Timeout: 0, Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 30 * time.Second,
	IdleConnTimeout:       60 * time.Second,
	TLSHandshakeTimeout:   15 * time.Second,
}}

// Progress recibe bytes descargados y total (0 si no se conoce).
type Progress func(done, total int64)

// Sum es la suma que publica la fuente para comprobar el archivo.
type Sum struct {
	Algo string // sha256, sha512, md5 o "" si la fuente no publica ninguna
	Hex  string
}

func (s Sum) hasher() hash.Hash {
	switch s.Algo {
	case "sha256":
		return sha256.New()
	case "sha512":
		return sha512.New()
	case "md5":
		return md5.New()
	}
	return nil
}

func getJSON(ctx context.Context, url string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo contactar con %s: %w", hostOf(url), err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return &HTTPError{Status: res.StatusCode, URL: url}
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(v)
}

type HTTPError struct {
	Status int
	URL    string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s respondió %d", hostOf(e.URL), e.Status)
}

func notFound(err error) bool {
	var h *HTTPError
	return errors.As(err, &h) && h.Status == 404
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.IndexByte(u, '/'); i >= 0 {
		u = u[:i]
	}
	return u
}

// Download baja url a dest comprobando la suma. Escribe primero a un temporal en la misma carpeta y
// solo lo renombra si todo cuadra: nunca queda un archivo a medias con el nombre final.
// CacheDir guarda una copia de cada archivo verificado (por su suma). Si otro servidor de la máquina necesita
// el mismo jar o plugin, se copia de aquí en vez de descargarlo otra vez. Vacío: sin caché.
var CacheDir string

// Download descarga url en dest verificando la suma. Usa la caché cuando el archivo ya se descargó antes.
func Download(ctx context.Context, url, dest string, sum Sum, progress Progress) error {
	if CacheDir == "" || sum.hasher() == nil || len(sum.Hex) < 8 {
		return fetch(ctx, url, dest, sum, progress)
	}
	hex := strings.ToLower(sum.Hex)
	cached := filepath.Join(CacheDir, sum.Algo, hex[:2], hex+filepath.Ext(dest))
	if st, err := os.Stat(cached); err == nil && st.Mode().IsRegular() {
		if err := CopyFile(cached, dest); err == nil {
			if progress != nil {
				progress(st.Size(), st.Size())
			}
			return nil
		}
	}
	if err := fetch(ctx, url, cached, sum, progress); err != nil {
		// Sin permiso para escribir en la caché: se descarga directo.
		if _, ok := err.(*HTTPError); ok || ctx.Err() != nil {
			return err
		}
		return fetch(ctx, url, dest, sum, progress)
	}
	return CopyFile(cached, dest)
}

// CopyFile copia src en dst pasando por un temporal, para no dejar archivos a medias.
func CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".copia-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func fetch(ctx context.Context, url, dest string, sum Sum, progress Progress) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo descargar de %s: %w", hostOf(url), err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return &HTTPError{Status: res.StatusCode, URL: url}
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".descarga-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sum.hasher()
	var w io.Writer = tmp
	if h != nil {
		w = io.MultiWriter(tmp, h)
	}
	total := res.ContentLength
	if total < 0 {
		total = 0
	}
	var done int64
	last := time.Time{}
	buf := make([]byte, 256<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				tmp.Close()
				return err
			}
			done += int64(n)
			if progress != nil && time.Since(last) > 150*time.Millisecond {
				progress(done, total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return fmt.Errorf("la descarga desde %s se cortó: %w", hostOf(url), rerr)
		}
	}
	if progress != nil {
		progress(done, total)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if h != nil {
		got := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(got, sum.Hex) {
			return fmt.Errorf("el archivo descargado de %s no coincide con su %s publicado: se descartó", hostOf(url), strings.ToUpper(sum.Algo))
		}
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func getText(ctx context.Context, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("no se pudo contactar con %s: %w", hostOf(url), err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", &HTTPError{Status: res.StatusCode, URL: url}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return string(b), err
}
