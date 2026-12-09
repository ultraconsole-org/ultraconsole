package servers

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"ultraconsole/internal/mc"
)

// Plugins: lo que hay en plugins/ (cada .jar con su descriptor), si el servidor lo cargó en este arranque
// (según logs/latest.log), qué cambia al reiniciar y si hay versiones nuevas.
// Desactivar es renombrar a .jar.disabled: lo entienden todas las versiones de Bukkit, Velocity y BungeeCord.

type PluginUpdate struct {
	Version  string `json:"version"`
	Source   string `json:"source"` // Modrinth, Hangar, SpigotMC
	Page     string `json:"page,omitempty"`
	Download bool   `json:"download"` // false: hay que bajarlo a mano (externo, premium)
	// Para bajarlo: se guardan en la caché y no se mandan a la interfaz.
	URL     string `json:"url,omitempty"`
	SumAlgo string `json:"sumAlgo,omitempty"`
	SumHex  string `json:"sumHex,omitempty"`
	File    string `json:"file,omitempty"`
}

type PluginInfo struct {
	ID         string        `json:"id"` // nombre del .jar (sin .disabled)
	File       string        `json:"file"`
	Name       string        `json:"name"`
	Version    string        `json:"version"`
	Authors    []string      `json:"authors,omitempty"`
	Desc       string        `json:"desc,omitempty"`
	Website    string        `json:"website,omitempty"`
	Kind       string        `json:"kind"` // bukkit, paper, velocity, bungee, unknown
	APIVersion string        `json:"apiVersion,omitempty"`
	Folia      bool          `json:"folia"`
	Enabled    bool          `json:"enabled"` // el archivo está activo (.jar)
	State      string        `json:"state"`   // running, failed, disabled, off, starting, pending
	Error      string        `json:"error,omitempty"`
	Warn       string        `json:"warn,omitempty"`    // la versión o el tipo de servidor no lo cargan tal cual
	Missing    []string      `json:"missing,omitempty"` // dependencias obligatorias que faltan
	Pending    string        `json:"pending,omitempty"` // enable, disable, install, update, delete: se aplica al reiniciar
	Next       string        `json:"next,omitempty"`    // versión que entra al reiniciar
	Size       int64         `json:"size"`
	Modified   int64         `json:"modified"`
	Config     string        `json:"config,omitempty"` // carpeta de configuración (relativa al servidor)
	Update     *PluginUpdate `json:"update,omitempty"`

	depends []string
}

type PluginsView struct {
	Supported bool         `json:"supported"`
	Reason    string       `json:"reason,omitempty"`
	Platform  string       `json:"platform"` // bukkit, velocity, bungee
	Software  string       `json:"software"`
	Version   string       `json:"version"`
	Online    bool         `json:"online"`
	Plugins   []PluginInfo `json:"plugins"`
	Checked   int64        `json:"checked,omitempty"` // última búsqueda de actualizaciones
	Trash     []string     `json:"-"`
}

/* ---------- Qué servidor es ---------- */

// pluginPlatform dice qué plugins carga el servidor. "" = ninguno (vanilla, Fabric, Forge…).
func pluginPlatform(s *Server) (string, string) {
	sw := strings.ToLower(s.Software)
	switch sw {
	case mc.Paper, mc.Purpur, mc.Folia, mc.Spigot, "bukkit", "craftbukkit", "pufferfish", "leaf", "mohist", "arclight":
		return "bukkit", ""
	case mc.Velocity:
		return "velocity", ""
	case mc.BungeeCord, "waterfall", "flamecord":
		return "bungee", ""
	case "fabric", "quilt":
		return "", "Fabric no carga plugins: usa mods (carpeta mods/)."
	case "forge", "neoforge":
		return "", "Forge no carga plugins: usa mods (carpeta mods/). Para usar los dos hace falta un servidor híbrido como Mohist o Arclight."
	case "vanilla":
		return "", "El servidor vanilla no carga plugins. Para usarlos hay que pasar a Paper, Purpur o Spigot; los datapacks sí funcionan."
	}
	if isDir(filepath.Join(s.Dir, "plugins")) {
		if s.Kind == "proxy" {
			if exists(filepath.Join(s.Dir, "velocity.toml")) {
				return "velocity", ""
			}
			return "bungee", ""
		}
		return "bukkit", ""
	}
	return "", "Este servidor no tiene carpeta de plugins."
}

