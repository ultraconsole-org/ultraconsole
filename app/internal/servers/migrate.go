package servers

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ultraconsole/internal/mc"
)

// Migrar: el servidor entero pasa a otra máquina. El origen se apaga y empaqueta su carpeta (tar sin comprimir,
// solo carpetas y archivos normales, sin .git ni .ultraconsole) y, si se pide, sus workflows, respaldos e
// historial de configuración. El destino lo recibe como un servidor nuevo, con su propio nombre y puerto, y lo
// enciende. El panel une los dos extremos; las rutas de este archivo solo las llama el panel.

type MigrateOpts struct {
	Workflows bool `json:"workflows"`
	Backups   bool `json:"backups"`
	History   bool `json:"history"`
}

// MigrateRecord: lo que el destino necesita para dar de alta el servidor.
type MigrateRecord struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Software  string          `json:"software"`
	Version   string          `json:"version"`
	Build     string          `json:"build"`
	Jar       string          `json:"jar"`
	Java      int             `json:"java"`
	RAMMB     int             `json:"ramMB"`
	Port      int             `json:"port"`
	Flags     []string        `json:"flags"`
	Autostart bool            `json:"autostart"`
	Meta      json.RawMessage `json:"meta"`
}

type MigrateSource struct {
	Record       MigrateRecord `json:"record"`
	Dir          string        `json:"dir"`
	Bytes        int64         `json:"bytes"`
	Online       bool          `json:"online"`
	Workflows    int           `json:"workflows"`
	WorkflowSize int64         `json:"workflowBytes"`
	Backups      int           `json:"backups"`
	BackupBytes  int64         `json:"backupBytes"`
	History      bool          `json:"history"`
	HistoryBytes int64         `json:"historyBytes"`
}

// Total: lo que viaja con las opciones elegidas.
func (s *MigrateSource) Total(o MigrateOpts) int64 {
	n := s.Bytes
	if o.Workflows {
		n += s.WorkflowSize
	}
	if o.Backups {
		n += s.BackupBytes
	}
	if o.History {
		n += s.HistoryBytes
	}
	return n
}

type MigrateDest struct {
	Dir      string `json:"dir"`
	Free     int64  `json:"free"`
	Port     int    `json:"port"`
	PortNote string `json:"portNote,omitempty"` // el puerto pedido estaba ocupado: se sugiere Port
}

type MigrateRecv struct {
	Name   string        `json:"name"`
	Port   int           `json:"port"`
	Bytes  int64         `json:"bytes"`
	From   string        `json:"from"`
	Record MigrateRecord `json:"record"`
}

type MigrateDone struct {
	Remove  bool `json:"remove"`  // quitar el original del panel
	Files   bool `json:"files"`   // y borrar su carpeta
	Restart bool `json:"restart"` // la migración falló: volver a encenderlo
}

func migratable(s *Server) error {
	if s.Control != "manage" || s.Status != "ready" {
		return bad("status", "Solo se migran servidores instalados y administrados por el panel.")
	}
	if len(netsOf(s)) > 0 {
		return bad("net", "Está en una red. Sácalo de la red antes de migrarlo y vuelve a agregarlo desde la otra máquina.")
	}
	if s.Kind == "proxy" {
		if net, ok := readNet(s.Meta); ok && len(net.Backends) > 0 {
			return bad("net", "Este proxy tiene servidores en su red. Sácalos antes de migrarlo.")
		}
	}
	return nil
}

// skipServerEntry: lo que no viaja de la carpeta del servidor.
func skipServerEntry(d fs.DirEntry) bool {
	n := strings.ToLower(d.Name())
	return hiddenNames[n] || n == "session.lock" || d.Type()&fs.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular())
}

func treeSize(dir string, skip func(fs.DirEntry) bool) int64 {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0
	}
	defer root.Close()
	var n int64
	fs.WalkDir(root.FS(), ".", func(q string, d fs.DirEntry, err error) error {
		if err != nil || q == "." {
			return nil
		}
		if skip != nil && skip(d) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if i, err := d.Info(); err == nil && d.Type().IsRegular() {
			n += i.Size()
		}
		return nil
	})
	return n
}

