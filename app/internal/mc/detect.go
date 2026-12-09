package mc

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"
)

// Detected es lo que se sabe de una carpeta tras leerla. Kind vacío: no parece un servidor.
type Detected struct {
	Dir        string        `json:"dir"`
	Kind       string        `json:"kind"` // server, proxy o ""
	Software   string        `json:"software"`
	Version    string        `json:"version"`
	Build      string        `json:"build,omitempty"`
	Jar        string        `json:"jar,omitempty"`
	Jars       []string      `json:"jars,omitempty"`
	Port       int           `json:"port,omitempty"`
	IP         string        `json:"ip,omitempty"`
	MaxPlayers int           `json:"maxPlayers,omitempty"`
	OnlineMode bool          `json:"onlineMode"`
	Motd       string        `json:"motd,omitempty"`
	Props      bool          `json:"props"`
	EULA       bool          `json:"eula"`
	EULAFile   bool          `json:"eulaFile"`
	Worlds     []World       `json:"worlds,omitempty"`
	Plugins    []string      `json:"plugins,omitempty"`
	Via        string        `json:"via,omitempty"`
	Start      *StartScript  `json:"start,omitempty"`
	Size       int64         `json:"size"`
	Proxy      *ProxyConfig  `json:"proxy,omitempty"`
	Running    *Process      `json:"running,omitempty"`
	RCON       *RCONConfig   `json:"rcon,omitempty"`
	Velocity   *BackendProxy `json:"velocity,omitempty"`
	Bungee     bool          `json:"bungee,omitempty"`
}

type World struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type StartScript struct {
	File  string `json:"file"`
	RAMMB int    `json:"ramMB,omitempty"`
	Flags string `json:"flags,omitempty"`
	Aikar bool   `json:"aikar"`
}

type RCONConfig struct {
	Port     int    `json:"port"`
	Password string `json:"-"`
}

// BackendProxy: lo que dice config/paper-global.yml sobre un proxy Velocity delante.
type BackendProxy struct {
	Enabled bool   `json:"enabled"`
	Secret  string `json:"-"`
}

// ProxyConfig es lo leído de velocity.toml o del config.yml de BungeeCord.
type ProxyConfig struct {
	Port       int               `json:"port"`
	Host       string            `json:"host"`
	Forwarding string            `json:"forwarding"`
	Secret     string            `json:"-"`
	Online     bool              `json:"online"`
	Motd       string            `json:"motd"`
	ShowMax    int               `json:"showMax"`
	Servers    []ProxyServer     `json:"servers"`
	Try        []string          `json:"try"`
	Hosts      []ProxyForcedHost `json:"hosts"`
}

type ProxyServer struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

type ProxyForcedHost struct {
	Domain string `json:"domain"`
	To     string `json:"to"`
}

var jarName = regexp.MustCompile(`(?i)^(paper|purpur|folia|spigot|craftbukkit|velocity|waterfall|bungeecord|pufferfish|leaf|minecraft_server|server)[-_.]?([0-9][0-9a-z.\-]*?)?(?:[-_.](\d+|b\d+))?\.jar$`)