func knownSoftware(sw string) bool {
	switch strings.ToLower(sw) {
	case mc.Paper, mc.Purpur, mc.Folia, mc.Spigot, "bukkit", "craftbukkit", "pufferfish", "leaf":
		return true
	}
	return false
}

func isPaperLike(sw string) bool {
	switch strings.ToLower(sw) {
	case mc.Paper, mc.Purpur, mc.Folia, "pufferfish", "leaf":
		return true
	}
	return false
}

/* ---------- Descriptores ---------- */

type jarMeta struct {
	Name, Version, Desc, Website, Main, APIVersion, Kind string
	Authors                                              []string
	Folia                                                bool
	Depends                                              []string
	Other                                                string // otro descriptor que también trae (para avisar de plataforma)
}

var (
	metaMu    sync.Mutex
	metaCache = map[string]struct {
		mod  int64
		size int64
		m    *jarMeta
	}{}
)

func readJarMeta(p string, st os.FileInfo) (*jarMeta, error) {
	metaMu.Lock()
	c, ok := metaCache[p]
	metaMu.Unlock()
	if ok && c.mod == st.ModTime().UnixNano() && c.size == st.Size() {
		return c.m, nil
	}
	m, err := parseJarMeta(p)
	if err != nil {
		return nil, err
	}
	metaMu.Lock()
	metaCache[p] = struct {
		mod  int64
		size int64
		m    *jarMeta
	}{st.ModTime().UnixNano(), st.Size(), m}
	metaMu.Unlock()
	return m, nil
}

func zipEntry(z *zip.Reader, name string) []byte {
	for _, f := range z.File {
		if f.Name == name {
			if f.UncompressedSize64 > 1<<20 {
				return nil
			}
			r, err := f.Open()
			if err != nil {
				return nil
			}
			b, _ := io.ReadAll(io.LimitReader(r, 1<<20))
			r.Close()
			return b
		}
	}
	return nil
}

type bukkitYML struct {
	Name           string    `yaml:"name"`
	Version        yaml.Node `yaml:"version"`
	Description    string    `yaml:"description"`
	Author         string    `yaml:"author"`
	Authors        []string  `yaml:"authors"`
	Website        string    `yaml:"website"`
	Main           string    `yaml:"main"`
	APIVersion     yaml.Node `yaml:"api-version"`
	FoliaSupported bool      `yaml:"folia-supported"`
	Depend         []string  `yaml:"depend"`
	Depends        []string  `yaml:"depends"` // bungee.yml
	Dependencies   struct {
		Server map[string]struct {
			Required *bool `yaml:"required"`
		} `yaml:"server"`
	} `yaml:"dependencies"`
}

func parseJarMeta(p string) (*jarMeta, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	z := &zr.Reader
	var found []string
	m := &jarMeta{}
	fromYML := func(b []byte, kind string) bool {
		var y bukkitYML
		if yaml.Unmarshal(b, &y) != nil || y.Name == "" {
			return false
		}
		m.Name, m.Version, m.Desc, m.Website, m.Main, m.APIVersion, m.Kind = y.Name, y.Version.Value, y.Description, y.Website, y.Main, y.APIVersion.Value, kind
		if y.Author != "" {
			m.Authors = append(m.Authors, y.Author)
		}
		m.Authors = append(m.Authors, y.Authors...)
		m.Folia = y.FoliaSupported
		m.Depends = append(y.Depend, y.Depends...)
		for n, d := range y.Dependencies.Server {
			if d.Required == nil || *d.Required {
				m.Depends = append(m.Depends, n)
			}
		}
		return true
	}
	if b := zipEntry(z, "velocity-plugin.json"); b != nil {
		var v struct {
			ID, Name, Version, Description, URL string
			Authors                             []string
			Dependencies                        []struct {
				ID       string `json:"id"`
				Optional bool   `json:"optional"`
			}
		}
		if json.Unmarshal(b, &v) == nil && v.ID != "" {
			found = append(found, "velocity")
			if m.Kind == "" {
				m.Name, m.Version, m.Desc, m.Website, m.Authors, m.Kind = v.Name, v.Version, v.Description, v.URL, v.Authors, "velocity"
				if m.Name == "" {
					m.Name = v.ID
				}
				for _, d := range v.Dependencies {
					if !d.Optional {
						m.Depends = append(m.Depends, d.ID)
					}
				}
			}
		}
	}
	for _, d := range []struct{ file, kind string }{{"paper-plugin.yml", "paper"}, {"plugin.yml", "bukkit"}, {"bungee.yml", "bungee"}} {
		b := zipEntry(z, d.file)
		if b == nil {
			continue
		}
		found = append(found, d.kind)
		if m.Kind == "" {
			fromYML(b, d.kind)
		}
	}
	if m.Kind == "" {
		return nil, bad("file", "Ese .jar no es un plugin: no trae plugin.yml, paper-plugin.yml, bungee.yml ni velocity-plugin.json.")
	}
	m.Other = strings.Join(found, ",")
	m.Version = strings.TrimSpace(m.Version)
	return m, nil
}

