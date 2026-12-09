package mc

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// NewSecret es un secreto de reenvío (Velocity) o token (BungeeGuard).
func NewSecret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return strings.NewReplacer("+", "A", "/", "b", "=", "").Replace(base64.StdEncoding.EncodeToString(b))
}

/* ---------- YAML conservando comentarios ---------- */

func loadYAML(path string) (*yaml.Node, error) {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var doc yaml.Node
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return nil, fmt.Errorf("%s no se puede leer: %w", filepath.Base(path), err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	return &doc, nil
}

func saveYAML(path string, doc *yaml.Node) error {
	b, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(path), 0o750)
	return writeAtomic(path, b, 0o640)
}

func scalar(v any) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode}
	switch x := v.(type) {
	case bool:
		n.Tag, n.Value = "!!bool", strconv.FormatBool(x)
	case int:
		n.Tag, n.Value = "!!int", strconv.Itoa(x)
	case string:
		n.Tag, n.Value = "!!str", x
	}
	return n
}

// setYAML pone value en la ruta (crea los mapas que falten).
func setYAML(doc *yaml.Node, path []string, value *yaml.Node) {
	m := doc.Content[0]
	for i, k := range path {
		var next *yaml.Node
		for j := 0; j+1 < len(m.Content); j += 2 {
			if m.Content[j].Value == k {
				next = m.Content[j+1]
				if i == len(path)-1 {
					m.Content[j+1] = value
					return
				}
			}
		}
		if next == nil {
			key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}
			if i == len(path)-1 {
				m.Content = append(m.Content, key, value)
				return
			}
			next = &yaml.Node{Kind: yaml.MappingNode}
			m.Content = append(m.Content, key, next)
		}
		if next.Kind != yaml.MappingNode {
			next.Kind, next.Tag, next.Value, next.Content = yaml.MappingNode, "", "", nil
		}
		m = next
	}
}

// EditYAML aplica cambios (ruta separada por puntos → valor) a un archivo YAML.
func EditYAML(path string, changes map[string]any) error {
	doc, err := loadYAML(path)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(changes))
	for k := range changes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		setYAML(doc, strings.Split(k, "."), scalar(changes[k]))
	}
	return saveYAML(path, doc)
}

/* ---------- Servidor detrás de un proxy ---------- */

// Backend es cómo debe quedar un servidor detrás de un proxy.
type Backend struct {
	Port       int
	Forwarding string // modern, bungeeguard, legacy
	Secret     string
	Version    string
	Software   string
	// Public: el proxy está en otra máquina, así que el servidor escucha en todas las interfaces.
	Public bool
}

// JoinProxy deja un servidor escuchando solo en 127.0.0.1 (o en todas, si el proxy está en otra máquina)
// y aceptando el reenvío del proxy.
func JoinProxy(dir string, b Backend) error {
	p, err := ReadProps(filepath.Join(dir, "server.properties"))
	if err != nil {
		p = ParseProps("")
	}
	if b.Public {
		p.Set("server-ip", "")
	} else {
		p.Set("server-ip", "127.0.0.1")
	}
	p.Set("server-port", strconv.Itoa(b.Port))
	// La cuenta la verifica el proxy; el servidor de atrás confía en lo que le reenvía.
	p.Set("online-mode", "false")
	if err := p.Write(filepath.Join(dir, "server.properties")); err != nil {
		return err
	}
	switch b.Forwarding {
	case "modern":
		if err := setVelocitySupport(dir, b.Version, true, b.Secret); err != nil {
			return err
		}
		return EditYAML(filepath.Join(dir, "spigot.yml"), map[string]any{"settings.bungeecord": false})
	default:
		setVelocitySupport(dir, b.Version, false, "")
		if err := EditYAML(filepath.Join(dir, "spigot.yml"), map[string]any{"settings.bungeecord": true}); err != nil {
			return err
		}
		if paperSpigot(b.Software, b.Version) {
			// PaperSpigot 1.8 devuelve bukkit.yml en spigot().getConfig(), que es donde mira BungeeGuard.
			if err := EditYAML(filepath.Join(dir, "bukkit.yml"), map[string]any{"settings.bungeecord": true}); err != nil {
				return err
			}
		}
		if b.Forwarding == "bungeeguard" {
			// El jar de BungeeGuard lo pone quien llama; aquí solo el token que acepta.
			return writeAtomic(filepath.Join(dir, "plugins", "BungeeGuard", "config.yml"), []byte("allowed-tokens:\n  - "+strconv.Quote(b.Secret)+"\n"), 0o640)
		}
		return nil
	}
}

