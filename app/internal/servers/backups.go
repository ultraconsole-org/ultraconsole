package servers

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Respaldos de un servidor: un archivo (.zip o .tar.gz) por respaldo en data_dir/backups/<servidor>/
// y al lado un .json con qué partes trae, para poder restaurar solo algunas.
// Dentro del archivo las rutas son relativas a la carpeta del servidor (world/region/…, server.properties…).

type BackupSource struct {
	ID     string   `json:"id"`
	Label  string   `json:"label"`
	Group  string   `json:"group"` // worlds, server, other
	Detail string   `json:"detail,omitempty"`
	Size   int64    `json:"size"`
	Paths  []string `json:"paths"`
	folder string   // carpeta del mundo, para traducir los IDs viejos (w:<carpeta>)
}

type BackupItem struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Paths []string `json:"paths"`
}

type Backup struct {
	ID      string       `json:"id"`
	File    string       `json:"file"`
	Created int64        `json:"created"` // ms
	Kind    string       `json:"kind"`    // manual, auto, pre
	Note    string       `json:"note,omitempty"`
	Items   []BackupItem `json:"items"`
	Size    int64        `json:"size"`
	Secs    int          `json:"secs"`
	Format  string       `json:"format"` // zip, tar.gz
}

type BackupPlan struct {
	Every int      `json:"every"` // horas; 0 = apagado
	Items []string `json:"items"`
	Keep  int      `json:"keep"`
}

type BackupsView struct {
	Backups []Backup       `json:"backups"`
	Sources []BackupSource `json:"sources"`
	Plan    BackupPlan     `json:"plan"`
	Next    int64          `json:"next,omitempty"`
	Used    int64          `json:"used"`
	FreeB   int64          `json:"free"`
	Dir     string         `json:"dir"`
	Jobs    []RunningJob   `json:"jobs"`
}

/* ---------- Qué se puede respaldar ---------- */

func walkSize(root string) int64 {
	var total int64
	deadline := time.Now().Add(3 * time.Second)
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || time.Now().After(deadline) {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			if i, err := d.Info(); err == nil {
				total += i.Size()
			}
		}
		return nil
	})
	return total
}

// cleanRel valida una ruta relativa a la carpeta del servidor.
func cleanRel(p string) (string, bool) {
	p = path.Clean(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(p)), "/"))
	if p == "." || p == "" || strings.HasPrefix(p, "../") || p == ".." || strings.HasPrefix(p, metaDir) {
		return "", false
	}
	return p, true
}