// loadsOn dice si un descriptor sirve en esa plataforma.
func loadsOn(other, platform string) bool {
	for _, k := range strings.Split(other, ",") {
		switch {
		case platform == "bukkit" && (k == "bukkit" || k == "paper"),
			platform == "velocity" && k == "velocity",
			platform == "bungee" && (k == "bungee" || k == "bukkit"):
			return true
		}
	}
	return false
}

/* ---------- Lo que dice el registro ---------- */

type logState struct {
	running map[string]string // nombre en minúsculas → versión
	failed  map[string]string // nombre o archivo en minúsculas → motivo
	stopped map[string]bool   // se desactivó mientras corría
}

var (
	reEnabling    = regexp.MustCompile(`\[[^\]]+\] Enabling (.+?) v(\S+)`)
	reDisabling   = regexp.MustCompile(`\[[^\]]+\] Disabling (.+?) v(\S+)`)
	reVelLoaded   = regexp.MustCompile(`Loaded plugin (\S+) (\S+) by`)
	reBungeeOn    = regexp.MustCompile(`Enabled plugin (\S+) version (\S+)`)
	reCouldNot    = regexp.MustCompile(`Could not load (?:plugin )?'(?:plugins[/\\])?([^']+?)'`)
	reErrEnabling = regexp.MustCompile(`Error occurred while enabling (.+?) v\S+`)
	reVelFail     = regexp.MustCompile(`(?:Unable to load plugin|Can't create plugin) (\S+)`)
	reBungeeFail  = regexp.MustCompile(`(?:Exception encountered when loading plugin:|Error enabling plugin|Could not load plugin from file) (\S+)`)
	reMissingDep  = regexp.MustCompile(`(?i)(?:Unknown/missing dependency plugins|missing dependencies?)[^\[:]*[:\s]*\[?([^\]]+)\]?`)
	reUnsupAPI    = regexp.MustCompile(`Unsupported API version (\S+)`)
)

