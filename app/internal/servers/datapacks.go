package servers

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ultraconsole/internal/mc"
)

// Datapacks del mundo principal (world/datapacks). Qué está activo y en qué orden vive en level.dat
// (Data.DataPacks.Enabled / Disabled). Con el servidor encendido se lee y se cambia con /datapack, que ya
// recarga; con el servidor apagado se escribe level.dat directamente. Para volver a leer los archivos se usa
// minecraft:reload: en Paper, Purpur y Spigot "/reload" a secas es el de Bukkit, que recarga los plugins.

const (
	maxDatapackBytes = 512 << 20
	maxDatapackFiles = 100_000
)

type PackInfo struct {
	ID      string `json:"id"`   // como lo nombra Minecraft: vanilla, file/mi-pack.zip
	Name    string `json:"name"` // para mostrar
	Desc    string `json:"desc"`
	Format  string `json:"format,omitempty"` // el que declara el pack
	Warn    string `json:"warn,omitempty"`
	Builtin bool   `json:"builtin"`
	Locked  string `json:"locked,omitempty"` // por qué no se puede activar o desactivar desde aquí
	Folder  bool   `json:"folder"`
	Size    int64  `json:"size"`
	Restart bool   `json:"restart"` // cambia la generación o las dimensiones: necesita reiniciar
	Missing bool   `json:"missing"` // aparece en el mundo pero el archivo ya no está
	New     bool   `json:"new"`     // está en la carpeta y Minecraft todavía no lo vio
	Path    string `json:"path,omitempty"`
}

type DatapacksView struct {
	Supported bool       `json:"supported"`
	Reason    string     `json:"reason,omitempty"`
	Dir       string     `json:"dir"`
	Format    string     `json:"format,omitempty"`
	Online    bool       `json:"online"`
	Live      bool       `json:"live"` // el estado salió del servidor encendido, no de level.dat
	Folia     bool       `json:"folia"`
	NoWorld   bool       `json:"noWorld"`
	Enabled   []string   `json:"enabled"`
	Packs     []PackInfo `json:"packs"`
}

/* ---------- Formatos ---------- */

type packVer struct{ major, minor int }

func (v packVer) less(o packVer) bool {
	return v.major < o.major || (v.major == o.major && v.minor < o.minor)
}
func (v packVer) String() string {
	if v.minor != 0 {
		return fmt.Sprintf("%d.%d", v.major, v.minor)
	}
	return strconv.Itoa(v.major)
}

// parseVer entiende 48, 88.0 o [88, 0].
func parseVer(raw json.RawMessage) (packVer, bool) {
	if len(raw) == 0 {
		return packVer{}, false
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		maj, min, _ := strings.Cut(s, ".")
		a, _ := strconv.Atoi(maj)
		b, _ := strconv.Atoi(min)
		return packVer{a, b}, true
	}
	var arr []int
	if json.Unmarshal(raw, &arr) == nil && len(arr) >= 1 {
		v := packVer{major: arr[0]}
		if len(arr) > 1 {
			v.minor = arr[1]
		}
		return v, true
	}
	return packVer{}, false
}

var jarFormats sync.Map // ruta|mtime → packVer

// serverFormat lee el formato de datapacks del version.json del servidor (lo trae el jar de Mojang desde 1.14).
func serverFormat(s *Server) (packVer, bool) {
	var jars []string
	m, _ := filepath.Glob(filepath.Join(s.Dir, "versions", "*", "*.jar"))
	jars = append(jars, m...)
	if s.Jar != "" {
		jars = append(jars, filepath.Join(s.Dir, s.Jar))
	}
	m, _ = filepath.Glob(filepath.Join(s.Dir, "cache", "mojang_*.jar"))
	jars = append(jars, m...)
	for _, j := range jars {
		st, err := os.Stat(j)
		if err != nil {
			continue
		}
		key := fmt.Sprintf("%s|%d", j, st.ModTime().UnixNano())
		if v, ok := jarFormats.Load(key); ok {
			return v.(packVer), true
		}
		z, err := zip.OpenReader(j)
		if err != nil {
			continue
		}
		var found *packVer
		for _, f := range z.File {
			if f.Name != "version.json" {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				break
			}
			var vj struct {
				Pack map[string]json.RawMessage `json:"pack_version"`
			}
			json.NewDecoder(io.LimitReader(rc, 1<<20)).Decode(&vj)
			rc.Close()
			if v, ok := parseVer(vj.Pack["data"]); ok {
				found = &v
			} else if maj, ok := parseVer(vj.Pack["data_major"]); ok {
				min, _ := parseVer(vj.Pack["data_minor"])
				found = &packVer{maj.major, min.major}
			}
			break
		}
		z.Close()
		if found != nil {
			jarFormats.Store(key, *found)
			return *found, true
		}
	}
	return packVer{}, false
}

