package servers

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

// Transferencias entre máquinas: un extremo empaqueta (tar sin comprimir, solo carpetas y archivos normales)
// y el otro lo recibe. El panel une los dos extremos; nada pasa por el navegador.
// Las reglas son las de la transferencia local: todo va por os.Root, no se siguen enlaces, no viajan .git ni
// .ultraconsole, y lo recibido se escribe primero con un nombre temporal y se renombra al final.

type PackReq struct {
	Paths []string `json:"paths"`
	Move  bool     `json:"move"`
}

type PackCheck struct {
	Names  []string `json:"names"`
	Bytes  int64    `json:"bytes"`
	Files  int      `json:"files"`
	Server string   `json:"server"`
	Online bool     `json:"online"`
}

type ReceiveReq struct {
	Dest     string   `json:"dest"`
	Names    []string `json:"names"`
	Conflict string   `json:"conflict"`
	Bytes    int64    `json:"bytes"`
}

type ReceiveCheck struct {
	Conflicts []string `json:"conflicts"`
	Free      int64    `json:"free"`
	Server    string   `json:"server"`
	Online    bool     `json:"online"`
}

type ReceiveResult struct {
	Names   []string `json:"names"`
	Skipped []string `json:"skipped"`
	Effects []Effect `json:"effects"`
}

func cleanPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, bad("paths", "No hay nada que transferir.")
	}
	if len(paths) > maxPasteItems {
		return nil, bad("paths", "Son demasiados elementos a la vez (máximo %d).", maxPasteItems)
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		rel, err := cleanFilePath(p)
		if err != nil {
			return nil, err
		}
		if rel == "" {
			return nil, bad("paths", "No se puede transferir la carpeta del servidor entera.")
		}
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	return out, nil
}

// CheckPack revisa el origen: que exista, que no sean enlaces y que se pueda mover.
func (m *Manager) CheckPack(ctx context.Context, id string, req PackReq) (*PackCheck, error) {
	srcs, err := cleanPaths(req.Paths)
	if err != nil {
		return nil, err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if s.Control != "manage" {
		return nil, ErrObserved
	}
	out := &PackCheck{Server: s.Name}
	if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
		out.Online = true
	}
	if req.Move && out.Online {
		return nil, bad("move", "Apaga %s para mover archivos. Copiar sí se puede con el servidor encendido.", s.Name)
	}
	names := map[string]bool{}
	for _, rel := range srcs {
		st, err := root.Lstat(rel)
		if err != nil {
			return nil, bad("paths", "%s ya no existe.", path.Base(rel))
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return nil, bad("paths", "%s es un enlace: los enlaces no se transfieren.", path.Base(rel))
		}
		n := path.Base(rel)
		if names[n] {
			return nil, bad("paths", "Hay dos elementos llamados %s.", n)
		}
		names[n] = true
		out.Names = append(out.Names, n)
	}
	p := &transferPlan{srcRoot: root, srcs: srcs}
	out.Bytes, out.Files = p.measure()
	return out, nil
}

// WritePack escribe en w un tar con lo elegido. Si es parte de un mundo en uso, pausa el guardado mientras lee.
func (m *Manager) WritePack(ctx context.Context, id string, req PackReq, w io.Writer) error {
	srcs, err := cleanPaths(req.Paths)
	if err != nil {
		return err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return err
	}
	defer root.Close()
	release := m.shared(s.ID, func() {})
	defer release()
	online := false
	if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
		online = true
	}
	if req.Move && online {
		return bad("move", "%s se encendió: apágalo para mover archivos.", s.Name)
	}
	for _, rel := range srcs {
		if online && worldOf(s, rel) != "" {
			done := m.holdSaves(s)
			defer done()
			break
		}
	}
	tw := tar.NewWriter(w)
	buf := make([]byte, 256<<10)
	add := func(q string, name string, d fs.DirEntry) error {
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o750, ModTime: info.ModTime()})
		}
		if !d.Type().IsRegular() {
			return nil // enlaces y archivos especiales no viajan
		}
		f, err := root.Open(q)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return nil
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o640, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
			return err
		}
		// Se copia exactamente lo que dice la cabecera, aunque el archivo cambie mientras tanto.
		_, err = io.CopyBuffer(tw, io.LimitReader(f, st.Size()), buf)
		return err
	}
	for _, rel := range srcs {
		base := path.Base(rel)
		err := fs.WalkDir(root.FS(), rel, func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() && q != rel && hiddenNames[strings.ToLower(d.Name())] {
				return fs.SkipDir
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			name := base
			if sub := strings.TrimPrefix(strings.TrimPrefix(q, rel), "/"); sub != "" {
				name = base + "/" + sub
			}
			return add(q, name, d)
		})
		if err != nil {
			return fmt.Errorf("%s: %w", base, rootErr(err))
		}
	}
	return tw.Close()
}