func readPluginLog(dir, platform string) logState {
	ls := logState{running: map[string]string{}, failed: map[string]string{}, stopped: map[string]bool{}}
	name := "logs/latest.log"
	if platform == "bungee" && !exists(filepath.Join(dir, name)) {
		name = "proxy.log.0"
	}
	f, err := os.Open(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return ls
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 64<<20))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	lastFail := "" // la siguiente línea con la excepción explica el fallo
	for sc.Scan() {
		ln := sc.Text()
		if lastFail != "" {
			if m := reMissingDep.FindStringSubmatch(ln); m != nil {
				ls.failed[lastFail] = "Le falta: " + strings.TrimSpace(m[1])
				lastFail = ""
				continue
			}
			if m := reUnsupAPI.FindStringSubmatch(ln); m != nil {
				ls.failed[lastFail] = "Pide una versión de Minecraft más nueva (api-version " + strings.Trim(m[1], "'\"") + ")."
				lastFail = ""
				continue
			}
			if i := strings.Index(ln, "Exception: "); i >= 0 && !strings.Contains(ln, "\tat ") {
				ls.failed[lastFail] = trimMsg(ln[i+len("Exception: "):])
				lastFail = ""
				continue
			}
			if !strings.HasPrefix(strings.TrimSpace(ln), "at ") && strings.Contains(ln, "]: ") {
				lastFail = ""
			}
		}
		switch platform {
		case "bukkit":
			if m := reEnabling.FindStringSubmatch(ln); m != nil {
				k := strings.ToLower(m[1])
				ls.running[k] = m[2]
				delete(ls.stopped, k)
				continue
			}
			if m := reDisabling.FindStringSubmatch(ln); m != nil {
				ls.stopped[strings.ToLower(m[1])] = true
				continue
			}
			if m := reErrEnabling.FindStringSubmatch(ln); m != nil {
				k := strings.ToLower(m[1])
				ls.failed[k] = "Falló al activarse."
				lastFail = k
				continue
			}
			if m := reCouldNot.FindStringSubmatch(ln); m != nil {
				k := strings.ToLower(filepath.Base(m[1]))
				msg := "El servidor no pudo cargarlo."
				if mm := reMissingDep.FindStringSubmatch(ln); mm != nil {
					msg = "Le falta: " + strings.TrimSpace(mm[1])
				}
				ls.failed[k] = msg
				lastFail = k
			}
		case "velocity":
			if m := reVelLoaded.FindStringSubmatch(ln); m != nil {
				ls.running[strings.ToLower(m[1])] = m[2]
				continue
			}
			if m := reVelFail.FindStringSubmatch(ln); m != nil {
				k := strings.ToLower(filepath.Base(m[1]))
				ls.failed[k] = "Velocity no pudo cargarlo."
				lastFail = k
			}
		case "bungee":
			if m := reBungeeOn.FindStringSubmatch(ln); m != nil {
				ls.running[strings.ToLower(m[1])] = m[2]
				continue
			}
			if m := reBungeeFail.FindStringSubmatch(ln); m != nil {
				k := strings.ToLower(filepath.Base(strings.TrimSuffix(m[1], ":")))
				ls.failed[k] = "BungeeCord no pudo cargarlo."
				lastFail = k
			}
		}
	}
	return ls
}

func trimMsg(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 220 {
		s = s[:217] + "…"
	}
	return s
}

/* ---------- Lista ---------- */

func ctimeMs(st os.FileInfo) int64 {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return sys.Ctim.Sec*1000 + sys.Ctim.Nsec/1e6
	}
	return st.ModTime().UnixMilli()
}

func pluginsDir(s *Server) string { return filepath.Join(s.Dir, "plugins") }

// pluginFile valida el id que manda la interfaz: un .jar de plugins/ (activo o desactivado).
func pluginFile(s *Server, id string) (string, bool, error) {
	if id == "" || id != filepath.Base(id) || !strings.HasSuffix(strings.ToLower(id), ".jar") || strings.HasPrefix(id, ".") {
		return "", false, bad("plugin", "Ese plugin no existe.")
	}
	p := filepath.Join(pluginsDir(s), id)
	if exists(p) {
		return p, true, nil
	}
	if exists(p + ".disabled") {
		return p + ".disabled", false, nil
	}
	return "", false, bad("plugin", "Ese plugin ya no está en la carpeta.")
}

