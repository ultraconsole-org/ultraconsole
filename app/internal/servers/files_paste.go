package servers

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Copiar y mover dentro de la carpeta del servidor. El "portapapeles" vive en la interfaz y solo guarda
// rutas; al pegar, el servidor copia o mueve de una carpeta a otra sin pasar los archivos por el navegador.
// Todo va por os.Root: ni el origen ni el destino pueden salir de la carpeta, no se siguen enlaces y no se
// copian .git ni .ultraconsole. Mover solo se permite con el servidor apagado; copiar, siempre (si se copia
// algo de un mundo con el servidor encendido, se pausa el guardado mientras tanto, como en los respaldos).

const maxPasteItems = 500

type PasteReq struct {
	Paths []string `json:"paths"`
	Dest  string   `json:"dest"`
	Move  bool     `json:"move"`
}

// worldOf dice si rel está dentro de la carpeta de un mundo ("" si no).
func worldOf(s *Server, rel string) string {
	if s.Kind != "server" {
		return ""
	}
	base := worldBase(s.Dir)
	r, _ := filepath.Rel(s.Dir, base)
	r = filepath.ToSlash(r)
	first := rel
	if r != "." && r != "" {
		if !strings.HasPrefix(rel, r+"/") {
			return ""
		}
		first = strings.TrimPrefix(rel, r+"/")
	}
	top := strings.SplitN(first, "/", 2)[0]
	if top != "" && exists(filepath.Join(base, top, "level.dat")) {
		return top
	}
	return ""
}

// freeName busca un nombre libre en dir: "config - copia.yml", "config - copia 2.yml"… (o "config (2).yml" al mover).
func freeName(root *os.Root, dir, name string, copying bool) string {
	if _, err := root.Lstat(path.Join(dir, name)); err != nil {
		return name
	}
	stem, ext := name, ""
	low := strings.ToLower(name)
	switch {
	case strings.HasSuffix(low, ".jar.disabled"):
		stem, ext = name[:len(name)-len(".jar.disabled")], name[len(name)-len(".jar.disabled"):]
	case strings.LastIndexByte(name, '.') > 0:
		i := strings.LastIndexByte(name, '.')
		stem, ext = name[:i], name[i:]
	}
	if st, err := root.Lstat(path.Join(dir, name)); err == nil && st.IsDir() {
		stem, ext = name, ""
	}
	for n := 1; n < 1000; n++ {
		var c string
		switch {
		case copying && n == 1:
			c = stem + " - copia" + ext
		case copying:
			c = fmt.Sprintf("%s - copia %d%s", stem, n, ext)
		default:
			c = fmt.Sprintf("%s (%d)%s", stem, n+1, ext)
		}
		if _, err := root.Lstat(path.Join(dir, c)); err != nil {
			return c
		}
	}
	return fmt.Sprintf("%s-%s%s", stem, newID(), ext)
}

