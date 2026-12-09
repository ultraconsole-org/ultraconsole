package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ultraconsole/internal/mc"
)

// Clonar: una copia del servidor con otro nombre y otro puerto. Queda apagada y fuera de cualquier red.
// La copia va por os.Root: no se siguen enlaces y no viajan .git ni .ultraconsole.

type CloneReq struct {
	Name string `json:"name"`
	Port int    `json:"port"`
}

func (m *Manager) Clone(ctx context.Context, id string, req CloneReq, by string) (*Job, error) {
	src, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if src.Kind != "server" {
		return nil, bad("kind", "Los proxies no se clonan: crea uno nuevo desde Servidores.")
	}
	if src.Control != "manage" || src.Status != "ready" {
		return nil, bad("status", "Solo se clonan servidores instalados y administrados por el panel.")
	}
	name := strings.TrimSpace(req.Name)
	if err := m.CheckName(ctx, name, ""); err != nil {
		return nil, err
	}
	if err := m.CheckPort(ctx, req.Port, ""); err != nil {
		return nil, err
	}
	nid := Slug(name)
	dst := &Server{
		ID: nid, Name: name, Kind: "server", Software: src.Software, Version: src.Version, Build: src.Build,
		Dir: filepath.Join(m.Cfg.ServersDir, nid), Jar: src.Jar, Java: src.Java, RAMMB: src.RAMMB, Port: req.Port,
		Flags: slices.Clone(src.Flags), Autostart: false, Control: "manage", Status: "installing", Origin: "created", CreatedBy: by,
	}
	setup := map[string]any{}
	var sm struct {
		Setup map[string]any `json:"setup"`
	}
	json.Unmarshal(src.Meta, &sm)
	for k, v := range sm.Setup {
		setup[k] = v
	}
	setup["origin"] = "created"
	setup["clonedFrom"] = src.Name
	dst.Meta = MergeMeta(src.Meta, map[string]any{"setup": setup, "behind": nil, "bind": nil, "nets": nil, "net": nil})
	if err := m.Reg.Insert(ctx, dst); err != nil {
		return nil, err
	}
	m.Audit(by, "server.clone", dst.Name, src.Name)

	job := m.Jobs.New("clone", nid, "Clonando "+src.Name)
	job.Plan(
		Stage{Key: "copy", Label: "Copiando los archivos de " + src.Name},
		Stage{Key: "config", Label: fmt.Sprintf("Puerto %d y fuera de la red", req.Port)},
		Stage{Key: "units", Label: "Servicio del servidor"},
		Stage{Key: "boot", Label: "Primer arranque"},
	)
	m.setBusy(nid, true)
	go func() {
		defer m.setBusy(nid, false)
		err := m.runClone(context.Background(), job, src, dst)
		m.finishJob(job, dst, err, map[string]any{"port": dst.Port})
		if err != nil {
			m.Notify(context.Background(), src.ID, "error", "No se pudo clonar "+src.Name, err.Error(), "/ajustes", "")
		} else {
			m.Notify(context.Background(), nid, "ok", dst.Name+" listo", "Copia de "+src.Name+" en el puerto "+fmt.Sprint(dst.Port)+". Está apagado.", "/", "")
		}
	}()
	return job, nil
}

func (m *Manager) runClone(ctx context.Context, job *Job, src, dst *Server) error {
	job.Begin("copy", "")
	if v, _ := m.View(ctx, src.ID); v != nil && v.State == "online" {
		// Con el servidor encendido, el mundo se escribe a disco y se deja de guardar mientras se copia.
		job.Detail("copy", "Guardando el mundo a disco", 0)
		release := m.holdSaves(src)
		defer release()
	}
	release := m.shared(src.ID, func() { job.Detail("copy", "Esperando a que termine una restauración", 0) })
	defer release()

	root, err := os.OpenRoot(src.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	fsys := root.FS()
	walk := func(fn func(p string, d fs.DirEntry) error) error {
		return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if p != "." && hiddenNames[strings.ToLower(d.Name())] {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.Name() == "session.lock" || (!d.IsDir() && !d.Type().IsRegular()) {
				return nil
			}
			return fn(p, d)
		})
	}
	var total, done int64
	walk(func(p string, d fs.DirEntry) error {
		if i, err := d.Info(); err == nil && !d.IsDir() {
			total += i.Size()
		}
		return nil
	})
	if err := os.MkdirAll(dst.Dir, 0o750); err != nil {
		return err
	}
	err = walk(func(p string, d fs.DirEntry) error {
		to := filepath.Join(dst.Dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(to, 0o750)
		}
		in, err := fsys.Open(p)
		if err != nil {
			return nil
		}
		defer in.Close()
		info, _ := d.Info()
		mode := fs.FileMode(0o640)
		if info != nil && info.Mode()&0o111 != 0 {
			mode = 0o750
		}
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, &countR{r: in, n: &done, tick: func(n int64) { job.Detail("copy", MB(n, total), frac(n, total)) }, ctx: ctx})
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err == nil && info != nil {
			os.Chtimes(to, time.Now(), info.ModTime())
		}
		return err
	})
	if err != nil {
		return err
	}
	job.OK("copy", humanBytes(done))

	job.Begin("config", "")
	if metaString(src.Meta, "behind") != "" {
		// Detrás de un proxy no verificaba cuentas ni aceptaba conexiones directas: la copia vuelve a ser independiente.
		if err := mc.LeaveProxy(dst.Dir, dst.Port, dst.Version); err != nil {
			return err
		}
		bg, _ := filepath.Glob(filepath.Join(dst.Dir, "plugins", "BungeeGuard*.jar"))
		for _, f := range bg {
			os.Remove(f)
		}
	} else {
		p, err := mc.ReadProps(filepath.Join(dst.Dir, "server.properties"))
		if err != nil {
			p = mc.ParseProps("")
		}
		p.Set("server-port", fmt.Sprint(dst.Port))
		if err := p.Write(filepath.Join(dst.Dir, "server.properties")); err != nil {
			return err
		}
	}
	job.OK("config", "")
	return m.installAndBoot(ctx, job, dst, m.Java.Bin(dst.Java), false)
}