func (m *Manager) Plugins(ctx context.Context, id string) (*PluginsView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	platform, reason := pluginPlatform(s)
	v, _ := m.View(ctx, id)
	state := "offline"
	var since int64
	if v != nil {
		state, since = v.State, v.Since
	}
	out := &PluginsView{Supported: platform != "", Reason: reason, Platform: platform, Software: s.Software, Version: s.Version, Online: state == "online", Plugins: []PluginInfo{}}
	if platform == "" {
		return out, nil
	}
	ls := readPluginLog(s.Dir, platform)
	// Servidor encendido y el registro no dice nada de plugins: formato desconocido (jar custom) o registro ilegible.
	blind := state == "online" && len(ls.running) == 0 && len(ls.failed) == 0
	ops := readStaged(s.Dir)
	if state == "offline" && len(ops) > 0 {
		if err := m.applyStaged(s); err != nil {
			m.Log.Warn("plugins en espera", "servidor", s.Name, "error", err)
		}
		ops = nil
	}
	upd := m.loadPluginUpdates(id)
	out.Checked = upd.Checked
	ents, _ := os.ReadDir(pluginsDir(s))
	names := map[string]bool{} // plugins activos, para dependencias
	for _, e := range ents {
		n := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(n, ".") {
			continue
		}
		low := strings.ToLower(n)
		on := strings.HasSuffix(low, ".jar")
		if !on && !strings.HasSuffix(low, ".jar.disabled") {
			continue
		}
		st, err := e.Info()
		if err != nil {
			continue
		}
		pid := strings.TrimSuffix(n, ".disabled")
		pi := PluginInfo{ID: pid, File: n, Enabled: on, Size: st.Size(), Modified: st.ModTime().UnixMilli()}
		meta, err := readJarMeta(filepath.Join(pluginsDir(s), n), st)
		if err != nil {
			pi.Name, pi.Kind = strings.TrimSuffix(pid, filepath.Ext(pid)), "unknown"
			pi.Warn = "No es un plugin: no trae plugin.yml. El servidor lo ignora."
		} else {
			pi.Name, pi.Version, pi.Authors, pi.Desc, pi.Website, pi.Kind, pi.APIVersion, pi.Folia = meta.Name, meta.Version, meta.Authors, meta.Desc, meta.Website, meta.Kind, meta.APIVersion, meta.Folia
			pi.depends = meta.Depends
			pi.Warn = compatWarn(s, platform, meta)
		}
		if on && pi.Warn == "" {
			names[strings.ToLower(pi.Name)] = true
		}
		if d := filepath.Join(pluginsDir(s), pi.Name); pi.Name != "" && isDir(d) {
			pi.Config = "plugins/" + pi.Name
		}
		if u, ok := upd.Items[pid]; ok && u.Size == pi.Size && u.Mod == pi.Modified && u.Update != nil {
			uu := *u.Update
			uu.URL, uu.SumAlgo, uu.SumHex, uu.File = "", "", "", ""
			pi.Update = &uu
		}

		key := strings.ToLower(pi.Name)
		runVer, running := ls.running[key]
		failMsg, failed := ls.failed[key]
		if !failed {
			failMsg, failed = ls.failed[strings.ToLower(n)]
		}
		if failed && running {
			failed = false // se cargó después de un fallo anterior en el mismo registro
		}
		// mtime cambia al reemplazar el .jar; ctime también al renombrarlo (activar o desactivar).
		started := since > 0 && pi.Modified > since
		touched := since > 0 && ctimeMs(st) > since
		switch {
		case !on:
			pi.State = "disabled"
			if state == "online" && running && !ls.stopped[key] {
				pi.Pending = "disable"
			}
		case state == "starting" || state == "restarting":
			pi.State = "starting"
		case state != "online":
			pi.State = "off"
			if failed {
				pi.Error = failMsg + " (en el último arranque)"
			}
		case running && ls.stopped[key]:
			pi.State, pi.Error = "failed", "Se desactivó mientras el servidor corría."
		case running:
			pi.State = "running"
			// Si el registro dice qué versión cargó, manda eso: la fecha del .jar puede caer en el mismo segundo
			// del arranque (plugins instalados justo antes del primer encendido) y no es un cambio pendiente.
			if runVer != "" && pi.Version != "" {
				if runVer != pi.Version {
					pi.Pending = "update"
				}
			} else if started {
				pi.Pending = "update"
			}
		case failed && !started:
			pi.State, pi.Error = "failed", failMsg
		case started:
			pi.State, pi.Pending = "pending", "install"
		case touched:
			pi.State, pi.Pending = "pending", "enable"
		case blind && pi.Warn == "":
			pi.State = "unknown"
		default:
			pi.State = "failed"
			if pi.Warn != "" {
				pi.Error = pi.Warn
			} else {
				pi.Error = "No aparece cargado en el registro de este arranque."
			}
		}
		for _, o := range ops {
			if o.Plugin != pid {
				continue
			}
			switch o.Kind {
			case "disable":
				pi.Enabled, pi.Pending = false, "disable"
			case "delete":
				pi.Pending = "delete"
			case "rename":
				pi.Pending = "rename"
			case "update":
				if o.Op == "place" {
					pi.Pending, pi.Next, pi.Update = "update", o.Version, nil
				}
			}
		}
		out.Plugins = append(out.Plugins, pi)
	}
	// Dependencias obligatorias que no están instaladas (o están desactivadas).
	for i := range out.Plugins {
		p := &out.Plugins[i]
		if !p.Enabled {
			continue
		}
		for _, d := range p.depends {
			if !names[strings.ToLower(d)] {
				p.Missing = append(p.Missing, d)
			}
		}
	}
	sort.Slice(out.Plugins, func(i, j int) bool {
		return strings.ToLower(out.Plugins[i].Name) < strings.ToLower(out.Plugins[j].Name)
	})
	return out, nil
}