// RemovePaths borra lo que se movió a otra máquina, una vez que llegó entero.
func (m *Manager) RemovePaths(ctx context.Context, id string, paths []string, by string) error {
	srcs, err := cleanPaths(paths)
	if err != nil {
		return err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return err
	}
	defer root.Close()
	if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
		return bad("move", "%s se encendió: el original se dejó como estaba.", s.Name)
	}
	for _, rel := range srcs {
		if err := root.RemoveAll(rel); err != nil {
			return fmt.Errorf("%s: %w", path.Base(rel), rootErr(err))
		}
	}
	m.Audit(by, "file.transfer.remove", s.Name, strings.Join(srcs, ", "))
	return nil
}

func (m *Manager) receiveRoot(ctx context.Context, id string, dest string) (*Server, *os.Root, string, bool, error) {
	d, err := cleanFilePath(dest)
	if err != nil {
		return nil, nil, "", false, err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, nil, "", false, err
	}
	if s.Control != "manage" || s.Status != "ready" {
		root.Close()
		return nil, nil, "", false, bad("to", "%s no está disponible para recibir archivos.", s.Name)
	}
	online := false
	if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
		online = true
	}
	if st, err := root.Stat(d); err != nil || !st.IsDir() {
		root.Close()
		return nil, nil, "", false, bad("dest", "Esa carpeta de %s ya no existe.", s.Name)
	}
	if err := m.guardWrite(s, path.Join(d, "x"), online, true); err != nil {
		root.Close()
		return nil, nil, "", false, err
	}
	return s, root, d, online, nil
}

func entryName(n string) bool { return validName(n) == nil }

// CheckReceive dice qué nombres ya existen en el destino y cuánto espacio queda.
func (m *Manager) CheckReceive(ctx context.Context, id string, req ReceiveReq) (*ReceiveCheck, error) {
	s, root, dest, online, err := m.receiveRoot(ctx, id, req.Dest)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := &ReceiveCheck{Conflicts: []string{}, Free: freeBytes(s.Dir), Server: s.Name, Online: online}
	for _, n := range req.Names {
		if !entryName(n) {
			return nil, bad("names", "Nombre no válido: %s", n)
		}
		if err := m.guardWrite(s, path.Join(dest, n), online, true); err != nil {
			return nil, err
		}
		if _, err := root.Lstat(path.Join(dest, n)); err == nil {
			out.Conflicts = append(out.Conflicts, n)
		}
	}
	return out, nil
}