// LeaveProxy devuelve un servidor a escuchar solo, verificando cuentas él mismo.
func LeaveProxy(dir string, port int, version string) error {
	p, err := ReadProps(filepath.Join(dir, "server.properties"))
	if err != nil {
		return err
	}
	p.Set("server-ip", "")
	p.Set("server-port", strconv.Itoa(port))
	p.Set("online-mode", "true")
	if err := p.Write(filepath.Join(dir, "server.properties")); err != nil {
		return err
	}
	setVelocitySupport(dir, version, false, "")
	if version != "" && CompareVersions(version, "1.9") < 0 && exists(filepath.Join(dir, "bukkit.yml")) {
		EditYAML(filepath.Join(dir, "bukkit.yml"), map[string]any{"settings.bungeecord": false})
	}
	return EditYAML(filepath.Join(dir, "spigot.yml"), map[string]any{"settings.bungeecord": false})
}

// paperSpigot: Paper anterior a 1.9 (PaperSpigot).
func paperSpigot(sw, version string) bool {
	return sw == Paper && version != "" && CompareVersions(version, "1.9") < 0
}

// setVelocitySupport: desde 1.19 va en config/paper-global.yml; antes, en paper.yml.
func setVelocitySupport(dir, version string, on bool, secret string) error {
	if version != "" && CompareVersions(version, "1.19") < 0 {
		path := filepath.Join(dir, "paper.yml")
		if !on && !exists(path) {
			return nil
		}
		c := map[string]any{"settings.velocity-support.enabled": on, "settings.velocity-support.online-mode": true}
		if on {
			c["settings.velocity-support.secret"] = secret
		}
		return EditYAML(path, c)
	}
	path := filepath.Join(dir, "config", "paper-global.yml")
	if !on && !exists(path) {
		return nil
	}
	c := map[string]any{"proxies.velocity.enabled": on, "proxies.velocity.online-mode": true}
	if on {
		c["proxies.velocity.secret"] = secret
	}
	return EditYAML(path, c)
}

/* ---------- Configuración del proxy ---------- */

// Network es la red que reparte un proxy.
type Network struct {
	Port       int
	Online     bool
	Forwarding string
	Secret     string
	Motd       string
	ShowMax    int
	Servers    []ProxyServer
	Try        []string
	Hosts      []ProxyForcedHost
}

func tomlString(s string) string { return strconv.Quote(s) }

// WriteVelocity escribe velocity.toml. Si ya existe, cambia solo lo que maneja el panel y deja el resto.
func WriteVelocity(dir string, n Network) error {
	if err := writeAtomic(filepath.Join(dir, "forwarding.secret"), []byte(n.Secret), 0o600); err != nil {
		return err
	}
	path := filepath.Join(dir, "velocity.toml")
	text := ""
	if b, err := os.ReadFile(path); err == nil {
		text = string(b)
	} else {
		text = `config-version = "2.7"
bind = "0.0.0.0:25577"
motd = "<#09add3>Un servidor de Minecraft"
show-max-players = 500
online-mode = true
force-key-authentication = true
prevent-client-proxy-connections = false
player-info-forwarding-mode = "modern"
forwarding-secret-file = "forwarding.secret"
announce-forge = false
kick-existing-players = false
ping-passthrough = "DISABLED"
enable-player-address-logging = true

[servers]
try = []

[forced-hosts]

[advanced]
compression-threshold = 256
compression-level = -1
login-ratelimit = 3000
connection-timeout = 5000
read-timeout = 30000
haproxy-protocol = false
tcp-fast-open = false
bungee-plugin-message-channel = true
show-ping-requests = false
failover-on-unexpected-server-disconnect = true
announce-proxy-commands = true
log-command-executions = false
log-player-connections = true
accepts-transfers = false

[query]
enabled = false
port = 25577
map = "Velocity"
show-plugins = false
`
	}
	mode := n.Forwarding
	if mode == "" {
		mode = "none"
	}
	text = setTomlTop(text, "bind", tomlString(fmt.Sprintf("0.0.0.0:%d", n.Port)))
	text = setTomlTop(text, "online-mode", strconv.FormatBool(n.Online))
	text = setTomlTop(text, "player-info-forwarding-mode", tomlString(mode))
	text = setTomlTop(text, "forwarding-secret-file", tomlString("forwarding.secret"))
	if n.Motd != "" {
		text = setTomlTop(text, "motd", tomlString(n.Motd))
	}
	if n.ShowMax > 0 {
		text = setTomlTop(text, "show-max-players", strconv.Itoa(n.ShowMax))
	}
	var servers []string
	for _, s := range n.Servers {
		servers = append(servers, fmt.Sprintf("%s = %s", tomlKey(s.Name), tomlString(fmt.Sprintf("%s:%d", s.Host, s.Port))))
	}
	tries := make([]string, len(n.Try))
	for i, t := range n.Try {
		tries[i] = tomlString(t)
	}
	servers = append(servers, "try = ["+strings.Join(tries, ", ")+"]")
	text = setTomlSection(text, "servers", servers)
	var hosts []string
	for _, h := range n.Hosts {
		hosts = append(hosts, fmt.Sprintf("%s = [%s]", tomlString(h.Domain), tomlString(h.To)))
	}
	text = setTomlSection(text, "forced-hosts", hosts)
	return writeAtomic(path, []byte(text), 0o640)
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKey(k string) string {
	if bareKey.MatchString(k) {
		return k
	}
	return tomlString(k)
}

// setTomlTop cambia una clave de nivel superior (antes de la primera [sección]).
func setTomlTop(text, key, value string) string {
	lines := strings.Split(text, "\n")
	firstSection := len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			firstSection = i
			break
		}
		if k, _, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = key + " = " + value
			return strings.Join(lines, "\n")
		}
	}
	out := append([]string{}, lines[:firstSection]...)
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	out = append(out, key+" = "+value, "")
	out = append(out, lines[firstSection:]...)
	return strings.Join(out, "\n")
}