// compatWarn avisa solo cuando la versión o el tipo de servidor no lo van a cargar tal cual.
func compatWarn(s *Server, platform string, j *jarMeta) string {
	if !loadsOn(j.Other, platform) {
		what := map[string]string{"velocity": "Velocity", "bungee": "BungeeCord", "bukkit": "Paper/Spigot", "paper": "Paper"}[j.Kind]
		here := map[string]string{"velocity": "Velocity", "bungee": "BungeeCord", "bukkit": "Paper/Spigot"}[platform]
		return fmt.Sprintf("Es un plugin de %s; %s no lo carga.", what, here)
	}
	if platform != "bukkit" {
		return ""
	}
	sw := strings.ToLower(s.Software)
	// Con un jar que no se reconoce (fork, custom) no se sabe qué soporta: solo se avisa lo seguro (plataforma).
	if !knownSoftware(sw) {
		return ""
	}
	if j.Kind == "paper" && !strings.Contains(j.Other, "bukkit") {
		if !isPaperLike(sw) {
			return "Es un plugin solo para Paper; Spigot no lo carga."
		}
		if s.Version != "" && mc.CompareVersions(s.Version, "1.19.3") < 0 {
			return "Los plugins de Paper (paper-plugin.yml) piden Paper 1.19.3 o más nuevo."
		}
	}
	// Antes de 1.13 el servidor ignora api-version.
	if j.APIVersion != "" && s.Version != "" && mc.CompareVersions(s.Version, "1.13") >= 0 && mc.CompareVersions(j.APIVersion, s.Version) > 0 {
		return fmt.Sprintf("Está hecho para Minecraft %s o más nuevo; este servidor es %s.", j.APIVersion, s.Version)
	}
	if sw == mc.Folia && !j.Folia {
		return "No declara soporte para Folia; Folia no lo carga."
	}
	return ""
}

/* ---------- Acciones ---------- */

// TogglePlugin renombra el .jar. Si el plugin está cargado, desactivarlo espera a que el servidor se apague.
func (m *Manager) TogglePlugin(ctx context.Context, id, plugin string, on bool, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	p, isOn, err := pluginFile(s, plugin)
	if err != nil {
		return err
	}
	act := "plugin.disable"
	if on {
		act = "plugin.enable"
	}
	if on && hasStaged(s.Dir, plugin) {
		// Estaba esperando para desactivarse o borrarse: se cancela.
		if err := unstage(s.Dir, plugin); err != nil {
			return err
		}
		m.Audit(by, act, s.Name, plugin)
		return nil
	}
	if isOn == on {
		return nil
	}
	dst := filepath.Join(pluginsDir(s), plugin)
	if !on {
		dst += ".disabled"
	}
	if exists(dst) {
		return bad("plugin", "Ya hay un archivo %s en la carpeta.", filepath.Base(dst))
	}
	if !on && m.pluginLoaded(ctx, s, plugin) {
		if err := stage(s.Dir, plugin, stagedOp{Op: "rename", Path: "plugins/" + plugin, To: "plugins/" + plugin + ".disabled", Plugin: plugin, Kind: "disable"}); err != nil {
			return err
		}
		m.Audit(by, act, s.Name, plugin+" (al reiniciar)")
		return nil
	}
	if err := os.Rename(p, dst); err != nil {
		return err
	}
	m.Audit(by, act, s.Name, plugin)
	return nil
}

func hasStaged(dir, plugin string) bool {
	for _, o := range readStaged(dir) {
		if o.Plugin == plugin {
			return true
		}
	}
	return false
}

// pluginLoaded: ¿el servidor está corriendo y puede tener ese .jar abierto? Ante la duda, sí.
func (m *Manager) pluginLoaded(ctx context.Context, s *Server, plugin string) bool {
	v, _ := m.View(ctx, s.ID)
	if v == nil || v.State == "offline" {
		return false
	}
	pv, err := m.Plugins(ctx, s.ID)
	if err != nil {
		return true
	}
	for _, p := range pv.Plugins {
		if p.ID == plugin {
			return p.Enabled && p.State != "pending" && p.Pending != "install"
		}
	}
	return false
}