func (m *Manager) backupSources(ctx context.Context, s *Server) []BackupSource {
	var out []BackupSource
	sizeOf := func(paths []string) int64 {
		var t int64
		for _, p := range paths {
			t += walkSize(filepath.Join(s.Dir, filepath.FromSlash(p)))
		}
		return t
	}
	if s.Kind == "server" {
		if wv, err := m.Worlds(ctx, s.ID); err == nil {
			parts := worldParts(s.Dir, wv.Worlds)
			for _, w := range wv.Worlds {
				ps := parts[w.ID]
				if len(ps) == 0 {
					continue
				}
				detail := map[string]string{"overworld": "Overworld", "the_nether": "Nether", "the_end": "End"}[w.Dim]
				if detail == "" {
					detail = w.Key
				}
				if w.Main && w.Dim == "overworld" {
					detail += " · principal"
				}
				if !(len(ps) == 1 && (ps[0] == w.ID || ps[0] == w.Folder)) {
					detail += " · con level.dat y jugadores"
				}
				out = append(out, BackupSource{ID: "w:" + w.ID, Label: w.Name, Group: "worlds", Detail: detail, Paths: ps, folder: w.Folder})
			}
		}
	}
	ents, _ := os.ReadDir(s.Dir)
	var conf, jars []string
	worldDirs := map[string]bool{}
	for _, src := range out {
		worldDirs[strings.SplitN(src.folder, "/", 2)[0]] = true
	}
	for _, e := range ents {
		n := e.Name()
		if n == metaDir || worldDirs[n] {
			continue
		}
		switch {
		case e.Type().IsRegular() && strings.HasSuffix(n, ".jar"):
			jars = append(jars, n)
		case e.Type().IsRegular() && !strings.HasSuffix(n, ".log") && !strings.HasSuffix(n, ".uc-tmp"):
			conf = append(conf, n)
		case e.IsDir() && (n == "config" || n == "modules"):
			conf = append(conf, n)
		}
	}
	if len(conf) > 0 {
		d := strings.Join(conf, ", ")
		if len(d) > 70 {
			d = d[:67] + "…"
		}
		out = append(out, BackupSource{ID: "config", Label: "Configuración", Group: "server", Detail: d, Paths: conf})
	}
	if len(jars) > 0 {
		out = append(out, BackupSource{ID: "jar", Label: "Programa del servidor", Group: "server", Detail: strings.Join(jars, ", "), Paths: jars})
	}
	if pe, err := os.ReadDir(filepath.Join(s.Dir, "plugins")); err == nil {
		var pj, pd []string
		for _, e := range pe {
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".jar") {
				pj = append(pj, "plugins/"+e.Name())
			} else if e.IsDir() {
				pd = append(pd, "plugins/"+e.Name())
			}
		}
		if len(pj) > 0 {
			out = append(out, BackupSource{ID: "pjars", Label: "Plugins (.jar)", Group: "server", Detail: fmt.Sprintf("%d %s", len(pj), plural(len(pj), "archivo", "archivos")), Paths: pj})
		}
		if len(pd) > 0 {
			out = append(out, BackupSource{ID: "pdata", Label: "Datos de plugins", Group: "server", Detail: "plugins/*/", Paths: pd})
		}
	}
	if isDir(filepath.Join(s.Dir, "mods")) {
		out = append(out, BackupSource{ID: "mods", Label: "Mods", Group: "server", Detail: "mods/", Paths: []string{"mods"}})
	}
	var logs []string
	for _, d := range []string{"logs", "crash-reports"} {
		if isDir(filepath.Join(s.Dir, d)) {
			logs = append(logs, d)
		}
	}
	if len(logs) > 0 {
		out = append(out, BackupSource{ID: "logs", Label: "Registros", Group: "other", Detail: strings.Join(logs, "/, ") + "/", Paths: logs})
	}
	for i := range out {
		out[i].Size = sizeOf(out[i].Paths)
	}
	return out
}

// worldParts dice qué rutas cubre cada dimensión. Si la carpeta del mundo tiene una sola dimensión va entera;
// si tiene varias (world/DIM-1, world/dimensions/minecraft/the_nether…), cada una lleva solo su carpeta y la
// principal se queda con el resto: level.dat, jugadores, datapacks y sus propias regiones.
// Las dimensiones que todavía no existen en disco no aparecen.
func worldParts(dir string, ws []WorldInfo) map[string][]string {
	groups := map[string][]WorldInfo{}
	var order []string
	for _, w := range ws {
		if !isDir(filepath.Join(dir, filepath.FromSlash(w.ID))) {
			continue
		}
		if _, ok := groups[w.Folder]; !ok {
			order = append(order, w.Folder)
		}
		groups[w.Folder] = append(groups[w.Folder], w)
	}
	out := map[string][]string{}
	for _, f := range order {
		g := groups[f]
		if len(g) == 1 {
			out[g[0].ID] = []string{f}
			continue
		}
		base := 0
		for i, w := range g {
			if w.ID == f || strings.HasSuffix(w.ID, "/dimensions/minecraft/overworld") {
				base = i
				break
			}
		}
		claimed := map[string]bool{}
		for i, w := range g {
			if i != base {
				claimed[w.ID] = true
				out[w.ID] = []string{w.ID}
			}
		}
		var ps []string
		ents, _ := os.ReadDir(filepath.Join(dir, filepath.FromSlash(f)))
		for _, e := range ents {
			n, p := e.Name(), f+"/"+e.Name()
			switch {
			case n == "session.lock" || claimed[p]:
			case n == "dimensions" && e.IsDir():
				nss, _ := os.ReadDir(filepath.Join(dir, filepath.FromSlash(p)))
				for _, ns := range nss {
					q := p + "/" + ns.Name()
					if !ns.IsDir() {
						ps = append(ps, q)
						continue
					}
					ds, _ := os.ReadDir(filepath.Join(dir, filepath.FromSlash(q)))
					for _, d := range ds {
						if r := q + "/" + d.Name(); !claimed[r] {
							ps = append(ps, r)
						}
					}
				}
			default:
				ps = append(ps, p)
			}
		}
		out[g[base].ID] = ps
	}
	return out
}

