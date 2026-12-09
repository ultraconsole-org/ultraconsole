package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"ultraconsole/internal/mc"
)

// Ajustes de un servidor tal como los muestra la página de Ajustes: server.properties (o la configuración del
// proxy) y lo que vive en el registro (memoria, Java, jar, flags, reinicio automático).

type propField struct {
	key  string
	kind string // str, int, bool
	def  string
	min  int
	max  int
	live func(v string) string // comando para aplicarlo sin reiniciar
}

var propFields = map[string]propField{
	"motd":      {key: "motd", kind: "str", def: "A Minecraft Server"},
	"max":       {key: "max-players", kind: "int", def: "20", min: 1, max: 1000},
	"gamemode":  {key: "gamemode", kind: "mode", def: "survival", live: func(v string) string { return "defaultgamemode " + v }},
	"hardcore":  {key: "hardcore", kind: "bool", def: "false"},
	"cmdblock":  {key: "enable-command-block", kind: "bool", def: "false"},
	"online":    {key: "online-mode", kind: "bool", def: "true"},
	"whitelist": {key: "white-list", kind: "bool", def: "false", live: func(v string) string { return map[string]string{"true": "whitelist on", "false": "whitelist off"}[v] }},
	"enforce":   {key: "enforce-whitelist", kind: "bool", def: "false"},
	"spawnprot": {key: "spawn-protection", kind: "int", def: "16", min: 0, max: 64},
	"ip":        {key: "server-ip", kind: "ip", def: ""},
	"rcon":      {key: "enable-rcon", kind: "bool", def: "false"},
	"mgmt":      {key: "management-server-enabled", kind: "bool", def: "false"},
	"view":      {key: "view-distance", kind: "int", def: "10", min: 2, max: 32},
	"sim":       {key: "simulation-distance", kind: "int", def: "10", min: 2, max: 32},
	"sync":      {key: "sync-chunk-writes", kind: "bool", def: "true"},
}

var gamemodes = []string{"survival", "creative", "adventure", "spectator"}

type SettingsView struct {
	Values map[string]any `json:"values"`
	Java   []int          `json:"java"`
	Jars   []string       `json:"jars"`
	MinMB  int            `json:"minMB"`
	MaxMB  int            `json:"maxMB"`
}

func autoRestart(meta json.RawMessage) bool {
	var v struct {
		A *bool `json:"autorestart"`
	}
	json.Unmarshal(meta, &v)
	return v.A == nil || *v.A
}

func javaChoices(s *Server) []int {
	min := 17
	if s.Kind == "server" {
		min = mc.JavaGuess(s.Version)
	} else if strings.HasPrefix(s.Version, "4.") {
		min = 25
	}
	var out []int
	for _, j := range []int{8, 11, 16, 17, 21, 25} {
		if j >= min {
			out = append(out, j)
		}
	}
	if !slices.Contains(out, s.Java) && s.Java > 0 {
		out = append([]int{s.Java}, out...)
	}
	return out
}

func serverJars(dir string) []string {
	var out []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if e.Type().IsRegular() && strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
			out = append(out, e.Name())
		}
	}
	return out
}

func (m *Manager) Settings(ctx context.Context, id string) (*SettingsView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	v := map[string]any{
		"ram":         float64(s.RAMMB) / 1024,
		"java":        strconv.Itoa(s.Java),
		"jar":         s.Jar,
		"aikar":       len(s.Flags) > 0,
		"autorestart": autoRestart(s.Meta),
		"port":        s.Port,
	}
	if s.Kind == "proxy" {
		if a, err := mc.ReadProxyAdvanced(s.Dir, s.Software); err == nil {
			v["compression"], v["haproxy"] = a.Compression, a.HAProxy
		}
	} else {
		p, _ := mc.ReadProps(filepath.Join(s.Dir, "server.properties"))
		for k, f := range propFields {
			raw := f.def
			if p != nil {
				raw = p.Value(f.key, f.def)
			}
			switch f.kind {
			case "bool":
				v[k] = raw == "true"
			case "int":
				n, err := strconv.Atoi(strings.TrimSpace(raw))
				if err != nil {
					n, _ = strconv.Atoi(f.def)
				}
				v[k] = n
			default:
				v[k] = raw
			}
		}
	}
	used := 0
	list, _ := m.Reg.List(ctx)
	for _, x := range list {
		if x.ID != s.ID && x.Control == "manage" {
			used += x.RAMMB
		}
	}
	mach := m.Machine(ctx)
	maxMB := mach.RAMMB - mach.ReservedMB - used
	return &SettingsView{Values: v, Java: javaChoices(s), Jars: serverJars(s.Dir), MinMB: 512, MaxMB: max(maxMB, s.RAMMB)}, nil
}