// MigrateInfo cuenta lo que viajaría, sin tocar nada.
func (m *Manager) MigrateInfo(ctx context.Context, id string) (*MigrateSource, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := migratable(s); err != nil {
		return nil, err
	}
	out := &MigrateSource{
		Record: MigrateRecord{ID: s.ID, Name: s.Name, Kind: s.Kind, Software: s.Software, Version: s.Version, Build: s.Build, Jar: s.Jar,
			Java: s.Java, RAMMB: s.RAMMB, Port: s.Port, Flags: s.Flags, Autostart: s.Autostart, Meta: s.Meta},
		Dir:   s.Dir,
		Bytes: treeSize(s.Dir, skipServerEntry),
	}
	if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
		out.Online = true
	}
	if b, err := os.ReadFile(m.wfPath(id)); err == nil {
		var f struct {
			Workflows []json.RawMessage `json:"workflows"`
		}
		json.Unmarshal(b, &f)
		out.Workflows, out.WorkflowSize = len(f.Workflows), int64(len(b))
	}
	for _, b := range m.listBackups(id) {
		out.Backups++
		out.BackupBytes += b.Size
	}
	if exists(filepath.Join(m.historyRepo(id), "HEAD")) {
		out.History, out.HistoryBytes = true, treeSize(m.historyRepo(id), nil)
	}
	return out, nil
}

// WriteMigration apaga el servidor (si estaba encendido) y escribe el paquete en w.
func (m *Manager) WriteMigration(ctx context.Context, id string, o MigrateOpts, w io.Writer) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := migratable(s); err != nil {
		return err
	}
	m.setBusy(id, true)
	defer m.setBusy(id, false)
	if v, _ := m.View(ctx, s.ID); v != nil && v.State != "offline" {
		if err := m.Units.StopWait(ctx, id); err != nil {
			return fmt.Errorf("no se pudo apagar %s: %w", s.Name, err)
		}
	}
	release := m.shared(id, func() {})
	defer release()

	tw := tar.NewWriter(w)
	buf := make([]byte, 256<<10)
	addTree := func(dir, prefix string, skip func(fs.DirEntry) bool) error {
		root, err := os.OpenRoot(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer root.Close()
		return fs.WalkDir(root.FS(), ".", func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if q == "." {
				return nil
			}
			if (skip != nil && skip(d)) || d.Type()&fs.ModeSymlink != 0 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			name := prefix + "/" + q
			if d.IsDir() {
				return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o750, ModTime: info.ModTime()})
			}
			if !d.Type().IsRegular() {
				return nil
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
			mode := int64(0o640)
			if st.Mode()&0o111 != 0 {
				mode = 0o750
			}
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
				return err
			}
			_, err = io.CopyBuffer(tw, io.LimitReader(f, st.Size()), buf)
			return err
		})
	}
	if err := addTree(s.Dir, "server", skipServerEntry); err != nil {
		return fmt.Errorf("carpeta del servidor: %w", rootErr(err))
	}
	if o.Workflows {
		if b, err := os.ReadFile(m.wfPath(id)); err == nil {
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "workflows.json", Mode: 0o640, Size: int64(len(b)), ModTime: time.Now()}); err != nil {
				return err
			}
			if _, err := tw.Write(b); err != nil {
				return err
			}
		}
	}
	if o.Backups {
		// Solo los archivos de primer nivel: cada respaldo y su ficha .json.
		if err := addTree(m.backupDir(id), "backups", func(d fs.DirEntry) bool { return d.IsDir() }); err != nil {
			return fmt.Errorf("respaldos: %w", err)
		}
	}
	if o.History {
		if err := addTree(m.historyRepo(id), "history", nil); err != nil {
			return fmt.Errorf("historial: %w", err)
		}
	}
	return tw.Close()
}

// MigrateDestCheck: en esta máquina, ¿cabe un servidor con ese nombre y puerto? Si el puerto está ocupado
// se sugiere el siguiente libre.
func (m *Manager) MigrateDestCheck(ctx context.Context, name string, port int) (*MigrateDest, error) {
	name = strings.TrimSpace(name)
	if err := m.CheckName(ctx, name, ""); err != nil {
		return nil, err
	}
	out := &MigrateDest{Dir: filepath.Join(m.Cfg.ServersDir, Slug(name)), Free: freeBytes(m.Cfg.ServersDir), Port: port}
	if err := m.CheckPort(ctx, port, ""); err != nil {
		var ue *UserError
		if !errors.As(err, &ue) {
			return nil, err
		}
		from := port
		if from < 1024 || from > 65535 {
			from = 25565
		}
		out.Port, out.PortNote = m.FreePort(ctx, from), ue.Error()
	}
	return out, nil
}