// expandIDs traduce los IDs de antes (w:<carpeta>, que copiaba el mundo entero) a todas sus dimensiones de ahora.
func expandIDs(srcs []BackupSource, ids []string) []string {
	known := map[string]bool{}
	for _, s := range srcs {
		known[s.ID] = true
	}
	var out []string
	seen := map[string]bool{}
	push := func(id string) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range ids {
		if known[id] || !strings.HasPrefix(id, "w:") {
			push(id)
			continue
		}
		for _, s := range srcs {
			if s.folder == strings.TrimPrefix(id, "w:") {
				push(s.ID)
			}
		}
	}
	return out
}

/* ---------- Lista ---------- */

func (m *Manager) Backups(ctx context.Context, id string) (*BackupsView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	dir := m.backupDir(id)
	v := &BackupsView{Backups: m.listBackups(id), Sources: m.backupSources(ctx, s), Plan: backupPlan(s.Meta), Dir: dir}
	v.Plan.Items = expandIDs(v.Sources, v.Plan.Items)
	v.Jobs = m.Jobs.Running(id, "backup", "restore")
	// Los respaldos que traen la carpeta entera de un mundo con varias dimensiones lo dicen en el nombre.
	for i := range v.Backups {
		for j, it := range v.Backups[i].Items {
			if len(it.Paths) != 1 || it.Label != it.Paths[0] {
				continue
			}
			d := filepath.Join(s.Dir, filepath.FromSlash(it.Paths[0]))
			if isDir(filepath.Join(d, "dimensions")) || isDir(filepath.Join(d, "DIM-1")) || isDir(filepath.Join(d, "DIM1")) {
				v.Backups[i].Items[j].Label = it.Label + " · todas las dimensiones"
			}
		}
	}
	if v.Plan.Items == nil {
		v.Plan.Items = []string{}
	}
	for _, b := range v.Backups {
		v.Used += b.Size
	}
	v.FreeB = freeBytes(m.Cfg.DataDir)
	if v.Plan.Every > 0 {
		v.Next = m.nextAuto(id, v.Plan).UnixMilli()
	}
	return v, nil
}