// UnstagePlugin cancela lo que esperaba al reinicio ("" = todo).
func (m *Manager) UnstagePlugin(ctx context.Context, id, plugin, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := unstage(s.Dir, plugin); err != nil {
		return err
	}
	m.Audit(by, "plugin.unstage", s.Name, plugin)
	return nil
}

func (m *Manager) trashDir(id string) string { return filepath.Join(m.Cfg.DataDir, "trash", id) }

// DeletePlugin mueve el .jar a la papelera del panel (data_dir/trash/<servidor>); se puede devolver.
// Si el plugin está cargado, se borra al apagar el servidor (staged = true).
func (m *Manager) DeletePlugin(ctx context.Context, id, plugin, by string) (string, bool, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return "", false, err
	}
	p, isOn, err := pluginFile(s, plugin)
	if err != nil {
		return "", false, err
	}
	if isOn && m.pluginLoaded(ctx, s, plugin) {
		t := fmt.Sprintf("%d-%s", time.Now().UnixMilli(), filepath.Base(p))
		if err := stage(s.Dir, plugin, stagedOp{Op: "remove", Path: "plugins/" + filepath.Base(p), Trash: t, Plugin: plugin, Kind: "delete"}); err != nil {
			return "", false, err
		}
		m.Audit(by, "plugin.delete", s.Name, plugin+" (al reiniciar)")
		return "", true, nil
	}
	unstage(s.Dir, plugin)
	t, err := m.toTrash(s, p)
	if err != nil {
		return "", false, err
	}
	m.Audit(by, "plugin.delete", s.Name, plugin)
	return t, false, nil
}

func (m *Manager) toTrash(s *Server, p string) (string, error) {
	dir := m.trashDir(s.ID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d-%s", time.Now().UnixMilli(), filepath.Base(p))
	if err := moveFile(p, filepath.Join(dir, name)); err != nil {
		return "", err
	}
	// La papelera guarda 30 días.
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 30*24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return name, nil
}

// RestorePlugin devuelve un plugin de la papelera a plugins/ con su nombre de antes.
func (m *Manager) RestorePlugin(ctx context.Context, id, trash, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if trash == "" || trash != filepath.Base(trash) || strings.HasPrefix(trash, ".") {
		return bad("trash", "Eso no está en la papelera.")
	}
	src := filepath.Join(m.trashDir(id), trash)
	if !exists(src) {
		return bad("trash", "Eso ya no está en la papelera.")
	}
	name := trash
	if i := strings.IndexByte(trash, '-'); i > 0 {
		name = trash[i+1:]
	}
	dst := filepath.Join(pluginsDir(s), name)
	if exists(dst) || exists(strings.TrimSuffix(dst, ".disabled")) || exists(dst+".disabled") {
		return bad("plugin", "Ya hay un %s en la carpeta de plugins.", name)
	}
	os.MkdirAll(pluginsDir(s), 0o750)
	if err := moveFile(src, dst); err != nil {
		return err
	}
	m.Audit(by, "plugin.restore", s.Name, name)
	return nil
}

var safeJarName = regexp.MustCompile(`[^A-Za-z0-9._+\-]+`)

func cleanJarName(name, fallback string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSuffix(name, filepath.Ext(name))
	name = strings.Trim(safeJarName.ReplaceAllString(name, "_"), "._-")
	if name == "" {
		name = strings.Trim(safeJarName.ReplaceAllString(fallback, "_"), "._-")
	}
	if name == "" {
		name = "plugin"
	}
	if len(name) > 80 {
		name = name[:80]
	}
	return name + ".jar"
}

// isZipFile mira la firma: un .jar es un zip y empieza con PK\x03\x04. Un zip pegado al final de otro archivo no pasa.
func isZipFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4)
	if _, err := io.ReadFull(f, b); err != nil {
		return false
	}
	return string(b) == "PK\x03\x04"
}

type InstallResult struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Replaced string `json:"replaced,omitempty"` // versión anterior que se fue a la papelera
	Trash    string `json:"trash,omitempty"`
	Staged   bool   `json:"staged,omitempty"` // reemplaza a uno cargado: entra al reiniciar
}