/* ---------- Lectura de un pack ---------- */

type packMeta struct {
	desc     string
	format   string
	lo, hi   packVer
	ranged   bool
	restart  bool
	hasData  bool
	hasAsset bool
}

var mcmetaCache sync.Map // ruta|mtime|tamaño → *packMeta

// flatText aplana una descripción de pack: texto, componente JSON o lista de componentes.
func flatText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return stripCodes(s)
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		var b strings.Builder
		for _, x := range arr {
			b.WriteString(flatText(x))
		}
		return b.String()
	}
	var obj struct {
		Text      string            `json:"text"`
		Translate string            `json:"translate"`
		Fallback  string            `json:"fallback"`
		Extra     []json.RawMessage `json:"extra"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		t := obj.Text
		if t == "" {
			t = obj.Fallback
		}
		if t == "" {
			t = obj.Translate
		}
		for _, x := range obj.Extra {
			t += flatText(x)
		}
		return stripCodes(t)
	}
	return ""
}

var codeRe = regexp.MustCompile(`§.`)

func stripCodes(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(codeRe.ReplaceAllString(s, "")), " "))
}

var restartDirRe = regexp.MustCompile(`^data/[^/]+/(worldgen|dimension|dimension_type)/`)

func parseMcmeta(b []byte, m *packMeta) error {
	var mm struct {
		Pack *struct {
			Format    json.RawMessage `json:"pack_format"`
			Supported json.RawMessage `json:"supported_formats"`
			Min       json.RawMessage `json:"min_format"`
			Max       json.RawMessage `json:"max_format"`
			Desc      json.RawMessage `json:"description"`
		} `json:"pack"`
	}
	if err := json.Unmarshal(b, &mm); err != nil || mm.Pack == nil {
		return bad("file", "El pack.mcmeta no es válido.")
	}
	p := mm.Pack
	m.desc = flatText(p.Desc)
	base, hasBase := parseVer(p.Format)
	lo, okLo := parseVer(p.Min)
	hi, okHi := parseVer(p.Max)
	switch {
	case okLo || okHi:
		if !okLo {
			lo = base
		}
		if !okHi {
			hi = lo
		}
		m.lo, m.hi, m.ranged = lo, hi, true
	case len(p.Supported) > 0:
		if v, ok := parseVer(p.Supported); ok {
			if a, isArr := func() ([]int, bool) { var a []int; return a, json.Unmarshal(p.Supported, &a) == nil }(); isArr && len(a) == 2 {
				m.lo, m.hi = packVer{major: a[0]}, packVer{major: a[1]}
			} else {
				m.lo, m.hi = v, v
			}
			m.ranged = true
		} else {
			var o struct {
				Min int `json:"min_inclusive"`
				Max int `json:"max_inclusive"`
			}
			if json.Unmarshal(p.Supported, &o) == nil {
				m.lo, m.hi, m.ranged = packVer{major: o.Min}, packVer{major: o.Max}, true
			}
		}
	case hasBase:
		m.lo, m.hi, m.ranged = base, packVer{base.major, 1 << 30}, true
	}
	if m.ranged {
		if m.lo == m.hi || (m.hi.minor == 1<<30 && m.hi.major == m.lo.major) {
			m.format = m.lo.String()
		} else {
			m.format = m.lo.String() + "–" + m.hi.String()
		}
	}
	return nil
}

// readPack lee pack.mcmeta y mira qué trae un pack (zip o carpeta).
func readPack(p string) (*packMeta, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s|%d|%d", p, st.ModTime().UnixNano(), st.Size())
	if v, ok := mcmetaCache.Load(key); ok {
		return v.(*packMeta), nil
	}
	m := &packMeta{}
	if st.IsDir() {
		b, err := os.ReadFile(filepath.Join(p, "pack.mcmeta"))
		if err != nil {
			return nil, bad("file", "Le falta pack.mcmeta.")
		}
		if err := parseMcmeta(b, m); err != nil {
			return nil, err
		}
		m.hasData = exists(filepath.Join(p, "data"))
		for _, d := range []string{"worldgen", "dimension", "dimension_type"} {
			if g, _ := filepath.Glob(filepath.Join(p, "data", "*", d)); len(g) > 0 {
				m.restart = true
			}
		}
	} else {
		if err := scanPackZip(p, m); err != nil {
			return nil, err
		}
	}
	mcmetaCache.Store(key, m)
	return m, nil
}

// scanPackZip valida un zip de datapack: que sea zip de verdad, que no sea una bomba y que traiga
// pack.mcmeta en la raíz (el error común es comprimir la carpeta en lugar de su contenido).
func scanPackZip(p string, m *packMeta) error {
	if !isZipFile(p) {
		return bad("file", "No es un archivo .zip.")
	}
	z, err := zip.OpenReader(p)
	if err != nil {
		return bad("file", "El .zip está dañado.")
	}
	defer z.Close()
	if len(z.File) > maxDatapackFiles {
		return bad("file", "El .zip trae demasiados archivos.")
	}
	var total uint64
	var meta *zip.File
	tops := map[string]bool{}
	nested := ""
	for _, f := range z.File {
		total += f.UncompressedSize64
		name := strings.TrimPrefix(f.Name, "./")
		switch {
		case name == "pack.mcmeta":
			meta = f
		case strings.HasSuffix(name, "/pack.mcmeta") && strings.Count(name, "/") == 1:
			nested = strings.TrimSuffix(name, "/pack.mcmeta")
		}
		if strings.HasPrefix(name, "data/") {
			m.hasData = true
		}
		if strings.HasPrefix(name, "assets/") {
			m.hasAsset = true
		}
		if restartDirRe.MatchString(name) {
			m.restart = true
		}
		if i := strings.IndexByte(name, '/'); i > 0 {
			tops[name[:i]] = true
		}
	}
	if total > 4<<30 {
		return bad("file", "El contenido descomprimido pasa de 4 GB.")
	}
	if meta == nil {
		if nested != "" {
			return bad("file", "El datapack está dentro de la carpeta «%s» del .zip. Comprime lo que hay dentro de esa carpeta (pack.mcmeta y data/), no la carpeta.", nested)
		}
		return bad("file", "Al .zip le falta pack.mcmeta: no es un datapack.")
	}
	if meta.UncompressedSize64 > 1<<20 {
		return bad("file", "El pack.mcmeta es demasiado grande.")
	}
	rc, err := meta.Open()
	if err != nil {
		return bad("file", "No se pudo leer pack.mcmeta.")
	}
	b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
	rc.Close()
	return parseMcmeta(b, m)
}

/* ---------- Consola: preguntar y esperar la respuesta ---------- */

var askLocks sync.Map

// ask manda un comando y lee lo que el servidor escribe en la consola hasta una línea que coincida con done.
// Va de a uno por servidor para no mezclar respuestas.
func (m *Manager) ask(s *Server, cmd string, done *regexp.Regexp, wait time.Duration) ([]string, bool) {
	l, _ := askLocks.LoadOrStore(s.ID, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	path := ConsoleLog(s.Dir)
	var off int64
	if st, err := os.Stat(path); err == nil {
		off = st.Size()
	}
	if err := Send(s.Dir, cmd); err != nil {
		return nil, false
	}
	var lines []string
	rest := ""
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(120 * time.Millisecond)
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		st, _ := f.Stat()
		if st != nil && st.Size() < off {
			off = 0 // el registro empezó de nuevo
		}
		f.Seek(off, io.SeekStart)
		b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		off += int64(len(b))
		parts := strings.Split(rest+string(b), "\n")
		rest = parts[len(parts)-1]
		for _, ln := range parts[:len(parts)-1] {
			ln = strings.TrimRight(ln, "\r")
			lines = append(lines, ln)
			if done.MatchString(ln) || done.MatchString(plainLine(ln)) {
				return lines, true
			}
		}
	}
	return lines, false
}

var (
	listRe   = regexp.MustCompile(`There (?:are|is) (?:\d+ data pack\(?s?\)?|no (?:more )?data packs) (enabled|available)(?::\s*(.*))?`)
	entryRe  = regexp.MustCompile(`\[([^\[\]]+?) \(([^()]*)\)\]`)
	modRe    = regexp.MustCompile(`(?i)(Enabling|Disabling) pack|already enabled|is not enabled|Unknown data pack|cannot be enabled|Unknown or incomplete command|Incorrect argument`)
	reloadRe = regexp.MustCompile(`Reloading!|Reload failed|Unknown or incomplete command`)
)

func (m *Manager) livePacks(s *Server, which string) ([]string, bool) {
	lines, ok := m.ask(s, "datapack list "+which, listRe, 4*time.Second)
	if !ok {
		return nil, false
	}
	mm := listRe.FindStringSubmatch(lines[len(lines)-1])
	out := []string{}
	for _, e := range entryRe.FindAllStringSubmatch(mm[2], -1) {
		out = append(out, e[1])
	}
	return out, true
}

/* ---------- Vista ---------- */

var featurePacks = map[string]bool{
	"bundle": true, "trade_rebalance": true, "redstone_experiments": true, "minecart_improvements": true,
	"update_1_20": true, "update_1_21": true, "winter_drop": true,
}

func (m *Manager) datapackDir(s *Server) string { return filepath.Join(levelOf(s.Dir), "datapacks") }

func (m *Manager) datapacksSupport(s *Server) string {
	switch {
	case s.Kind == "proxy":
		return "Los proxies no cargan datapacks: van en cada servidor detrás del proxy."
	case s.Version != "" && mc.CompareVersions(s.Version, "1.13") < 0:
		return "Los datapacks existen desde Minecraft 1.13; este servidor es " + s.Version + "."
	}
	return ""
}

func readPackLists(level string) (enabled, disabled []string, ok bool) {
	root, err := mc.ReadNBTFile(filepath.Join(level, "level.dat"))
	if err != nil {
		return nil, nil, false
	}
	strs := func(v any) []string {
		var out []string
		if l, ok := v.([]any); ok {
			for _, x := range l {
				if s, ok := x.(string); ok {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return strs(mc.NBTPath(root, "Data", "DataPacks", "Enabled")), strs(mc.NBTPath(root, "Data", "DataPacks", "Disabled")), true
}

func (m *Manager) Datapacks(ctx context.Context, id string) (*DatapacksView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	v := &DatapacksView{Enabled: []string{}, Packs: []PackInfo{}, Folia: s.Software == mc.Folia}
	if r := m.datapacksSupport(s); r != "" {
		v.Reason = r
		return v, nil
	}
	v.Supported = true
	level := levelOf(s.Dir)
	dir := m.datapackDir(s)
	if r, err := filepath.Rel(s.Dir, dir); err == nil && !strings.HasPrefix(r, "..") {
		v.Dir = filepath.ToSlash(r)
	}
	if f, ok := serverFormat(s); ok {
		v.Format = f.String()
	}
	view, _ := m.View(ctx, id)
	v.Online = view != nil && view.State == "online"

	enabled, disabled, haveLevel := readPackLists(level)
	v.NoWorld = !haveLevel
	known := map[string]bool{}
	for _, x := range append(slices.Clone(enabled), disabled...) {
		known[x] = true
	}
	if v.Online && !v.Folia {
		if on, ok := m.livePacks(s, "enabled"); ok {
			avail, _ := m.livePacks(s, "available")
			enabled, disabled, v.Live = on, avail, true
			for _, x := range append(slices.Clone(on), avail...) {
				known[x] = true
			}
		}
	}
	v.Enabled = enabled

	srv, haveFmt := serverFormat(s)
	byID := map[string]*PackInfo{}
	add := func(p PackInfo) {
		if _, ok := byID[p.ID]; ok {
			return
		}
		v.Packs = append(v.Packs, p)
		byID[p.ID] = &v.Packs[len(v.Packs)-1]
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") {
			continue
		}
		full := filepath.Join(dir, n)
		isZip := strings.HasSuffix(strings.ToLower(n), ".zip")
		if !e.IsDir() && !isZip {
			continue
		}
		p := PackInfo{ID: "file/" + n, Name: n, Folder: e.IsDir()}
		if r, err := filepath.Rel(s.Dir, full); err == nil && !strings.HasPrefix(r, "..") {
			p.Path = filepath.ToSlash(r)
		}
		if st, err := os.Stat(full); err == nil && !e.IsDir() {
			p.Size = st.Size()
		}
		if n == "bukkit" && e.IsDir() {
			p.Locked, p.Desc = "Lo usa el servidor", "Lo crea Bukkit para sus propios comandos"
		}
		meta, err := readPack(full)
		if err != nil {
			p.Warn = "No se pudo leer: " + err.Error()
			if ue, ok := err.(*UserError); ok {
				p.Warn = ue.Msg
			}
		} else {
			p.Desc, p.Format, p.Restart = meta.desc, meta.format, meta.restart
			if haveFmt && meta.ranged && (srv.less(meta.lo) || meta.hi.less(srv)) {
				p.Warn = fmt.Sprintf("Hecho para el formato %s; este servidor usa el %s. Puede fallar o no cargar.", meta.format, srv)
			}
			if !meta.hasData && meta.hasAsset {
				p.Warn = "Es un resource pack, no un datapack: el servidor lo ignora."
			}
		}
		p.New = haveLevel && !known[p.ID]
		add(p)
	}
	for _, id := range append(slices.Clone(enabled), disabled...) {
		if _, ok := byID[id]; ok {
			continue
		}
		if name, ok := strings.CutPrefix(id, "file/"); ok {
			add(PackInfo{ID: id, Name: name, Missing: true, Desc: "El archivo ya no está en la carpeta"})
			continue
		}
		p := PackInfo{ID: id, Name: id, Builtin: true}
		switch {
		case id == "vanilla":
			p.Desc, p.Locked = "Lo básico del juego", "Siempre activo"
		case featurePacks[id] || (!slices.Contains(enabled, id) && !v.Live):
			p.Desc, p.Locked = "Función experimental de Minecraft", "Solo se elige al crear el mundo"
		default:
			p.Desc, p.Locked = "Lo trae el servidor", "Lo maneja el servidor"
		}
		add(p)
	}
	sort.SliceStable(v.Packs, func(i, j int) bool {
		a, b := v.Packs[i], v.Packs[j]
		if a.Builtin != b.Builtin {
			return a.Builtin
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return v, nil
}

/* ---------- Aplicar ---------- */

type DatapackApply struct {
	Enabled []string `json:"enabled"` // orden final; los de abajo tienen prioridad
}

func (m *Manager) ApplyDatapacks(ctx context.Context, id string, req DatapackApply, by string) (*Job, map[string]any, error) {
	v, err := m.Datapacks(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if !v.Supported {
		return nil, nil, bad("datapacks", "%s", v.Reason)
	}
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]PackInfo{}
	for _, p := range v.Packs {
		byID[p.ID] = p
	}
	want := []string{}
	seen := map[string]bool{}
	for _, x := range req.Enabled {
		p, ok := byID[x]
		if !ok || seen[x] {
			continue
		}
		if p.Missing {
			return nil, nil, bad("enabled", "%s ya no está en la carpeta.", p.Name)
		}
		seen[x] = true
		want = append(want, x)
	}
	// Lo que no se puede tocar queda como estaba.
	for _, p := range v.Packs {
		if p.Locked == "" {
			continue
		}
		was := slices.Contains(v.Enabled, p.ID)
		if was != seen[p.ID] {
			return nil, nil, bad("enabled", "%s: %s.", p.Name, strings.ToLower(p.Locked[:1])+p.Locked[1:])
		}
	}
	restart := []string{}
	for _, x := range want {
		if byID[x].Restart && !slices.Contains(v.Enabled, x) {
			restart = append(restart, byID[x].Name)
		}
	}

	if !v.Online {
		if v.NoWorld {
			return nil, nil, bad("datapacks", "El mundo todavía no existe: enciende el servidor una vez para crearlo.")
		}
		level := levelOf(s.Dir)
		raw, err := mc.ReadNBTRaw(filepath.Join(level, "level.dat"))
		if err != nil {
			return nil, nil, bad("datapacks", "No se pudo leer level.dat.")
		}
		off := []string{}
		for _, p := range v.Packs {
			if !seen[p.ID] && !p.Missing {
				off = append(off, p.ID)
			}
		}
		out, err := mc.SetDataPacks(raw, want, off)
		if err != nil {
			return nil, nil, err
		}
		if err := mc.WriteNBTRaw(filepath.Join(level, "level.dat"), out); err != nil {
			return nil, nil, err
		}
		m.Audit(by, "datapacks.apply", s.Name, strings.Join(want, ", "))
		return nil, map[string]any{"saved": true, "restart": restart}, nil
	}
	if v.Folia {
		return nil, nil, bad("datapacks", "Folia tiene desactivado /datapack con el servidor encendido. Apágalo y los cambios se guardan directo en el mundo.")
	}
	cmds := planDatapackCmds(v.Enabled, want)
	job := m.Jobs.New("datapacks", id, "Aplicando datapacks")
	job.Plan(Stage{Key: "apply", Label: "Aplicando datapacks"})
	go func() {
		job.Begin("apply", "Aplicando datapacks")
		var errs []string
		for i, c := range cmds {
			job.Detail("apply", fmt.Sprintf("%d de %d", i+1, len(cmds)), float64(i)/float64(len(cmds)))
			lines, ok := m.ask(s, c, modRe, 15*time.Second)
			if ok {
				last := lines[len(lines)-1]
				if !regexp.MustCompile(`(?i)(Enabling|Disabling) pack`).MatchString(last) {
					errs = append(errs, cleanLogLine(last))
				}
			}
			time.Sleep(700 * time.Millisecond) // cada cambio recarga: se les da tiempo
		}
		got, ok := m.livePacks(s, "enabled")
		res := map[string]any{"enabled": got, "restart": restart, "commands": len(cmds)}
		if ok && !slices.Equal(got, want) {
			errs = append(errs, "El servidor no quedó con el orden pedido.")
		}
		if len(errs) > 0 {
			res["errors"] = errs
		}
		m.Audit(by, "datapacks.apply", s.Name, strings.Join(want, ", "))
		job.Finish(res)
	}()
	return job, nil, nil
}

func cleanLogLine(s string) string {
	if i := strings.Index(s, "]: "); i >= 0 {
		s = s[i+3:]
	}
	return strings.TrimSpace(s)
}

func quotePack(id string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(id) + `"`
}

