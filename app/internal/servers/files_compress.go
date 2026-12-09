package servers

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// Comprimir: lo elegido en una carpeta queda en un .zip o .tar.gz al lado, sin tocar los originales.
// Como el resto de Archivos, todo va por os.Root: no se siguen enlaces y no entran .git ni .ultraconsole.

type CompressReq struct {
	Dir    string   `json:"dir"`
	Names  []string `json:"names"`
	Name   string   `json:"name"`
	Format string   `json:"format"` // zip | tar.gz
}

func (m *Manager) CompressFiles(ctx context.Context, id string, req CompressReq, by string) (*Job, error) {
	if len(req.Names) == 0 {
		return nil, bad("names", "Elige qué comprimir.")
	}
	if len(req.Names) > maxPasteItems {
		return nil, bad("names", "Son demasiados elementos a la vez (máximo %d).", maxPasteItems)
	}
	dir, err := cleanFilePath(req.Dir)
	if err != nil {
		return nil, err
	}
	ext := ".zip"
	if req.Format == "tar.gz" {
		ext = ".tar.gz"
	} else {
		req.Format = "zip"
	}
	name := strings.TrimSpace(req.Name)
	if strings.HasSuffix(strings.ToLower(name), ext) {
		name = name[:len(name)-len(ext)]
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") || len(name) > 200 {
		return nil, bad("name", "Ese nombre no sirve para un archivo.")
	}
	name += ext
	out := path.Join(dir, name)

	var srcs []string
	seen := map[string]bool{}
	for _, n := range req.Names {
		if n == "" || strings.ContainsAny(n, "/\\") {
			return nil, bad("names", "Ruta no válida.")
		}
		rel, err := cleanFilePath(path.Join(dir, n))
		if err != nil {
			return nil, err
		}
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		srcs = append(srcs, rel)
	}
	if len(srcs) == 0 {
		return nil, bad("names", "Elige qué comprimir.")
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if st, err := root.Stat(dir); err != nil || !st.IsDir() {
		return nil, bad("dir", "Esa carpeta ya no existe.")
	}
	if _, err := root.Lstat(out); err == nil {
		return nil, bad("name", "Ya hay un %s en esta carpeta.", name)
	}
	for _, rel := range srcs {
		if _, err := root.Lstat(rel); err != nil {
			return nil, bad("names", "%s ya no existe.", path.Base(rel))
		}
	}
	v, _ := m.View(ctx, id)
	if err := m.guardWrite(s, out, v != nil && v.State != "offline", false); err != nil {
		return nil, err
	}

	job := m.Jobs.New("files-compress", id, "Comprimiendo en "+name)
	job.Plan(Stage{Key: "pack", Label: "Comprimir"})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		size, err := m.runCompress(ctx, job, s, srcs, out, req.Format)
		to := "/archivos"
		if dir != "" {
			to += "?ruta=" + url.QueryEscape(dir)
		}
		if err != nil {
			job.Fail(err)
			m.Notify(context.Background(), id, "error", "No se pudo crear "+name, err.Error(), to, "")
			return
		}
		m.Notify(context.Background(), id, "ok", name+" listo", humanBytes(size)+" en /"+dir, to, "")
		m.Audit(by, "file.compress", s.Name, fmt.Sprintf("%d → /%s", len(srcs), out))
		job.Finish(map[string]any{"name": name, "path": out, "size": size})
	}()
	return job, nil
}

func (m *Manager) runCompress(ctx context.Context, job *Job, s *Server, srcs []string, out, format string) (int64, error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	job.Begin("pack", "")
	fsys := root.FS()

	// Primero se mide, para el progreso.
	var total int64
	walk := func(fn func(p string, d fs.DirEntry) error) error {
		for _, rel := range srcs {
			err := fs.WalkDir(fsys, rel, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil // algo que desapareció mientras se leía
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if hiddenNames[strings.ToLower(d.Name())] {
					if d.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				if !d.Type().IsRegular() || p == out {
					return nil
				}
				return fn(p, d)
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	walk(func(p string, d fs.DirEntry) error {
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})

	tmp := out + ".part"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return 0, rootErr(err)
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			root.Remove(tmp)
		}
	}()
	var aw archiveWriter
	if format == "tar.gz" {
		gz := gzip.NewWriter(f)
		aw = tarW{t: tar.NewWriter(gz), gz: gz}
	} else {
		aw = zipW{z: zip.NewWriter(f)}
	}
	base := path.Dir(out)
	if base == "." {
		base = ""
	}
	var done int64
	err = walk(func(p string, d fs.DirEntry) error {
		info, err := d.Info()
		if err != nil {
			return nil
		}
		src, err := fsys.Open(p)
		if err != nil {
			return nil
		}
		defer src.Close()
		name := p
		if base != "" {
			name = strings.TrimPrefix(p, base+"/")
		}
		return aw.add(name, info, &countR{r: src, n: &done, tick: func(n int64) { job.Detail("pack", MB(n, total), frac(n, total)) }, ctx: ctx})
	})
	if err != nil {
		aw.close()
		return 0, err
	}
	if err := aw.close(); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	f.Close()
	if _, err := root.Lstat(out); err == nil {
		return 0, bad("name", "Ya hay un %s en esta carpeta.", path.Base(out))
	}
	if err := root.Rename(tmp, out); err != nil {
		return 0, rootErr(err)
	}
	ok = true
	st, _ := root.Stat(out)
	var size int64
	if st != nil {
		size = st.Size()
	}
	job.OK("pack", humanBytes(size))
	return size, nil
}

var _ io.Reader = (*countR)(nil)