type SettingsRes struct {
	Restart bool     `json:"restart"` // hay cambios que se aplican al reiniciar y el servidor está encendido
	Live    []string `json:"live"`    // lo que ya se aplicó en caliente
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) {
			return int(x), true
		}
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	}
	return 0, false
}

func asBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

// SaveSettings aplica solo las claves que llegan. Lo que el juego permite cambiar en caliente se manda por consola.
func (m *Manager) SaveSettings(ctx context.Context, id string, in map[string]any, by string) (*SettingsRes, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Control != "manage" {
		return nil, ErrObserved
	}
	res := &SettingsRes{Live: []string{}}
	props := map[string]string{}
	var live []string
	units, saveRec, restart := false, false, false

	for k, raw := range in {
		if f, ok := propFields[k]; ok && s.Kind == "server" {
			val := ""
			switch f.kind {
			case "bool":
				b, ok := asBool(raw)
				if !ok {
					return nil, bad(k, "Valor no válido.")
				}
				val = strconv.FormatBool(b)
			case "int":
				n, ok := asInt(raw)
				if !ok || n < f.min || n > f.max {
					return nil, bad(k, "Pon un número entre %d y %d.", f.min, f.max)
				}
				val = strconv.Itoa(n)
			case "mode":
				val = asString(raw)
				if !slices.Contains(gamemodes, val) {
					return nil, bad(k, "Modo de juego no válido.")
				}
			case "ip":
				val = strings.TrimSpace(asString(raw))
				if strings.ContainsAny(val, " /\\") || len(val) > 64 {
					return nil, bad(k, "La IP no es válida.")
				}
			default:
				val = asString(raw)
				if len(val) > 256 {
					return nil, bad(k, "Es demasiado largo.")
				}
			}
			if strings.ContainsAny(val, "\r\n") {
				return nil, bad(k, "No puede tener saltos de línea.")
			}
			props[f.key] = val
			if f.live != nil {
				live = append(live, f.live(val))
			} else {
				restart = true
			}
			continue
		}
		switch k {
		case "port":
			n, ok := asInt(raw)
			if !ok {
				return nil, bad("port", "Puerto no válido.")
			}
			if n != s.Port {
				if err := m.CheckPort(ctx, n, s.ID); err != nil {
					return nil, err
				}
				s.Port = n
				saveRec, restart = true, true
				if s.Kind == "server" {
					props["server-port"] = strconv.Itoa(n)
				}
			}
		case "ram":
			gb, ok := raw.(float64)
			mb := int(math.Round(gb * 1024))
			if !ok || mb < 512 {
				return nil, bad("ram", "La memoria mínima es 0.5 GB.")
			}
			if mb != s.RAMMB {
				if err := m.checkRAM(ctx, mb, map[string]int{id: s.RAMMB}); err != nil {
					return nil, err
				}
				s.RAMMB = mb
				units, saveRec, restart = true, true, true
			}
		case "java":
			j, ok := asInt(raw)
			if !ok || !slices.Contains(javaChoices(s), j) {
				return nil, bad("java", "Esa versión de Java no sirve para %s %s.", s.Software, s.Version)
			}
			if j != s.Java {
				s.Java = j
				units, saveRec, restart = true, true, true
			}
		case "jar":
			name := strings.TrimSpace(asString(raw))
			if name != filepath.Base(name) || !strings.HasSuffix(strings.ToLower(name), ".jar") || !slices.Contains(serverJars(s.Dir), name) {
				return nil, bad("jar", "Ese .jar no está en la carpeta del servidor.")
			}
			if name != s.Jar {
				s.Jar = name
				units, saveRec, restart = true, true, true
			}
		case "aikar":
			b, ok := asBool(raw)
			if !ok {
				return nil, bad("aikar", "Valor no válido.")
			}
			if b != (len(s.Flags) > 0) {
				s.Flags = nil
				if b && s.Kind == "proxy" {
					s.Flags = mc.ProxyFlags
				} else if b {
					s.Flags = mc.AikarFlags
				}
				units, saveRec, restart = true, true, true
			}
		case "autorestart":
			b, ok := asBool(raw)
			if !ok {
				return nil, bad("autorestart", "Valor no válido.")
			}
			s.Meta = MergeMeta(s.Meta, map[string]any{"autorestart": b})
			units, saveRec = true, true
		case "compression", "haproxy":
			// Se aplican abajo, juntos.
		default:
			return nil, bad(k, "Esa opción no se puede cambiar desde aquí.")
		}
	}

	if s.Kind == "proxy" {
		_, c := in["compression"]
		_, h := in["haproxy"]
		_, p := in["port"]
		if c || h || p {
			a, err := mc.ReadProxyAdvanced(s.Dir, s.Software)
			if err != nil {
				return nil, fmt.Errorf("no se pudo leer la configuración del proxy: %w", err)
			}
			if c {
				n, ok := asInt(in["compression"])
				if !ok || n < -1 || n > 65535 {
					return nil, bad("compression", "Pon un número entre -1 y 65535.")
				}
				a.Compression = n
			}
			if h {
				b, ok := asBool(in["haproxy"])
				if !ok {
					return nil, bad("haproxy", "Valor no válido.")
				}
				a.HAProxy = b
			}
			a.Port = s.Port
			if err := mc.WriteProxyAdvanced(s.Dir, s.Software, a); err != nil {
				return nil, err
			}
			restart = true
		}
	}

	if len(props) > 0 {
		path := filepath.Join(s.Dir, "server.properties")
		p, err := mc.ReadProps(path)
		if err != nil {
			p = mc.ParseProps("")
		}
		for k, v := range props {
			p.Set(k, v)
		}
		if err := p.Write(path); err != nil {
			return nil, err
		}
	}
	if saveRec {
		if err := m.Reg.Save(ctx, s); err != nil {
			return nil, err
		}
	}
	if units && s.Status == "ready" {
		if err := m.Units.WriteUnits(ctx, s, m.Java.Bin(s.Java)); err != nil {
			return nil, err
		}
	}

	v, _ := m.View(ctx, id)
	on := v != nil && (v.State == "online" || v.State == "starting")
	if on && v.State == "online" {
		for _, c := range live {
			if c != "" && Send(s.Dir, c) == nil {
				res.Live = append(res.Live, c)
			}
		}
	}
	res.Restart = restart && on
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	m.Audit(by, "server.settings", s.Name, strings.Join(keys, ", "))
	return res, nil
}

/* ---------- Panel ---------- */

type PanelSettings struct {
	ConfHistory bool   `json:"confHistory"`
	Listen      string `json:"listen"`
	HTTPS       string `json:"https"`
}

var confHistoryOff atomic.Bool

func (m *Manager) loadPanelSettings(ctx context.Context) {
	v, _ := m.Reg.Setting(ctx, "conf_history")
	confHistoryOff.Store(v == "off")
}

func (m *Manager) PanelSettings(ctx context.Context) PanelSettings {
	m.loadPanelSettings(ctx)
	return PanelSettings{ConfHistory: !confHistoryOff.Load(), Listen: m.Cfg.Listen, HTTPS: m.Cfg.HTTPS}
}

func (m *Manager) SavePanelSettings(ctx context.Context, confHistory bool, by string) error {
	v := "on"
	if !confHistory {
		v = "off"
	}
	if err := m.Reg.SetSetting(ctx, "conf_history", v); err != nil {
		return err
	}
	confHistoryOff.Store(!confHistory)
	m.Audit(by, "panel.settings", "panel", "historial de configuración: "+v)
	return nil
}