// planDatapackCmds arma los /datapack que llevan de cur a want con el menor número de cambios (cada uno recarga).
func planDatapackCmds(cur, want []string) []string {
	var cmds []string
	inWant := map[string]bool{}
	for _, x := range want {
		inWant[x] = true
	}
	sim := []string{}
	for _, x := range cur {
		if inWant[x] {
			sim = append(sim, x)
		} else {
			cmds = append(cmds, "datapack disable "+quotePack(x))
		}
	}
	for i, x := range want {
		pos := slices.Index(sim, x)
		prevPos := -1
		if i > 0 {
			prevPos = slices.Index(sim, want[i-1])
		}
		if pos >= 0 && pos == prevPos+1 {
			continue // ya está en su lugar
		}
		if pos >= 0 {
			cmds = append(cmds, "datapack disable "+quotePack(x))
			sim = slices.Delete(sim, pos, pos+1)
			if pos < prevPos {
				prevPos--
			}
		}
		if i == 0 {
			cmds = append(cmds, "datapack enable "+quotePack(x)+" first")
			sim = slices.Insert(sim, 0, x)
		} else {
			cmds = append(cmds, "datapack enable "+quotePack(x)+" after "+quotePack(want[i-1]))
			sim = slices.Insert(sim, prevPos+1, x)
		}
	}
	return cmds
}