func (m *Manager) listBackups(id string) []Backup {
	dir := m.backupDir(id)
	ents, _ := os.ReadDir(dir)
	out := []Backup{}
	have := map[string]bool{}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var b Backup
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil || json.Unmarshal(raw, &b) != nil {
			continue
		}
		st, err := os.Stat(filepath.Join(dir, b.File))
		if err != nil {
			continue
		}
		b.Size = st.Size()
		have[b.File] = true
		out = append(out, b)
	}
	// Respaldos de mundo hechos desde Mundos antes de que existiera el .json: <carpeta>-<fecha>.zip.
	for _, e := range ents {
		n := e.Name()
		if !strings.HasSuffix(n, ".zip") || have[n] {
			continue
		}
		i, err := e.Info()
		if err != nil {
			continue
		}
		folder := strings.TrimSuffix(n, ".zip")
		if k := strings.LastIndex(folder, "-20"); k > 0 {
			folder = folder[:k]
		}
		out = append(out, Backup{ID: strings.TrimSuffix(n, ".zip"), File: n, Created: i.ModTime().UnixMilli(), Kind: "manual", Note: "Desde Mundos", Format: "zip", Size: i.Size(),
			Items: []BackupItem{{ID: "w:" + folder, Label: folder, Paths: []string{folder}}}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

func (m *Manager) findBackup(id, bid string) (*Backup, error) {
	for _, b := range m.listBackups(id) {
		if b.ID == bid {
			return &b, nil
		}
	}
	return nil, bad("backup", "Ese respaldo ya no existe.")
}

/* ---------- Crear ---------- */

type BackupReq struct {
	Items  []string `json:"items"`
	Extra  []string `json:"extra"`
	Note   string   `json:"note"`
	Format string   `json:"format"`
	// All: toda la carpeta del servidor (sin lo oculto, como .git).
	All bool `json:"all"`
}

// newBackupID: 8 letras al azar. Es el nombre del archivo y lo que la interfaz muestra como #código.
func newBackupID(dir string) string {
	for {
		b := make([]byte, 4)
		rand.Read(b)
		id := hex.EncodeToString(b)
		if !exists(filepath.Join(dir, id+".json")) {
			return id
		}
	}
}

// BackupCode es el código corto de un respaldo; los de antes llevaban la fecha delante.
func BackupCode(id string) string {
	if strings.Contains(id, "_") {
		if k := strings.LastIndex(id, "-"); k >= 0 {
			return id[k+1:]
		}
	}
	return id
}

// resolveItems pasa lo elegido en la interfaz a rutas que existen.
func (m *Manager) resolveItems(ctx context.Context, s *Server, ids, extra []string) ([]BackupItem, error) {
	srcs := m.backupSources(ctx, s)
	var items []BackupItem
	for _, id := range expandIDs(srcs, ids) {
		for _, src := range srcs {
			if src.ID == id {
				items = append(items, BackupItem{ID: src.ID, Label: src.Label, Paths: src.Paths})
			}
		}
	}
	for _, x := range extra {
		p, ok := cleanRel(x)
		if !ok {
			return nil, bad("extra", "La ruta %q no es válida.", x)
		}
		if !exists(filepath.Join(s.Dir, filepath.FromSlash(p))) {
			return nil, bad("extra", "No existe %s en la carpeta del servidor.", p)
		}
		items = append(items, BackupItem{ID: "x:" + p, Label: p, Paths: []string{p}})
	}
	if len(items) == 0 {
		return nil, bad("items", "Elige qué respaldar.")
	}
	return items, nil
}

// CreateBackup arranca un respaldo en segundo plano y devuelve el trabajo para seguirlo.
func (m *Manager) CreateBackup(ctx context.Context, id string, req BackupReq, kind, by string) (*Job, error) {
	return m.startBackup(ctx, context.Background(), id, req, kind, by)
}

// startBackup es CreateBackup con un contexto para el trabajo en sí: si se corta, el respaldo se detiene
// y el archivo a medias se borra (lo usan los workflows con límite de tiempo).
func (m *Manager) startBackup(ctx, run context.Context, id string, req BackupReq, kind, by string) (*Job, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	var items []BackupItem
	if req.All {
		items, err = wholeServer(s.Dir)
	} else {
		items, err = m.resolveItems(ctx, s, req.Items, req.Extra)
	}
	if err != nil {
		return nil, err
	}
	if req.Format != "tar.gz" {
		req.Format = "zip"
	}
	v, _ := m.View(ctx, id)
	online := v != nil && v.State == "online" && s.Control == "manage"
	hasWorld := req.All
	for _, it := range items {
		hasWorld = hasWorld || strings.HasPrefix(it.ID, "w:")
	}
	job := m.Jobs.New("backup", id, "Respaldo de "+s.Name)
	var stages []Stage
	if online && hasWorld {
		stages = append(stages, Stage{Key: "flush", Label: "Guardar mundos a disco (save-off, save-all flush)"})
	}
	stages = append(stages, Stage{Key: "pack", Label: "Comprimir " + itemsSummary(items)})
	if online && hasWorld {
		stages = append(stages, Stage{Key: "resume", Label: "Reanudar el guardado (save-on)"})
	}
	job.Plan(stages...)
	m.setBusy(id, true)
	go func() {
		defer m.setBusy(id, false)
		defer m.shared(id, func() { job.Detail(stages[0].Key, "Esperando a que termine la restauración", 0) })()
		b, err := m.runBackup(run, job, s, items, req, kind, online && hasWorld)
		if err != nil {
			job.Fail(err)
			if kind == "manual" {
				m.Notify(context.Background(), id, "error", "No se pudo comprimir "+s.Name, err.Error(), "/respaldos", "")
			}
			return
		}
		if kind == "manual" {
			what := "Respaldo de " + s.Name + " listo"
			if req.All {
				what = s.Name + ".zip listo"
			}
			m.Notify(context.Background(), id, "ok", what, humanBytes(b.Size)+" · está en Respaldos", "/respaldos", "")
		}
		m.Audit(by, "backup.create", s.Name, b.File)
		job.Finish(map[string]any{"backup": b.ID, "size": b.Size})
	}()
	return job, nil
}

// wholeServer: lo de primer nivel de la carpeta, sin lo oculto (.git, .ultraconsole…).
func wholeServer(dir string) ([]BackupItem, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), ".") && (e.IsDir() || e.Type().IsRegular()) {
			paths = append(paths, e.Name())
		}
	}
	if len(paths) == 0 {
		return nil, bad("items", "La carpeta del servidor está vacía.")
	}
	return []BackupItem{{ID: "all", Label: "Servidor completo", Paths: paths}}, nil
}