// Detect lee una carpeta sin modificarla. Lo usan tanto el panel (en su carpeta) como el ayudante (en cualquier otra).
func Detect(dir string) (*Detected, error) {
	st, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, &fs.PathError{Op: "leer", Path: dir, Err: fs.ErrInvalid}
	}
	d := &Detected{Dir: dir, OnlineMode: true}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
			d.Jars = append(d.Jars, e.Name())
		}
	}

	// Script de arranque: dice cuál jar se usa y con cuánta memoria.
	d.Start = findStartScript(dir, ents)
	d.Jar = pickJar(dir, d.Jars, d.Start)
	if d.Jar != "" {
		d.Software, d.Version, d.Build = identifyJar(filepath.Join(dir, d.Jar))
	}

	switch {
	case exists(filepath.Join(dir, "velocity.toml")):
		d.Kind = "proxy"
		if d.Software == "" || !IsProxy(d.Software) {
			d.Software = Velocity
		}
		d.Proxy = readVelocity(dir)
	case d.Software == BungeeCord || (exists(filepath.Join(dir, "config.yml")) && !exists(filepath.Join(dir, "server.properties")) && isBungeeConfig(filepath.Join(dir, "config.yml"))):
		d.Kind = "proxy"
		d.Software = BungeeCord
		d.Proxy = readBungee(dir)
	case exists(filepath.Join(dir, "server.properties")) || (d.Jar != "" && d.Software != ""):
		d.Kind = "server"
	}
	if d.Kind == "" {
		return d, nil
	}

	if d.Kind == "server" {
		if p, err := ReadProps(filepath.Join(dir, "server.properties")); err == nil {
			d.Props = true
			d.Port, _ = strconv.Atoi(p.Value("server-port", "25565"))
			d.IP = p.Value("server-ip", "")
			d.MaxPlayers, _ = strconv.Atoi(p.Value("max-players", "20"))
			d.OnlineMode = p.Value("online-mode", "true") == "true"
			d.Motd = p.Value("motd", "")
			if p.Value("enable-rcon", "false") == "true" {
				port, _ := strconv.Atoi(p.Value("rcon.port", "25575"))
				d.RCON = &RCONConfig{Port: port, Password: p.Value("rcon.password", "")}
			}
			level := p.Value("level-name", "world")
			d.Worlds = findWorlds(dir, level)
		} else {
			d.Port = 25565
			d.Worlds = findWorlds(dir, "world")
		}
		if b, err := os.ReadFile(filepath.Join(dir, "eula.txt")); err == nil {
			d.EULAFile = true
			d.EULA = regexp.MustCompile(`(?m)^\s*eula\s*=\s*true\s*$`).Match(b)
		}
		d.Velocity = readPaperProxy(dir)
		if b, err := os.ReadFile(filepath.Join(dir, "spigot.yml")); err == nil {
			var y struct {
				Settings struct {
					Bungeecord bool `yaml:"bungeecord"`
				} `yaml:"settings"`
			}
			if yaml.Unmarshal(b, &y) == nil {
				d.Bungee = y.Settings.Bungeecord
			}
		}
	} else if d.Proxy != nil {
		d.Port = d.Proxy.Port
		d.IP = d.Proxy.Host
		d.OnlineMode = d.Proxy.Online
		d.MaxPlayers = d.Proxy.ShowMax
		d.Motd = d.Proxy.Motd
	}
	d.Plugins, d.Via = listPlugins(dir)
	d.Size = dirSize(dir, 4*time.Second)
	return d, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

var xmx = regexp.MustCompile(`-Xmx(\d+)([GgMm])`)

func findStartScript(dir string, ents []os.DirEntry) *StartScript {
	var cands []string
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		if !e.IsDir() && (strings.HasSuffix(n, ".sh") || strings.HasSuffix(n, ".bat") || n == "start" || n == "run") {
			cands = append(cands, e.Name())
		}
	}
	// Los nombres de siempre primero.
	sort.SliceStable(cands, func(i, j int) bool { return scriptRank(cands[i]) < scriptRank(cands[j]) })
	for _, c := range cands {
		b, err := os.ReadFile(filepath.Join(dir, c))
		if err != nil || len(b) > 64<<10 {
			continue
		}
		text := string(b)
		if !strings.Contains(text, "java") || !strings.Contains(text, ".jar") {
			continue
		}
		s := &StartScript{File: c}
		if m := xmx.FindStringSubmatch(text); m != nil {
			n, _ := strconv.Atoi(m[1])
			if strings.EqualFold(m[2], "g") {
				n *= 1024
			}
			s.RAMMB = n
		}
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "java") && strings.Contains(l, ".jar") {
				s.Flags = strings.TrimSpace(l)
				break
			}
		}
		s.Aikar = strings.Contains(text, "G1NewSizePercent") || strings.Contains(text, "aikar")
		return s
	}
	return nil
}

func scriptRank(n string) int {
	switch strings.ToLower(n) {
	case "start.sh":
		return 0
	case "run.sh":
		return 1
	case "launch.sh":
		return 2
	}
	return 5
}

func pickJar(dir string, jars []string, start *StartScript) string {
	if len(jars) == 0 {
		return ""
	}
	if start != nil {
		for _, j := range jars {
			if strings.Contains(start.Flags, j) {
				return j
			}
		}
	}
	for _, j := range jars {
		if m := jarName.FindStringSubmatch(j); m != nil {
			return j
		}
	}
	// El más grande suele ser el servidor.
	best, size := "", int64(-1)
	for _, j := range jars {
		if st, err := os.Stat(filepath.Join(dir, j)); err == nil && st.Size() > size {
			best, size = j, st.Size()
		}
	}
	return best
}