/* ---------- Recargar, subir, quitar ---------- */

func (m *Manager) ReloadDatapacks(ctx context.Context, id, by string) (map[string]any, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r := m.datapacksSupport(s); r != "" {
		return nil, bad("datapacks", "%s", r)
	}
	if v, _ := m.View(ctx, id); v == nil || v.State != "online" {
		return nil, bad("datapacks", "El servidor está apagado: los datapacks se leen al encenderlo.")
	}
	t0 := time.Now()
	// minecraft:reload, no /reload: en Paper, Purpur y Spigot ese es el de Bukkit y recarga los plugins.
	lines, ok := m.ask(s, "minecraft:reload", reloadRe, 60*time.Second)
	m.Audit(by, "datapacks.reload", s.Name, "")
	if !ok {
		return map[string]any{"ok": false, "message": "El servidor no respondió a tiempo. Revisa la consola."}, nil
	}
	last := lines[len(lines)-1]
	if !strings.Contains(last, "Reloading!") {
		return map[string]any{"ok": false, "message": cleanLogLine(last)}, nil
	}
	return map[string]any{"ok": true, "ms": time.Since(t0).Milliseconds()}, nil
}

var packNameRe = regexp.MustCompile(`[^A-Za-z0-9 ._+()\-\[\]]+`)