func itemsSummary(items []BackupItem) string {
	var worlds, rest []string
	for _, it := range items {
		if strings.HasPrefix(it.ID, "w:") {
			worlds = append(worlds, it.Label)
		} else {
			rest = append(rest, strings.ToLower(it.Label))
		}
	}
	var parts []string
	if len(worlds) == 1 {
		parts = append(parts, worlds[0])
	} else if len(worlds) > 1 {
		parts = append(parts, fmt.Sprintf("%d mundos", len(worlds)))
	}
	return strings.Join(append(parts, rest...), " · ")
}

func (m *Manager) runBackup(ctx context.Context, job *Job, s *Server, items []BackupItem, req BackupReq, kind string, flush bool) (*Backup, error) {
	t0 := time.Now()
	dir := m.backupDir(s.ID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	release := func() {}
	if flush {
		job.Begin("flush", "")
		release = m.holdSaves(s)
		job.OK("flush", "")
	}
	resume := func() {
		if flush {
			job.Begin("resume", "")
			release()
			job.OK("resume", "")
		}
	}
	defer release()
	bid := newBackupID(dir)
	ext := ".zip"
	if req.Format == "tar.gz" {
		ext = ".tar.gz"
	}
	file := bid + ext
	dest := filepath.Join(dir, file)
	var total int64
	for _, it := range items {
		for _, p := range it.Paths {
			total += walkSize(filepath.Join(s.Dir, filepath.FromSlash(p)))
		}
	}
	job.Begin("pack", "")
	err := writeArchive(ctx, dest+".part", req.Format, s.Dir, items, func(done int64) { job.Detail("pack", MB(done, total), frac(done, total)) })
	resume()
	if err != nil {
		os.Remove(dest + ".part")
		return nil, err
	}
	if err := os.Rename(dest+".part", dest); err != nil {
		return nil, err
	}
	st, _ := os.Stat(dest)
	b := &Backup{ID: bid, File: file, Created: t0.UnixMilli(), Kind: kind, Note: strings.TrimSpace(req.Note), Items: items, Size: st.Size(), Secs: int(time.Since(t0).Seconds()), Format: req.Format}
	raw, _ := json.MarshalIndent(b, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, bid+".json"), raw, 0o640); err != nil {
		return nil, err
	}
	job.OK("pack", humanBytes(b.Size))
	return b, nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", n>>10)
}