// ReceiveMigration da de alta el servidor (instalándose) y escribe lo que llega. Si algo falla no queda nada.
func (m *Manager) ReceiveMigration(ctx context.Context, req MigrateRecv, r io.Reader, by string) (*Server, error) {
	rec := req.Record
	if rec.Kind != "server" && rec.Kind != "proxy" {
		return nil, bad("kind", "Tipo de servidor no válido.")
	}
	name := strings.TrimSpace(req.Name)
	if err := m.CheckName(ctx, name, ""); err != nil {
		return nil, err
	}
	if err := m.CheckPort(ctx, req.Port, ""); err != nil {
		return nil, err
	}
	if free := freeBytes(m.Cfg.ServersDir); free > 0 && req.Bytes+(512<<20) > free {
		return nil, bad("dest", "No hay espacio: el servidor ocupa %s y quedan %s libres.", humanBytes(req.Bytes), humanBytes(free))
	}
	nid := Slug(name)
	dst := &Server{
		ID: nid, Name: name, Kind: rec.Kind, Software: rec.Software, Version: rec.Version, Build: rec.Build,
		Dir: filepath.Join(m.Cfg.ServersDir, nid), Jar: rec.Jar, Java: rec.Java, RAMMB: rec.RAMMB, Port: req.Port,
		Flags: rec.Flags, Autostart: rec.Autostart, Control: "manage", Status: "installing", Origin: "created", CreatedBy: by,
	}
	if dst.Flags == nil {
		dst.Flags = []string{}
	}
	setup := map[string]any{}
	var sm struct {
		Setup map[string]any `json:"setup"`
	}
	json.Unmarshal(rec.Meta, &sm)
	for k, v := range sm.Setup {
		setup[k] = v
	}
	setup["origin"] = "created"
	setup["migratedFrom"] = clip(req.From, 80)
	dst.Meta = MergeMeta(rec.Meta, map[string]any{"setup": setup, "behind": nil, "bind": nil, "nets": nil})
	if err := m.Reg.Insert(ctx, dst); err != nil {
		return nil, err
	}
	m.setBusy(nid, true)
	defer m.setBusy(nid, false)
	if err := m.receiveMigration(ctx, dst, req.Bytes, r); err != nil {
		m.dropMigration(ctx, dst)
		return nil, err
	}
	m.Audit(by, "server.migrate.in", dst.Name, req.From)
	return dst, nil
}

func (m *Manager) dropMigration(ctx context.Context, s *Server) {
	m.Reg.Delete(ctx, s.ID)
	if m.inServersDir(s.Dir) && filepath.Clean(s.Dir) != filepath.Clean(m.Cfg.ServersDir) {
		os.RemoveAll(s.Dir)
	}
	os.RemoveAll(m.backupDir(s.ID))
	os.RemoveAll(m.historyRepo(s.ID))
	m.wfDrop(s.ID)
	os.Remove(m.wfPath(s.ID))
}