func (m *Manager) PasteFiles(ctx context.Context, id string, req PasteReq, by string) (*Job, error) {
	if len(req.Paths) == 0 {
		return nil, bad("paths", "No hay nada que pegar.")
	}
	if len(req.Paths) > maxPasteItems {
		return nil, bad("paths", "Son demasiados elementos a la vez (máximo %d).", maxPasteItems)
	}
	dest, err := cleanFilePath(req.Dest)
	if err != nil {
		return nil, err
	}
	var srcs []string
	seen := map[string]bool{}
	for _, p := range req.Paths {
		rel, err := cleanFilePath(p)
		if err != nil {
			return nil, err
		}
		if rel == "" {
			return nil, bad("paths", "No se puede copiar ni mover la carpeta del servidor entera.")
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		if dest == rel || strings.HasPrefix(dest+"/", rel+"/") {
			return nil, bad("dest", "No se puede pegar %s dentro de sí misma.", path.Base(rel))
		}
		srcs = append(srcs, rel)
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	v, _ := m.View(ctx, id)
	online := v != nil && v.State != "offline"
	if req.Move && online {
		return nil, bad("move", "Apaga el servidor para mover archivos. Copiar sí se puede con el servidor encendido.")
	}
	if st, err := root.Stat(dest); err != nil || !st.IsDir() {
		return nil, bad("dest", "Esa carpeta ya no existe.")
	}
	if err := m.guardWrite(s, path.Join(dest, "x"), online, true); err != nil {
		return nil, err
	}
	for _, rel := range srcs {
		if _, err := root.Lstat(rel); err != nil {
			return nil, bad("paths", "%s ya no existe.", path.Base(rel))
		}
	}

	title := "Copiando"
	if req.Move {
		title = "Moviendo"
	}
	job := m.Jobs.New("files-paste", id, title)
	job.Plan(Stage{Key: "paste", Label: title})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		res, err := m.runPaste(ctx, job, s, srcs, dest, req.Move, by)
		if err != nil {
			job.Fail(err)
			return
		}
		job.Finish(res)
	}()
	return job, nil
}

func (m *Manager) runPaste(ctx context.Context, job *Job, s *Server, srcs []string, dest string, move bool, by string) (map[string]any, error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	v, _ := m.View(ctx, s.ID)
	online := v != nil && v.State != "offline"
	job.Begin("paste", job.Title)

	release := m.shared(s.ID, func() { job.Detail("paste", "Esperando a que termine una restauración", 0) })
	defer release()

	names := []string{}
	fx := []Effect{}
	jarsInPlugins, dupJar := 0, false

	if move {
		if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
			return nil, bad("move", "El servidor se encendió: apágalo para mover archivos.")
		}
		for i, rel := range srcs {
			name := freeName(root, dest, path.Base(rel), false)
			to := path.Join(dest, name)
			if path.Dir(rel) == dest || (path.Dir(rel) == "." && dest == "") {
				continue // ya está ahí
			}
			if err := root.Rename(rel, to); err != nil {
				return nil, fmt.Errorf("%s: %w", path.Base(rel), rootErr(err))
			}
			m.historyRename(s, rel, to)
			names = append(names, name)
			job.Detail("paste", fmt.Sprintf("%d de %d", i+1, len(srcs)), float64(i+1)/float64(len(srcs)))
		}
		m.Audit(by, "file.move", s.Name, fmt.Sprintf("%d → /%s", len(names), dest))
		return map[string]any{"names": names, "effects": fx}, nil
	}

	// Copiar: primero se mide, para el progreso y para no llenar el disco.
	var total int64
	files := 0
	inWorld := false
	for _, rel := range srcs {
		if worldOf(s, rel) != "" {
			inWorld = true
		}
		fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && p != rel && hiddenNames[strings.ToLower(d.Name())] {
				return fs.SkipDir
			}
			if d.Type().IsRegular() {
				if i, e := d.Info(); e == nil {
					total += i.Size()
				}
				files++
			}
			return nil
		})
	}
	if free := freeBytes(s.Dir); free > 0 && total+(512<<20) > free {
		return nil, bad("dest", "No hay espacio: la copia ocupa %s y quedan %s libres.", humanBytes(total), humanBytes(free))
	}
	if inWorld && online {
		job.Detail("paste", "Pausando el guardado del mundo", 0)
		done := m.holdSaves(s)
		defer done()
	}

	var copied int64
	buf := make([]byte, 256<<10)
	last := time.Now()
	progress := func(n int64) {
		copied += n
		if time.Since(last) > 300*time.Millisecond {
			last = time.Now()
			job.Detail("paste", MB(copied, total), frac(copied, total))
		}
	}
	copyFile := func(from, to string) error {
		in, err := root.Open(from)
		if err != nil {
			return err
		}
		defer in.Close()
		st, err := in.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return nil
		}
		out, err := root.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if err != nil {
			return err
		}
		for {
			if ctx.Err() != nil {
				out.Close()
				return ctx.Err()
			}
			n, rerr := in.Read(buf)
			if n > 0 {
				if _, werr := out.Write(buf[:n]); werr != nil {
					out.Close()
					return werr
				}
				progress(int64(n))
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				out.Close()
				return rerr
			}
		}
		return out.Close()
	}

	for _, rel := range srcs {
		st, err := root.Lstat(rel)
		if err != nil {
			continue
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			continue // los enlaces no se copian
		}
		name := freeName(root, dest, path.Base(rel), true)
		to := path.Join(dest, name)
		if !st.IsDir() {
			// Un archivo: a un nombre temporal y después al definitivo, para no dejar copias a medias.
			tmp := path.Join(dest, "."+name+".uc-"+newID())
			if err := copyFile(rel, tmp); err != nil {
				root.Remove(tmp)
				return nil, fmt.Errorf("%s: %w", path.Base(rel), rootErr(err))
			}
			if err := root.Rename(tmp, to); err != nil {
				root.Remove(tmp)
				return nil, rootErr(err)
			}
		} else {
			err := fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				sub := strings.TrimPrefix(strings.TrimPrefix(p, rel), "/")
				target := to
				if sub != "" {
					target = path.Join(to, sub)
				}
				switch {
				case d.IsDir():
					if p != rel && hiddenNames[strings.ToLower(d.Name())] {
						return fs.SkipDir
					}
					return root.Mkdir(target, 0o750)
				case d.Type().IsRegular():
					return copyFile(p, target)
				}
				return nil // enlaces y archivos especiales no se copian
			})
			if err != nil {
				root.RemoveAll(to)
				return nil, fmt.Errorf("%s: %w", path.Base(rel), rootErr(err))
			}
		}
		names = append(names, name)
		if _, _, ok := pluginJarPath(to); ok {
			jarsInPlugins++
			if name != path.Base(rel) {
				dupJar = true
			}
		}
	}
	job.Detail("paste", MB(copied, total), 1)

	switch {
	case dupJar:
		fx = append(fx, pluginFx("warn", "Quedaron dos copias del mismo plugin en plugins/: el servidor carga solo una y avisa del duplicado. Desactiva o borra una."))
	case jarsInPlugins > 0 && online:
		fx = append(fx, pluginFx("restart", "Los .jar pegados en plugins/ se cargan al reiniciar."))
	}
	for _, n := range names {
		m.noteChange(s.ID, path.Join(dest, n), fx)
	}
	m.Audit(by, "file.copy", s.Name, fmt.Sprintf("%d elementos (%d archivos) → /%s", len(names), files, dest))
	return map[string]any{"names": names, "effects": fx}, nil
}
