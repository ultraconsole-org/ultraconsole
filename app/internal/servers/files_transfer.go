package servers

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

// Transferir archivos y carpetas a otro servidor de esta máquina, como un scp interno: el panel copia de una
// carpeta a la otra sin pasar nada por el navegador. Valen las mismas reglas que al pegar: todo va por
// os.Root en los dos extremos (ninguna ruta sale de su carpeta, no se siguen enlaces, no se copian .git ni
// .ultraconsole), mover exige el origen apagado y no se escribe dentro de un mundo que está en uso.
// Al terminar de copiar, mover borra el original; si la copia falla, el original queda intacto.

type TransferReq struct {
	Paths []string `json:"paths"`
	To    string   `json:"to"`
	Dest  string   `json:"dest"`
	Move  bool     `json:"move"`
	// Conflict: qué hacer si el nombre ya existe en el destino: replace, keep (renombra) o skip.
	Conflict string `json:"conflict"`
}

type TransferCheck struct {
	Conflicts []string `json:"conflicts"`
	Bytes     int64    `json:"bytes"`
	Files     int      `json:"files"`
}

type transferPlan struct {
	src, dst         *Server
	srcRoot, dstRoot *os.Root
	srcs             []string
	dest             string
	srcOnline        bool
	dstOnline        bool
}

func (p *transferPlan) close() {
	if p.srcRoot != nil {
		p.srcRoot.Close()
	}
	if p.dstRoot != nil {
		p.dstRoot.Close()
	}
}

func (m *Manager) planTransfer(ctx context.Context, id string, req TransferReq) (*transferPlan, error) {
	if len(req.Paths) == 0 {
		return nil, bad("paths", "No hay nada que transferir.")
	}
	if len(req.Paths) > maxPasteItems {
		return nil, bad("paths", "Son demasiados elementos a la vez (máximo %d).", maxPasteItems)
	}
	if req.To == "" || req.To == id {
		return nil, bad("to", "Elige otro servidor.")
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
			return nil, bad("paths", "No se puede transferir la carpeta del servidor entera.")
		}
		if !seen[rel] {
			seen[rel] = true
			srcs = append(srcs, rel)
		}
	}
	p := &transferPlan{srcs: srcs, dest: dest}
	ok := false
	defer func() {
		if !ok {
			p.close()
		}
	}()
	if p.src, p.srcRoot, err = m.fileRoot(ctx, id); err != nil {
		return nil, err
	}
	if p.dst, p.dstRoot, err = m.fileRoot(ctx, req.To); err != nil {
		return nil, err
	}
	if p.dst.Control != "manage" || p.dst.Status != "ready" {
		return nil, bad("to", "%s no está disponible para recibir archivos.", p.dst.Name)
	}
	if p.src.Control != "manage" {
		return nil, ErrObserved
	}
	if v, _ := m.View(ctx, p.src.ID); v != nil && v.State != "offline" {
		p.srcOnline = true
	}
	if v, _ := m.View(ctx, p.dst.ID); v != nil && v.State != "offline" {
		p.dstOnline = true
	}
	if req.Move && p.srcOnline {
		return nil, bad("move", "Apaga %s para mover archivos. Copiar sí se puede con el servidor encendido.", p.src.Name)
	}
	if st, err := p.dstRoot.Stat(dest); err != nil || !st.IsDir() {
		return nil, bad("dest", "Esa carpeta de %s ya no existe.", p.dst.Name)
	}
	if err := m.guardWrite(p.dst, path.Join(dest, "x"), p.dstOnline, true); err != nil {
		return nil, err
	}
	for _, rel := range srcs {
		st, err := p.srcRoot.Lstat(rel)
		if err != nil {
			return nil, bad("paths", "%s ya no existe.", path.Base(rel))
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return nil, bad("paths", "%s es un enlace: los enlaces no se transfieren.", path.Base(rel))
		}
		if err := m.guardWrite(p.dst, path.Join(dest, path.Base(rel)), p.dstOnline, true); err != nil {
			return nil, err
		}
	}
	ok = true
	return p, nil
}