type archiveWriter interface {
	add(name string, info fs.FileInfo, r io.Reader) error
	close() error
}

type zipW struct{ z *zip.Writer }

func (w zipW) add(name string, info fs.FileInfo, r io.Reader) error {
	h, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	h.Name, h.Method = name, zip.Deflate
	out, err := w.z.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, r)
	return err
}
func (w zipW) close() error { return w.z.Close() }

type tarW struct {
	t  *tar.Writer
	gz *gzip.Writer
}

func (w tarW) add(name string, info fs.FileInfo, r io.Reader) error {
	h, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	h.Name = name
	if err := w.t.WriteHeader(h); err != nil {
		return err
	}
	_, err = io.Copy(w.t, r)
	return err
}
func (w tarW) close() error {
	if err := w.t.Close(); err != nil {
		return err
	}
	return w.gz.Close()
}

type countR struct {
	ctx  context.Context
	r    io.Reader
	n    *int64
	tick func(int64)
	last time.Time
}

func (c *countR) Read(p []byte) (int, error) {
	if c.ctx != nil && c.ctx.Err() != nil {
		return 0, context.Cause(c.ctx)
	}
	n, err := c.r.Read(p)
	*c.n += int64(n)
	if time.Since(c.last) > 300*time.Millisecond {
		c.last = time.Now()
		c.tick(*c.n)
	}
	return n, err
}

func writeArchive(ctx context.Context, dest, format, root string, items []BackupItem, progress func(int64)) error {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	var aw archiveWriter
	if format == "tar.gz" {
		gz := gzip.NewWriter(f)
		aw = tarW{t: tar.NewWriter(gz), gz: gz}
	} else {
		aw = zipW{z: zip.NewWriter(f)}
	}
	var done int64
	for _, it := range items {
		for _, rel := range it.Paths {
			base := filepath.Join(root, filepath.FromSlash(rel))
			err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return context.Cause(ctx)
				}
				if err != nil {
					return nil // algo que desapareció mientras se copiaba
				}
				if !d.Type().IsRegular() || d.Name() == "session.lock" {
					return nil
				}
				r, err := filepath.Rel(root, p)
				if err != nil {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				src, err := os.Open(p)
				if err != nil {
					return nil
				}
				defer src.Close()
				return aw.add(filepath.ToSlash(r), info, &countR{r: src, n: &done, tick: progress, ctx: ctx})
			})
			if err != nil {
				aw.close()
				return err
			}
		}
	}
	if err := aw.close(); err != nil {
		return err
	}
	return f.Sync()
}

/* ---------- Restaurar ---------- */

// RestoreBackup: copia de lo actual, apaga, reemplaza lo elegido y vuelve a encender si estaba encendido.
func (m *Manager) RestoreBackup(ctx context.Context, id, bid string, ids []string, by string) (*Job, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	b, err := m.findBackup(id, bid)
	if err != nil {
		return nil, err
	}
	var items []BackupItem
	for _, it := range b.Items {
		for _, x := range ids {
			if it.ID == x {
				items = append(items, it)
			}
		}
	}
	if len(items) == 0 {
		return nil, bad("items", "Elige qué restaurar.")
	}
	v, _ := m.View(ctx, id)
	wasOn := v != nil && v.State != "offline"
	if wasOn && s.Control != "manage" {
		return nil, bad("state", "Apaga el servidor antes de restaurar: UltraConsole solo lo observa.")
	}
	job := m.Jobs.New("restore", id, "Restaurando "+s.Name)
	stages := []Stage{{Key: "safety", Label: "Copia de lo que hay ahora"}}
	if wasOn {
		stages = append(stages, Stage{Key: "stop", Label: "Apagando " + s.Name})
	}
	stages = append(stages, Stage{Key: "extract", Label: "Restaurando " + itemsSummary(items)})
	if wasOn {
		stages = append(stages, Stage{Key: "start", Label: "Encendiendo " + s.Name})
	}
	job.Plan(stages...)
	m.setBusy(id, true)
	go func() {
		defer m.setBusy(id, false)
		defer m.exclusive(id, func() { job.Detail("safety", "Esperando a que terminen los respaldos en curso", 0) })()
		ctx := context.Background()
		if v, _ := m.View(ctx, id); !wasOn && v != nil && v.State != "offline" {
			job.Fail(fmt.Errorf("%s se encendió mientras esperaba su turno; vuelve a restaurar", s.Name))
			return
		}
		err := m.runRestore(ctx, job, s, b, items, wasOn)
		if err != nil {
			job.Fail(err)
			return
		}
		m.Audit(by, "backup.restore", s.Name, b.File)
		job.Finish(nil)
	}()
	return job, nil
}