// Receive lee el tar de r y lo deja en dest. Cada elemento llega a un nombre temporal; solo al terminar todo
// se renombra (y se aparta lo que había, si se pidió reemplazar). Si algo falla, el destino queda como estaba.
func (m *Manager) Receive(ctx context.Context, id string, req ReceiveReq, r io.Reader, by string) (*ReceiveResult, error) {
	switch req.Conflict {
	case "", "replace", "keep", "skip":
	default:
		return nil, bad("conflict", "Opción no válida.")
	}
	s, root, dest, online, err := m.receiveRoot(ctx, id, req.Dest)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	release := m.shared(s.ID, func() {})
	defer release()
	if free := freeBytes(s.Dir); free > 0 && req.Bytes+(512<<20) > free {
		return nil, bad("dest", "No hay espacio: lo elegido ocupa %s y quedan %s libres.", humanBytes(req.Bytes), humanBytes(free))
	}

	allowed := map[string]bool{}
	for _, n := range req.Names {
		if !entryName(n) {
			return nil, bad("names", "Nombre no válido: %s", n)
		}
		allowed[n] = true
	}
	tmps := map[string]string{} // nombre → carpeta o archivo temporal
	var order []string
	cleanup := func() {
		for _, t := range tmps {
			root.RemoveAll(t)
		}
	}
	tr := tar.NewReader(r)
	var written int64
	buf := make([]byte, 256<<10)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("la transferencia se cortó: %w", err)
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || path.IsAbs(name) || path.Clean(name) != name || strings.Contains(name, "\\") {
			cleanup()
			return nil, bad("pack", "El paquete trae una ruta no válida.")
		}
		parts := strings.Split(name, "/")
		for _, p := range parts {
			if p == ".." || p == "." || p == "" {
				cleanup()
				return nil, bad("pack", "El paquete trae una ruta no válida.")
			}
		}
		top := parts[0]
		if !allowed[top] {
			cleanup()
			return nil, bad("pack", "El paquete trae algo que no se pidió: %s", top)
		}
		if len(parts) > 1 && hiddenNames[strings.ToLower(parts[len(parts)-1])] {
			continue
		}
		tmp, ok := tmps[top]
		if !ok {
			tmp = path.Join(dest, "."+top+".uc-"+newID())
			tmps[top] = tmp
			order = append(order, top)
		}
		target := tmp
		if len(parts) > 1 {
			target = path.Join(tmp, strings.Join(parts[1:], "/"))
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(target, 0o750); err != nil {
				cleanup()
				return nil, rootErr(err)
			}
		case tar.TypeReg:
			if h.Size < 0 {
				cleanup()
				return nil, bad("pack", "El paquete está dañado.")
			}
			written += h.Size
			if req.Bytes > 0 && written > req.Bytes+(64<<20) {
				cleanup()
				return nil, bad("pack", "Llegó más de lo anunciado: se canceló.")
			}
			if d := path.Dir(target); d != "." {
				if err := root.MkdirAll(d, 0o750); err != nil {
					cleanup()
					return nil, rootErr(err)
				}
			}
			f, err := root.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
			if err != nil {
				cleanup()
				return nil, rootErr(err)
			}
			_, err = io.CopyBuffer(f, io.LimitReader(tr, h.Size), buf)
			cerr := f.Close()
			if err == nil {
				err = cerr
			}
			if err != nil {
				cleanup()
				return nil, err
			}
			if !h.ModTime.IsZero() {
				root.Chtimes(target, time.Now(), h.ModTime)
			}
		default:
			// Enlaces, dispositivos y demás: no se aceptan.
		}
		if ctx.Err() != nil {
			cleanup()
			return nil, ctx.Err()
		}
	}

	// Todo llegó: se colocan con su nombre final.
	if v, _ := m.View(ctx, s.ID); v != nil {
		online = v.State != "offline"
	}
	res := &ReceiveResult{Names: []string{}, Skipped: []string{}, Effects: []Effect{}}
	jars := 0
	for _, top := range order {
		tmp := tmps[top]
		name := top
		to := path.Join(dest, name)
		var old string
		if _, err := root.Lstat(to); err == nil {
			switch req.Conflict {
			case "skip":
				root.RemoveAll(tmp)
				delete(tmps, top)
				res.Skipped = append(res.Skipped, name)
				continue
			case "replace":
				if err := m.guardWrite(s, to, online, true); err != nil {
					cleanup()
					return nil, err
				}
				old = path.Join(dest, "."+name+".uc-old-"+newID())
				if err := root.Rename(to, old); err != nil {
					cleanup()
					return nil, fmt.Errorf("%s: %w", name, rootErr(err))
				}
			default:
				name = freeName(root, dest, name, false)
				to = path.Join(dest, name)
			}
		}
		if err := root.Rename(tmp, to); err != nil {
			if old != "" {
				root.Rename(old, to)
			}
			cleanup()
			return nil, fmt.Errorf("%s: %w", name, rootErr(err))
		}
		delete(tmps, top)
		if old != "" {
			root.RemoveAll(old)
		}
		res.Names = append(res.Names, name)
		if _, _, ok := pluginJarPath(to); ok {
			jars++
		}
	}
	if jars > 0 && online {
		res.Effects = append(res.Effects, pluginFx("restart", fmt.Sprintf("Los .jar recibidos en plugins/ se cargan al reiniciar %s.", s.Name)))
	}
	for _, n := range res.Names {
		m.noteChange(s.ID, path.Join(dest, n), res.Effects)
	}
	m.Audit(by, "file.receive", s.Name, fmt.Sprintf("%d elementos → /%s", len(res.Names), dest))
	return res, nil
}