func (p *transferPlan) conflicts() []string {
	out := []string{}
	for _, rel := range p.srcs {
		if _, err := p.dstRoot.Lstat(path.Join(p.dest, path.Base(rel))); err == nil {
			out = append(out, path.Base(rel))
		}
	}
	return out
}

func (p *transferPlan) measure() (total int64, files int) {
	for _, rel := range p.srcs {
		fs.WalkDir(p.srcRoot.FS(), rel, func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && q != rel && hiddenNames[strings.ToLower(d.Name())] {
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
	return
}

// CheckTransfer dice qué nombres ya existen en el destino y cuánto ocupa lo elegido.
func (m *Manager) CheckTransfer(ctx context.Context, id string, req TransferReq) (*TransferCheck, error) {
	p, err := m.planTransfer(ctx, id, req)
	if err != nil {
		return nil, err
	}
	defer p.close()
	b, f := p.measure()
	return &TransferCheck{Conflicts: p.conflicts(), Bytes: b, Files: f}, nil
}

func (m *Manager) TransferFiles(ctx context.Context, id string, req TransferReq, by string) (*Job, error) {
	switch req.Conflict {
	case "", "replace", "keep", "skip":
	default:
		return nil, bad("conflict", "Opción no válida.")
	}
	p, err := m.planTransfer(ctx, id, req)
	if err != nil {
		return nil, err
	}
	if req.Conflict == "" && len(p.conflicts()) > 0 {
		p.close()
		return nil, bad("exists", "Ya hay elementos con el mismo nombre en %s.", p.dst.Name)
	}
	title := "Transfiriendo a " + p.dst.Name
	job := m.Jobs.New("files-transfer", id, title)
	job.Plan(Stage{Key: "transfer", Label: title})
	go func() {
		defer p.close()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
		defer cancel()
		res, err := m.runTransfer(ctx, job, p, req, by)
		if err != nil {
			job.Fail(err)
			return
		}
		job.Finish(res)
	}()
	return job, nil
}

func (m *Manager) runTransfer(ctx context.Context, job *Job, p *transferPlan, req TransferReq, by string) (map[string]any, error) {
	job.Begin("transfer", job.Title)
	// Los dos turnos se toman siempre en el mismo orden, para que dos transferencias cruzadas no se esperen.
	pair := []*Server{p.src, p.dst}
	if pair[1].ID < pair[0].ID {
		pair[0], pair[1] = pair[1], pair[0]
	}
	for _, s := range pair {
		release := m.shared(s.ID, func() { job.Detail("transfer", "Esperando a que termine una restauración en "+s.Name, 0) })
		defer release()
	}

	// El estado pudo cambiar mientras se esperaba.
	if v, _ := m.View(ctx, p.src.ID); req.Move && v != nil && v.State != "offline" {
		return nil, bad("move", "%s se encendió: apágalo para mover archivos.", p.src.Name)
	}
	if v, _ := m.View(ctx, p.dst.ID); v != nil {
		p.dstOnline = v.State != "offline"
	}
	if err := m.guardWrite(p.dst, path.Join(p.dest, "x"), p.dstOnline, true); err != nil {
		return nil, err
	}

	total, files := p.measure()
	if free := freeBytes(p.dst.Dir); free > 0 && total+(512<<20) > free {
		return nil, bad("dest", "No hay espacio: lo elegido ocupa %s y quedan %s libres.", humanBytes(total), humanBytes(free))
	}
	inWorld := false
	for _, rel := range p.srcs {
		if worldOf(p.src, rel) != "" {
			inWorld = true
		}
	}
	if inWorld && p.srcOnline {
		job.Detail("transfer", "Pausando el guardado del mundo en "+p.src.Name, 0)
		done := m.holdSaves(p.src)
		defer done()
	}

	var copied int64
	buf := make([]byte, 256<<10)
	last := time.Now()
	progress := func(n int64) {
		copied += n
		if time.Since(last) > 300*time.Millisecond {
			last = time.Now()
			job.Detail("transfer", MB(copied, total), frac(copied, total))
		}
	}
	copyFile := func(from, to string) error {
		in, err := p.srcRoot.Open(from)
		if err != nil {
			return err
		}
		defer in.Close()
		st, err := in.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return nil
		}
		out, err := p.dstRoot.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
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
	// copyItem copia rel del origen a to en el destino. Va primero a un nombre temporal y se renombra al
	// final, para que nunca quede a medias con el nombre definitivo.
	copyItem := func(rel, to string, dir bool) error {
		tmp := path.Join(path.Dir(to), "."+path.Base(to)+".uc-"+newID())
		var err error
		if !dir {
			err = copyFile(rel, tmp)
		} else {
			err = fs.WalkDir(p.srcRoot.FS(), rel, func(q string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				sub := strings.TrimPrefix(strings.TrimPrefix(q, rel), "/")
				target := tmp
				if sub != "" {
					target = path.Join(tmp, sub)
				}
				switch {
				case d.IsDir():
					if q != rel && hiddenNames[strings.ToLower(d.Name())] {
						return fs.SkipDir
					}
					return p.dstRoot.Mkdir(target, 0o750)
				case d.Type().IsRegular():
					return copyFile(q, target)
				}
				return nil // enlaces y archivos especiales no se copian
			})
		}
		if err != nil {
			p.dstRoot.RemoveAll(tmp)
			return err
		}
		if err := p.dstRoot.Rename(tmp, to); err != nil {
			p.dstRoot.RemoveAll(tmp)
			return err
		}
		return nil
	}

	names, skipped := []string{}, []string{}
	moved := []string{}
	jars := 0
	for _, rel := range p.srcs {
		st, err := p.srcRoot.Lstat(rel)
		if err != nil || st.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		name := path.Base(rel)
		to := path.Join(p.dest, name)
		var old string // lo que había con ese nombre, apartado hasta que la copia termine
		if _, err := p.dstRoot.Lstat(to); err == nil {
			switch req.Conflict {
			case "skip":
				skipped = append(skipped, name)
				continue
			case "replace":
				if err := m.guardWrite(p.dst, to, p.dstOnline, true); err != nil {
					return nil, err
				}
				old = path.Join(p.dest, "."+name+".uc-old-"+newID())
				if err := p.dstRoot.Rename(to, old); err != nil {
					return nil, fmt.Errorf("%s: %w", name, rootErr(err))
				}
			default:
				name = freeName(p.dstRoot, p.dest, name, false)
				to = path.Join(p.dest, name)
			}
		}
		if err := copyItem(rel, to, st.IsDir()); err != nil {
			if old != "" {
				p.dstRoot.Rename(old, to)
			}
			return nil, fmt.Errorf("%s: %w", path.Base(rel), rootErr(err))
		}
		if old != "" {
			p.dstRoot.RemoveAll(old)
		}
		names = append(names, name)
		moved = append(moved, rel)
		if _, _, ok := pluginJarPath(to); ok {
			jars++
		}
	}
	job.Detail("transfer", MB(copied, total), 1)

	// Mover: el original se borra solo cuando todo quedó copiado.
	if req.Move {
		for _, rel := range moved {
			if err := p.srcRoot.RemoveAll(rel); err != nil {
				m.Log.Warn("transferir: borrar original", "servidor", p.src.Name, "ruta", rel, "error", err)
			}
		}
	}

	fx := []Effect{}
	switch {
	case jars > 0 && p.dstOnline:
		fx = append(fx, pluginFx("restart", fmt.Sprintf("Los .jar transferidos a plugins/ se cargan al reiniciar %s.", p.dst.Name)))
	}
	for _, n := range names {
		m.noteChange(p.dst.ID, path.Join(p.dest, n), fx)
	}
	verb := "file.transfer"
	if req.Move {
		verb = "file.transfer.move"
	}
	m.Audit(by, verb, p.src.Name, fmt.Sprintf("%d elementos (%d archivos) → %s:/%s", len(names), files, p.dst.Name, p.dest))
	return map[string]any{"names": names, "skipped": skipped, "effects": fx, "to": p.dst.ID}, nil
}