func (m *Manager) runRestore(ctx context.Context, job *Job, s *Server, b *Backup, items []BackupItem, wasOn bool) error {
	// Copia de seguridad de lo que se va a pisar (solo lo que existe).
	job.Begin("safety", "")
	var cur []BackupItem
	for _, it := range items {
		var ps []string
		for _, p := range it.Paths {
			if exists(filepath.Join(s.Dir, filepath.FromSlash(p))) {
				ps = append(ps, p)
			}
		}
		if len(ps) > 0 {
			cur = append(cur, BackupItem{ID: it.ID, Label: it.Label, Paths: ps})
		}
	}
	if len(cur) > 0 {
		pre, err := m.runBackup(ctx, job, s, cur, BackupReq{Format: "zip", Note: "Antes de restaurar #" + BackupCode(b.ID)}, "pre", false)
		if err != nil {
			return fmt.Errorf("no se pudo guardar la copia previa: %w", err)
		}
		job.OK("safety", humanBytes(pre.Size))
	} else {
		job.Skip("safety", "No había nada que guardar")
	}
	if wasOn {
		job.Begin("stop", "")
		m.Units.Stop(ctx, s.ID)
		for i := 0; i < 150; i++ {
			time.Sleep(time.Second)
			if v, _ := m.View(ctx, s.ID); v != nil && v.State == "offline" {
				break
			}
		}
		job.OK("stop", "")
	}
	job.Begin("extract", "")
	want := map[string]bool{}
	for _, it := range items {
		for _, p := range it.Paths {
			if rel, ok := cleanRel(p); ok {
				want[rel] = true
				os.RemoveAll(filepath.Join(s.Dir, filepath.FromSlash(rel)))
			}
		}
	}
	match := func(name string) bool {
		for p := range want {
			if name == p || strings.HasPrefix(name, p+"/") {
				return true
			}
		}
		return false
	}
	n, err := extractArchive(filepath.Join(m.backupDir(s.ID), b.File), b.Format, s.Dir, match)
	if err != nil {
		return err
	}
	job.OK("extract", fmt.Sprintf("%d archivos", n))
	if wasOn {
		job.Begin("start", "")
		if err := m.Units.Start(ctx, s.ID); err != nil {
			return err
		}
		job.OK("start", "")
	}
	return nil
}

func extractArchive(src, format, root string, match func(string) bool) (int, error) {
	n := 0
	write := func(name string, mode fs.FileMode, r io.Reader) error {
		rel, ok := cleanRel(name)
		if !ok || !match(rel) {
			return nil
		}
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm()|0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		n++
		return f.Close()
	}
	if format == "tar.gz" {
		f, err := os.Open(src)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return 0, err
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				return n, nil
			}
			if err != nil {
				return n, err
			}
			if h.Typeflag != tar.TypeReg {
				continue
			}
			if err := write(h.Name, fs.FileMode(h.Mode), tr); err != nil {
				return n, err
			}
		}
	}
	z, err := zip.OpenReader(src)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return n, err
		}
		err = write(f.Name, f.Mode(), r)
		r.Close()
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