// identifyJar mira el nombre y, si hace falta, lo de dentro del jar.
func identifyJar(path string) (sw, version, build string) {
	name := filepath.Base(path)
	if m := jarName.FindStringSubmatch(name); m != nil {
		switch strings.ToLower(m[1]) {
		case "paper", "pufferfish", "leaf":
			sw = Paper
		case "purpur":
			sw = Purpur
		case "folia":
			sw = Folia
		case "spigot", "craftbukkit":
			sw = Spigot
		case "velocity":
			sw = Velocity
		case "waterfall", "bungeecord":
			sw = BungeeCord
		case "minecraft_server":
			sw = "vanilla"
		}
		version = strings.TrimSuffix(m[2], ".")
		build = strings.TrimPrefix(m[3], "b")
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return
	}
	defer z.Close()
	var manifest string
	for _, f := range z.File {
		switch {
		case f.Name == "version.json" && version == "":
			var v struct {
				ID string `json:"id"`
			}
			if readZipJSON(f, &v) == nil {
				version = v.ID
			}
		case f.Name == "META-INF/MANIFEST.MF":
			manifest = readZipText(f, 16<<10)
		case f.Name == "META-INF/versions.list" && sw == "":
			if t := readZipText(f, 4<<10); strings.Contains(t, "purpur") {
				sw = Purpur
			} else if strings.Contains(t, "folia") {
				sw = Folia
			} else if strings.Contains(t, "paper") {
				sw = Paper
			}
		case strings.HasPrefix(f.Name, "com/velocitypowered/proxy/") && sw == "":
			sw = Velocity
		case strings.HasPrefix(f.Name, "net/md_5/bungee/") && sw == "":
			sw = BungeeCord
		case strings.HasPrefix(f.Name, "net/fabricmc/") && sw == "":
			sw = "fabric"
		case strings.HasPrefix(f.Name, "org/spigotmc/") && sw == "":
			sw = Spigot
		}
	}
	if manifest != "" {
		for _, l := range strings.Split(manifest, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(l), ": ")
			if !ok {
				continue
			}
			switch k {
			case "Implementation-Title":
				if sw == "" && strings.Contains(strings.ToLower(v), "velocity") {
					sw = Velocity
				}
			case "Implementation-Version":
				// Velocity: "3.4.0-SNAPSHOT (git-abc123-b485)"
				if sw == Velocity && version == "" {
					version = strings.Fields(v)[0]
					if m := regexp.MustCompile(`-b(\d+)\)`).FindStringSubmatch(v); m != nil {
						build = m[1]
					}
				}
			}
		}
	}
	if sw == "" && version != "" {
		sw = "vanilla"
	}
	return
}

func readZipJSON(f *zip.File, v any) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	return json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(v)
}

func readZipText(f *zip.File, max int64) string {
	r, err := f.Open()
	if err != nil {
		return ""
	}
	defer r.Close()
	b, _ := io.ReadAll(io.LimitReader(r, max))
	return strings.ReplaceAll(string(b), "\r", "")
}

func findWorlds(dir, level string) []World {
	var out []World
	for _, n := range []string{level, level + "_nether", level + "_the_end"} {
		p := filepath.Join(dir, n)
		if exists(filepath.Join(p, "level.dat")) {
			out = append(out, World{Name: n, Size: dirSize(p, 2*time.Second)})
		}
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if !e.IsDir() || e.Name() == level || e.Name() == level+"_nether" || e.Name() == level+"_the_end" {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if exists(filepath.Join(p, "level.dat")) {
			out = append(out, World{Name: e.Name(), Size: dirSize(p, 2*time.Second)})
		}
	}
	return out
}

func listPlugins(dir string) (names []string, via string) {
	ents, err := os.ReadDir(filepath.Join(dir, "plugins"))
	if err != nil {
		return nil, ""
	}
	re := regexp.MustCompile(`(?i)^(.+?)[-_ ]v?(\d[\w.\-+]*)?\.jar$`)
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(n), ".jar") {
			continue
		}
		base, ver := strings.TrimSuffix(n, ".jar"), ""
		if m := re.FindStringSubmatch(n); m != nil {
			base, ver = m[1], m[2]
		}
		names = append(names, base)
		if strings.EqualFold(base, "ViaVersion") {
			via = strings.TrimSuffix(ver, "-SNAPSHOT")
			if via == "" {
				via = "?"
			}
		}
	}
	sort.Strings(names)
	return names, via
}