func (m *Manager) receiveMigration(ctx context.Context, dst *Server, total int64, r io.Reader) error {
	roots := map[string]*os.Root{}
	defer func() {
		for _, x := range roots {
			x.Close()
		}
	}()
	rootFor := func(top string) (*os.Root, error) {
		if x := roots[top]; x != nil {
			return x, nil
		}
		dir := map[string]string{"server": dst.Dir, "backups": m.backupDir(dst.ID), "history": m.historyRepo(dst.ID)}[top]
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
		x, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		roots[top] = x
		return x, nil
	}
	if _, err := rootFor("server"); err != nil {
		return err
	}
	invalid := bad("pack", "El paquete trae una ruta no válida.")
	tr := tar.NewReader(r)
	var written int64
	buf := make([]byte, 256<<10)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("la copia se cortó: %w", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || path.IsAbs(name) || path.Clean(name) != name || strings.Contains(name, "\\") {
			return invalid
		}
		parts := strings.Split(name, "/")
		for _, p := range parts {
			if p == ".." || p == "." || p == "" {
				return invalid
			}
		}
		if h.Typeflag == tar.TypeReg {
			if h.Size < 0 {
				return bad("pack", "El paquete está dañado.")
			}
			if written += h.Size; total > 0 && written > total+(64<<20) {
				return bad("pack", "Llegó más de lo anunciado: se canceló.")
			}
		} else if h.Typeflag != tar.TypeDir {
			continue // enlaces, dispositivos y demás: no se aceptan
		}
		top, rest := parts[0], strings.Join(parts[1:], "/")
		switch top {
		case "workflows.json":
			if len(parts) != 1 || h.Typeflag != tar.TypeReg || h.Size > 16<<20 {
				return invalid
			}
			b, err := io.ReadAll(io.LimitReader(tr, h.Size))
			if err != nil {
				return err
			}
			if !json.Valid(b) {
				return bad("pack", "Los workflows llegaron dañados.")
			}
			p := m.wfPath(dst.ID)
			os.MkdirAll(filepath.Dir(p), 0o750)
			if err := os.WriteFile(p, b, 0o640); err != nil {
				return err
			}
			continue
		case "server":
			for _, p := range parts[1:] {
				if hiddenNames[strings.ToLower(p)] {
					rest = ""
				}
			}
		case "backups":
			if len(parts) != 2 || h.Typeflag != tar.TypeReg || validName(parts[1]) != nil {
				return invalid
			}
		case "history":
		default:
			return invalid
		}
		if rest == "" {
			continue
		}
		root, err := rootFor(top)
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeDir {
			if err := root.MkdirAll(rest, 0o750); err != nil {
				return rootErr(err)
			}
			continue
		}
		if d := path.Dir(rest); d != "." {
			if err := root.MkdirAll(d, 0o750); err != nil {
				return rootErr(err)
			}
		}
		mode := fs.FileMode(0o640)
		if h.Mode&0o111 != 0 {
			mode = 0o750
		}
		f, err := root.OpenFile(rest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return rootErr(err)
		}
		_, err = io.CopyBuffer(f, io.LimitReader(tr, h.Size), buf)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		if !h.ModTime.IsZero() {
			root.Chtimes(rest, time.Now(), h.ModTime)
		}
	}

	// El puerto de esta máquina.
	if dst.Kind == "proxy" {
		a, err := mc.ReadProxyAdvanced(dst.Dir, dst.Software)
		if err != nil {
			return fmt.Errorf("no se pudo leer la configuración del proxy: %w", err)
		}
		a.Port = dst.Port
		return mc.WriteProxyAdvanced(dst.Dir, dst.Software, a)
	}
	p, err := mc.ReadProps(filepath.Join(dst.Dir, "server.properties"))
	if err != nil {
		p = mc.ParseProps("")
	}
	p.Set("server-port", strconv.Itoa(dst.Port))
	return p.Write(filepath.Join(dst.Dir, "server.properties"))
}

// FinishMigration instala Java si hace falta, crea el servicio y enciende. ready dice si el servidor quedó
// dado de alta (aunque no haya arrancado): si no, hay que deshacer la llegada con AbortMigration.
func (m *Manager) FinishMigration(ctx context.Context, id string) (ready bool, err error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if s.Status != "installing" {
		return false, bad("status", "Ese servidor no está llegando de otra máquina.")
	}
	m.setBusy(id, true)
	defer m.setBusy(id, false)
	job := m.Jobs.New("migrate-in", id, "Llegando de otra máquina")
	job.Plan(Stage{Key: "java", Label: fmt.Sprintf("Java %d", s.Java)}, Stage{Key: "units", Label: "Servicio del servidor"}, Stage{Key: "boot", Label: "Arranque"})
	bin, err := m.stageJava(ctx, job, "java", s.Java)
	if err == nil {
		err = m.installAndBoot(ctx, job, s, bin, true)
	}
	m.finishJob(job, s, err, map[string]any{"port": s.Port})
	cur, gerr := m.Reg.Get(ctx, id)
	return gerr == nil && cur.Status == "ready", err
}

// AbortMigration deshace una llegada que no terminó. Nunca toca un servidor que ya quedó dado de alta.
func (m *Manager) AbortMigration(ctx context.Context, id string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil
	}
	var sm struct {
		Setup struct {
			MigratedFrom string `json:"migratedFrom"`
		} `json:"setup"`
	}
	json.Unmarshal(s.Meta, &sm)
	if s.Status == "ready" || !createdByPanel(s.Meta) || sm.Setup.MigratedFrom == "" {
		return bad("status", "Ese servidor no está llegando de otra máquina.")
	}
	m.Units.RemoveUnits(ctx, id)
	m.dropMigration(ctx, s)
	return nil
}

// FinishSource cierra la migración en el origen: si salió bien, deja de arrancar solo (o se quita del panel,
// con sus archivos intactos); si falló, se vuelve a encender si estaba encendido.
func (m *Manager) FinishSource(ctx context.Context, id string, d MigrateDone, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if d.Restart {
		return m.Units.Start(ctx, id)
	}
	if d.Remove || d.Files {
		return m.Remove(ctx, id, d.Files, by)
	}
	if s.Autostart {
		s.Autostart = false
		if err := m.Reg.Save(ctx, s); err != nil {
			return err
		}
		return m.Units.WriteUnits(ctx, s, m.Java.Bin(s.Java))
	}
	return nil
}