// setTomlSection reemplaza el contenido de [name] (sin tocar los comentarios de encabezado).
func setTomlSection(text, name string, body []string) string {
	lines := strings.Split(text, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "["+name+"]" {
			start = i
			break
		}
	}
	if start < 0 {
		return strings.TrimRight(text, "\n") + "\n\n[" + name + "]\n" + strings.Join(body, "\n") + "\n"
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "[") {
			end = i
			break
		}
	}
	// Se conservan los comentarios que había en la sección; las claves se reemplazan.
	var kept []string
	for _, l := range lines[start+1 : end] {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "#") {
			kept = append(kept, l)
		}
	}
	out := append([]string{}, lines[:start+1]...)
	out = append(out, kept...)
	out = append(out, body...)
	out = append(out, "")
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n")
}

// WriteBungee escribe config.yml de BungeeCord con la red.
func WriteBungee(dir string, n Network) error {
	path := filepath.Join(dir, "config.yml")
	doc, err := loadYAML(path)
	if err != nil {
		return err
	}
	// El protocolo PROXY se cambia desde Ajustes: al reescribir la red se conserva.
	haproxy := false
	if l := bungeeListener(doc); l != nil {
		if n := mapGet(l, "proxy_protocol"); n != nil {
			haproxy = n.Value == "true"
		}
	}
	setYAML(doc, []string{"online_mode"}, scalar(n.Online))
	setYAML(doc, []string{"ip_forward"}, scalar(n.Forwarding != "none" && n.Forwarding != ""))
	servers := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range n.Servers {
		srv := &yaml.Node{Kind: yaml.MappingNode}
		srv.Content = append(srv.Content,
			scalar("motd"), scalar(s.Name),
			scalar("address"), scalar(fmt.Sprintf("%s:%d", s.Host, s.Port)),
			scalar("restricted"), scalar(false))
		servers.Content = append(servers.Content, scalar(s.Name), srv)
	}
	setYAML(doc, []string{"servers"}, servers)

	l := &yaml.Node{Kind: yaml.MappingNode}
	prio := &yaml.Node{Kind: yaml.SequenceNode}
	for _, t := range n.Try {
		prio.Content = append(prio.Content, scalar(t))
	}
	forced := &yaml.Node{Kind: yaml.MappingNode}
	for _, h := range n.Hosts {
		forced.Content = append(forced.Content, scalar(h.Domain), scalar(h.To))
	}
	motd := n.Motd
	if motd == "" {
		motd = "Un servidor de Minecraft"
	}
	show := n.ShowMax
	if show == 0 {
		show = 500
	}
	l.Content = append(l.Content,
		scalar("host"), scalar(fmt.Sprintf("0.0.0.0:%d", n.Port)),
		scalar("query_port"), scalar(n.Port),
		scalar("motd"), scalar(motd),
		scalar("max_players"), scalar(show),
		scalar("priorities"), prio,
		scalar("forced_hosts"), forced,
		scalar("tab_list"), scalar("GLOBAL_PING"),
		scalar("bind_local_address"), scalar(true),
		scalar("ping_passthrough"), scalar(false),
		scalar("force_default_server"), scalar(false),
		scalar("tab_size"), scalar(60),
		scalar("query_enabled"), scalar(false),
		scalar("proxy_protocol"), scalar(haproxy),
	)
	setYAML(doc, []string{"listeners"}, &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{l}})
	if err := saveYAML(path, doc); err != nil {
		return err
	}
	if n.Forwarding == "bungeeguard" {
		os.MkdirAll(filepath.Join(dir, "plugins", "BungeeGuard"), 0o750)
		return writeAtomic(filepath.Join(dir, "plugins", "BungeeGuard", "token.yml"), []byte("token: "+n.Secret+"\n"), 0o600)
	}
	return nil
}

// AcceptEULA deja eula=true. Solo se llama cuando quien usa el panel aceptó el EULA de Mojang.
func AcceptEULA(dir string) error {
	return writeAtomic(filepath.Join(dir, "eula.txt"), []byte("# Aceptado desde UltraConsole (https://aka.ms/MinecraftEULA)\neula=true\n"), 0o640)
}