// dirSize suma tamaños hasta que se acaba el tiempo; en carpetas enormes es una aproximación por abajo.
func dirSize(dir string, limit time.Duration) int64 {
	var total int64
	deadline := time.Now().Add(limit)
	filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if time.Now().After(deadline) {
			return filepath.SkipAll
		}
		if e.Type().IsRegular() {
			if i, err := e.Info(); err == nil {
				total += i.Size()
			}
		}
		return nil
	})
	return total
}

func splitHostPort(s string, def int) (string, int) {
	s = strings.TrimSpace(s)
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return s, def
	}
	p, err := strconv.Atoi(s[i+1:])
	if err != nil {
		return s, def
	}
	return strings.Trim(s[:i], "[]"), p
}

/* ---------- Proxies ---------- */

func readVelocity(dir string) *ProxyConfig {
	var raw map[string]any
	if _, err := toml.DecodeFile(filepath.Join(dir, "velocity.toml"), &raw); err != nil {
		return &ProxyConfig{Port: 25577, Online: true, Forwarding: "none"}
	}
	str := func(k string) string { s, _ := raw[k].(string); return s }
	c := &ProxyConfig{Online: true, Forwarding: "none"}
	c.Host, c.Port = splitHostPort(str("bind"), 25577)
	if v, ok := raw["online-mode"].(bool); ok {
		c.Online = v
	}
	if f := str("player-info-forwarding-mode"); f != "" {
		c.Forwarding = strings.ToLower(f)
	}
	c.Motd = str("motd")
	if n, ok := raw["show-max-players"].(int64); ok {
		c.ShowMax = int(n)
	}
	if f := str("forwarding-secret-file"); f != "" {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			c.Secret = strings.TrimSpace(string(b))
		}
	}
	if s, ok := raw["servers"].(map[string]any); ok {
		for name, v := range s {
			if name == "try" {
				for _, t := range asList(v) {
					c.Try = append(c.Try, t)
				}
				continue
			}
			if addr, ok := v.(string); ok {
				h, p := splitHostPort(addr, 25565)
				c.Servers = append(c.Servers, ProxyServer{Name: name, Host: h, Port: p})
			}
		}
	}
	if fh, ok := raw["forced-hosts"].(map[string]any); ok {
		for domain, v := range fh {
			if to := asList(v); len(to) > 0 {
				c.Hosts = append(c.Hosts, ProxyForcedHost{Domain: domain, To: to[0]})
			}
		}
	}
	sortProxy(c)
	return c
}