func cleanPackName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.TrimSuffix(n, filepath.Ext(n))
	n = strings.Trim(packNameRe.ReplaceAllString(n, "_"), " ._-")
	if n == "" {
		n = "datapack"
	}
	if len(n) > 100 {
		n = n[:100]
	}
	return n + ".zip"
}

func (m *Manager) UploadDatapack(ctx context.Context, id, name string, overwrite bool, body io.Reader, by string) (*PackInfo, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r := m.datapacksSupport(s); r != "" {
		return nil, bad("datapacks", "%s", r)
	}
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		return nil, bad("file", "Los datapacks se suben como .zip.")
	}
	name = cleanPackName(name)
	dir := m.datapackDir(s)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	dst := filepath.Join(dir, name)
	if exists(dst) && !overwrite {
		return nil, &UserError{"exists", fmt.Sprintf("Ya hay un %s en datapacks.", name)}
	}
	tmp := filepath.Join(dir, "."+name+".uc-"+newID())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(body, maxDatapackBytes+1))
	f.Close()
	if err == nil && n > maxDatapackBytes {
		err = bad("file", "El datapack pasa de 512 MB.")
	}
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	meta := &packMeta{}
	if err := scanPackZip(tmp, meta); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	if !meta.hasData {
		os.Remove(tmp)
		if meta.hasAsset {
			return nil, bad("file", "Es un resource pack (trae assets/, no data/). Los resource packs se configuran en Ajustes, no aquí.")
		}
		return nil, bad("file", "El .zip no trae la carpeta data/: no es un datapack.")
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	pid := "file/" + name
	// Con el servidor apagado, Minecraft activaría solo cualquier pack nuevo al arrancar. Se anota como
	// desactivado para que quede como lo ves en el panel hasta que lo actives.
	if v, _ := m.View(ctx, id); v == nil || v.State == "offline" {
		level := levelOf(s.Dir)
		if on, off, ok := readPackLists(level); ok && !slices.Contains(on, pid) && !slices.Contains(off, pid) {
			if raw, err := mc.ReadNBTRaw(filepath.Join(level, "level.dat")); err == nil {
				if out, err := mc.SetDataPacks(raw, on, append(off, pid)); err == nil {
					mc.WriteNBTRaw(filepath.Join(level, "level.dat"), out)
				}
			}
		}
	}
	m.Audit(by, "datapacks.upload", s.Name, name)
	p := &PackInfo{ID: pid, Name: name, Desc: meta.desc, Format: meta.format, Restart: meta.restart}
	if srv, ok := serverFormat(s); ok && meta.ranged && (srv.less(meta.lo) || meta.hi.less(srv)) {
		p.Warn = fmt.Sprintf("Hecho para el formato %s; este servidor usa el %s. Puede fallar o no cargar.", meta.format, srv)
	}
	return p, nil
}

// DeleteDatapack lo desactiva si hace falta y lo manda a la papelera de Archivos (se puede deshacer).
func (m *Manager) DeleteDatapack(ctx context.Context, id, pid, by string) (string, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return "", err
	}
	name, ok := strings.CutPrefix(pid, "file/")
	if !ok || name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return "", bad("id", "Ese datapack no se puede quitar desde aquí.")
	}
	full := filepath.Join(m.datapackDir(s), name)
	rel, err := filepath.Rel(s.Dir, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", bad("id", "La carpeta de mundos está fuera de la del servidor.")
	}
	if !exists(full) {
		return "", bad("id", "%s ya no está.", name)
	}
	if v, _ := m.View(ctx, id); v != nil && v.State == "online" && s.Software != mc.Folia {
		if on, ok := m.livePacks(s, "enabled"); ok && slices.Contains(on, pid) {
			m.ask(s, "datapack disable "+quotePack(pid), modRe, 15*time.Second)
		}
	}
	res, err := m.DeleteFile(ctx, id, filepath.ToSlash(rel), by)
	if err != nil {
		return "", err
	}
	return res.Trash, nil
}