/* ---------- Borrar y descargar ---------- */

func (m *Manager) DeleteBackup(ctx context.Context, id, bid, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	b, err := m.findBackup(id, bid)
	if err != nil {
		return err
	}
	dir := m.backupDir(id)
	if err := os.Remove(filepath.Join(dir, b.File)); err != nil {
		return err
	}
	os.Remove(filepath.Join(dir, b.ID+".json"))
	m.Audit(by, "backup.delete", s.Name, b.File)
	return nil
}

// BackupFile da la ruta del archivo para descargarlo.
func (m *Manager) BackupFile(ctx context.Context, id, bid string) (string, string, error) {
	if _, err := m.Reg.Get(ctx, id); err != nil {
		return "", "", err
	}
	b, err := m.findBackup(id, bid)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(m.backupDir(id), b.File), b.File, nil
}

/* ---------- Automáticos ---------- */

func backupPlan(meta json.RawMessage) BackupPlan {
	var m struct {
		P *BackupPlan `json:"backupPlan"`
	}
	json.Unmarshal(meta, &m)
	if m.P == nil {
		return BackupPlan{Keep: 7}
	}
	if m.P.Keep <= 0 {
		m.P.Keep = 7
	}
	return *m.P
}

func (m *Manager) SetBackupPlan(ctx context.Context, id string, p BackupPlan, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if p.Every < 0 || p.Every > 24*7 {
		return bad("every", "Elige cada cuántas horas.")
	}
	if p.Keep < 1 || p.Keep > 500 {
		return bad("keep", "Conserva entre 1 y 500 respaldos.")
	}
	if p.Every > 0 && len(p.Items) == 0 {
		return bad("items", "Elige qué respaldar.")
	}
	s.Meta = MergeMeta(s.Meta, map[string]any{"backupPlan": p})
	if err := m.Reg.Save(ctx, s); err != nil {
		return err
	}
	m.Audit(by, "backup.plan", s.Name, fmt.Sprintf("cada %d h, conserva %d", p.Every, p.Keep))
	return nil
}

// nextAuto: el siguiente automático toca `every` horas después del último automático.
func (m *Manager) nextAuto(id string, p BackupPlan) time.Time {
	var last int64
	for _, b := range m.listBackups(id) {
		if b.Kind == "auto" && b.Created > last {
			last = b.Created
		}
	}
	if last == 0 {
		return time.Now()
	}
	return time.UnixMilli(last).Add(time.Duration(p.Every) * time.Hour)
}

// autoBackups revisa cada minuto qué servidores tienen un respaldo automático pendiente y borra los viejos.
func (m *Manager) autoBackups(ctx context.Context) {
	tk := time.NewTicker(time.Minute)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		list, _ := m.Reg.List(ctx)
		for _, s := range list {
			p := backupPlan(s.Meta)
			if p.Every <= 0 || s.Status != "ready" || time.Now().Before(m.nextAuto(s.ID, p)) {
				continue
			}
			job, err := m.CreateBackup(ctx, s.ID, BackupReq{Items: p.Items, Format: "zip"}, "auto", "UltraConsole")
			if err != nil {
				continue // ocupado o sin nada que respaldar: se intenta en la próxima vuelta
			}
			go func(id string, keep int, job *Job) {
				for !job.Snapshot().Done {
					time.Sleep(5 * time.Second)
				}
				m.pruneAuto(id, keep)
			}(s.ID, p.Keep, job)
		}
	}
}

func (m *Manager) pruneAuto(id string, keep int) {
	n := 0
	for _, b := range m.listBackups(id) { // de más nuevo a más viejo
		if b.Kind != "auto" {
			continue
		}
		n++
		if n > keep {
			os.Remove(filepath.Join(m.backupDir(id), b.File))
			os.Remove(filepath.Join(m.backupDir(id), b.ID+".json"))
		}
	}
}

func freeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