func asList(v any) []string {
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

func sortProxy(c *ProxyConfig) {
	sort.Slice(c.Servers, func(i, j int) bool {
		ti, tj := indexOf(c.Try, c.Servers[i].Name), indexOf(c.Try, c.Servers[j].Name)
		if ti != tj {
			if ti < 0 {
				return false
			}
			if tj < 0 {
				return true
			}
			return ti < tj
		}
		return c.Servers[i].Name < c.Servers[j].Name
	})
	sort.Slice(c.Hosts, func(i, j int) bool { return c.Hosts[i].Domain < c.Hosts[j].Domain })
}

func indexOf(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}

func isBungeeConfig(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	t := string(b)
	return strings.Contains(t, "listeners:") && strings.Contains(t, "servers:")
}

type bungeeConfig struct {
	OnlineMode bool `yaml:"online_mode"`
	IPForward  bool `yaml:"ip_forward"`
	Listeners  []struct {
		Host        string            `yaml:"host"`
		MaxPlayers  int               `yaml:"max_players"`
		Motd        string            `yaml:"motd"`
		Priorities  []string          `yaml:"priorities"`
		ForcedHosts map[string]string `yaml:"forced_hosts"`
	} `yaml:"listeners"`
	Servers map[string]struct {
		Address string `yaml:"address"`
	} `yaml:"servers"`
}

func readBungee(dir string) *ProxyConfig {
	c := &ProxyConfig{Port: 25577, Online: true, Forwarding: "none"}
	b, err := os.ReadFile(filepath.Join(dir, "config.yml"))
	if err != nil {
		return c
	}
	var y bungeeConfig
	y.OnlineMode = true
	if yaml.Unmarshal(b, &y) != nil {
		return c
	}
	c.Online = y.OnlineMode
	if y.IPForward {
		c.Forwarding = "legacy"
		if exists(filepath.Join(dir, "plugins", "BungeeGuard", "token.yml")) || hasPlugin(dir, "BungeeGuard") {
			c.Forwarding = "bungeeguard"
		}
	}
	if len(y.Listeners) > 0 {
		l := y.Listeners[0]
		c.Host, c.Port = splitHostPort(l.Host, 25577)
		c.ShowMax = l.MaxPlayers
		c.Motd = l.Motd
		c.Try = l.Priorities
		for d, to := range l.ForcedHosts {
			c.Hosts = append(c.Hosts, ProxyForcedHost{Domain: d, To: to})
		}
	}
	for name, s := range y.Servers {
		h, p := splitHostPort(s.Address, 25565)
		c.Servers = append(c.Servers, ProxyServer{Name: name, Host: h, Port: p})
	}
	sortProxy(c)
	return c
}

func hasPlugin(dir, name string) bool {
	names, _ := listPlugins(dir)
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func readPaperProxy(dir string) *BackendProxy {
	b, err := os.ReadFile(filepath.Join(dir, "config", "paper-global.yml"))
	if err != nil {
		return nil
	}
	var y struct {
		Proxies struct {
			Velocity struct {
				Enabled bool   `yaml:"enabled"`
				Secret  string `yaml:"secret"`
			} `yaml:"velocity"`
		} `yaml:"proxies"`
	}
	if yaml.Unmarshal(b, &y) != nil {
		return nil
	}
	return &BackendProxy{Enabled: y.Proxies.Velocity.Enabled, Secret: y.Proxies.Velocity.Secret}
}

/* ---------- Explorar carpetas ---------- */

// Entry es una subcarpeta al explorar la máquina.
type Entry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Modified int64  `json:"modified"`
	Server   *Hint  `json:"server,omitempty"`
}

// Hint es lo que se puede decir de una carpeta sin leerla entera.
type Hint struct {
	Kind     string `json:"kind"`
	Software string `json:"software"`
	Version  string `json:"version,omitempty"`
}

// List devuelve las subcarpetas de dir (sin ocultas), marcando las que parecen un servidor.
func List(dir string) ([]Entry, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		// Solo carpetas reales: los enlaces simbólicos se muestran por su destino al entrar, no aquí.
		if !e.IsDir() {
			continue
		}
		en := Entry{Name: e.Name(), Path: p}
		if i, err := e.Info(); err == nil {
			en.Modified = i.ModTime().UnixMilli()
		}
		en.Server = quickHint(p)
		out = append(out, en)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Server != nil) != (out[j].Server != nil) {
			return out[i].Server != nil
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func quickHint(dir string) *Hint {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var jars []string
	has := map[string]bool{}
	for _, e := range ents {
		n := e.Name()
		has[n] = true
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(n), ".jar") {
			jars = append(jars, n)
		}
	}
	h := &Hint{}
	for _, j := range jars {
		if m := jarName.FindStringSubmatch(j); m != nil {
			sw, v, _ := identifyNameOnly(m)
			if sw != "" {
				h.Software, h.Version = sw, v
				break
			}
		}
	}
	switch {
	case has["velocity.toml"]:
		h.Kind = "proxy"
		if h.Software == "" {
			h.Software = Velocity
		}
	case has["config.yml"] && !has["server.properties"] && (h.Software == BungeeCord || isBungeeConfig(filepath.Join(dir, "config.yml"))):
		h.Kind, h.Software = "proxy", BungeeCord
	case has["server.properties"]:
		h.Kind = "server"
	default:
		return nil
	}
	if h.Software == "" && len(jars) > 0 {
		h.Software, h.Version, _ = identifyJar(filepath.Join(dir, pickJar(dir, jars, nil)))
	}
	return h
}

func identifyNameOnly(m []string) (sw, version, build string) {
	switch strings.ToLower(m[1]) {
	case "paper", "pufferfish", "leaf":
		sw = Paper
	case "purpur":
		sw = Purpur
	case "folia":
		sw = Folia
	case "spigot", "craftbukkit":
		sw = Spigot
	case "velocity":
		sw = Velocity
	case "waterfall", "bungeecord":
		sw = BungeeCord
	}
	return sw, strings.TrimSuffix(m[2], "."), m[3]
}

// ReadLines lee como mucho n líneas finales de un archivo (para el registro de la consola).
func ReadLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	return lines
}

// IdentifyJar dice qué software y versión es un jar suelto.
func IdentifyJar(path string) (sw, version, build string) { return identifyJar(path) }