// installJar pone un .jar ya validado en plugins/. Si ese plugin ya estaba, el viejo va a la papelera.
func (m *Manager) installJar(ctx context.Context, s *Server, src, origName string, keepOff bool) (*InstallResult, error) {
	platform, reason := pluginPlatform(s)
	if platform == "" {
		return nil, bad("plugin", "%s", reason)
	}
	if !isZipFile(src) {
		return nil, bad("file", "Ese archivo no es un .jar.")
	}
	meta, err := parseJarMeta(src)
	if err != nil {
		return nil, err
	}
	if !loadsOn(meta.Other, platform) {
		return nil, bad("file", "%s", compatWarn(s, platform, meta))
	}
	dir := pluginsDir(s)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	res := &InstallResult{Name: meta.Name, Version: meta.Version}
	// El mismo plugin con otro archivo: se reemplaza.
	ents, _ := os.ReadDir(dir)
	var old string
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		if !e.Type().IsRegular() || !(strings.HasSuffix(n, ".jar") || strings.HasSuffix(n, ".jar.disabled")) {
			continue
		}
		st, err := e.Info()
		if err != nil {
			continue
		}
		om, err := readJarMeta(filepath.Join(dir, e.Name()), st)
		if err == nil && strings.EqualFold(om.Name, meta.Name) {
			old = e.Name()
			res.Replaced = om.Version
			keepOff = keepOff || strings.HasSuffix(n, ".disabled")
			break
		}
	}
	name := cleanJarName(origName, meta.Name+"-"+meta.Version)
	taken := func(n string) bool {
		if old != "" && (strings.EqualFold(n, old) || strings.EqualFold(n+".disabled", old)) {
			return false
		}
		return exists(filepath.Join(dir, n)) || exists(filepath.Join(dir, n+".disabled"))
	}
	base := strings.TrimSuffix(name, ".jar")
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s-%d.jar", base, i)
	}
	// El viejo está cargado: el cambio espera a que el servidor se apague.
	if old != "" && !strings.HasSuffix(strings.ToLower(old), ".disabled") && m.pluginLoaded(ctx, s, old) {
		if err := os.MkdirAll(stagedDir(s.Dir), 0o750); err != nil {
			return nil, err
		}
		sf := newID() + ".jar"
		if err := copyFile(src, filepath.Join(stagedDir(s.Dir), sf)); err != nil {
			return nil, err
		}
		t := fmt.Sprintf("%d-%s", time.Now().UnixMilli(), old)
		if err := stage(s.Dir, old,
			stagedOp{Op: "remove", Path: "plugins/" + old, Trash: t, Plugin: old, Kind: "update"},
			stagedOp{Op: "place", Path: "plugins/" + name, Src: sf, To: "plugins/" + name, Plugin: old, Kind: "update", Version: meta.Version},
		); err != nil {
			os.Remove(filepath.Join(stagedDir(s.Dir), sf))
			return nil, err
		}
		res.ID, res.Staged = name, true
		return res, nil
	}
	tmp := filepath.Join(dir, ".uc-"+newID()+".part")
	if err := copyFile(src, tmp); err != nil {
		return nil, err
	}
	if old != "" {
		unstage(s.Dir, strings.TrimSuffix(old, ".disabled"))
		t, err := m.toTrash(s, filepath.Join(dir, old))
		if err != nil {
			os.Remove(tmp)
			return nil, err
		}
		res.Trash = t
	}
	final := filepath.Join(dir, name)
	if keepOff {
		final += ".disabled"
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	res.ID = name
	return res, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

// InstallPlugin instala un .jar subido desde la interfaz. Se valida aquí, no solo en el navegador:
// tiene que ser un zip de verdad (firma PK) con el descriptor de un plugin que este servidor cargue.
func (m *Manager) InstallPlugin(ctx context.Context, id, upload, name, by string) (*InstallResult, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(strings.ToLower(name), ".jar") {
		return nil, bad("file", "Solo se aceptan archivos .jar.")
	}
	src, err := m.uploadPath(upload, ".jar")
	if err != nil {
		return nil, bad("upload", "La subida ya no está; vuelve a subir el archivo.")
	}
	defer os.Remove(src)
	res, err := m.installJar(ctx, s, src, name, false)
	if err != nil {
		return nil, err
	}
	m.Audit(by, "plugin.install", s.Name, res.ID)
	return res, nil
}
