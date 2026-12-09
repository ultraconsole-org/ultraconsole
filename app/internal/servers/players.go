package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"ultraconsole/internal/mc"
)

// Jugadores de un servidor, armados con lo que el propio Minecraft guarda en su carpeta:
// usercache.json, ops.json, whitelist.json, banned-players.json, <mundo>/playerdata y <mundo>/stats.

type PlayerBan struct {
	Reason  string `json:"reason"`
	By      string `json:"by"`
	At      string `json:"at"`
	Expires int64  `json:"expires,omitempty"` // ms; 0 = permanente
}

type PlayerInfo struct {
	Name    string     `json:"name"`
	UUID    string     `json:"uuid"`
	Op      bool       `json:"op"`
	OpLevel int        `json:"opLevel,omitempty"`
	White   bool       `json:"white"`
	Ban     *PlayerBan `json:"banned,omitempty"`
	First   int64      `json:"first,omitempty"` // ms
	Last    int64      `json:"last,omitempty"`  // ms
	PlayMin int        `json:"playMin"`
	Health  *float64   `json:"health,omitempty"`
	Food    *int       `json:"food,omitempty"`
	Pos     []int      `json:"pos,omitempty"`
	Dim     string     `json:"dim,omitempty"`
	Mode    string     `json:"mode,omitempty"`
}

type PlayersView struct {
	Whitelist bool         `json:"whitelist"`
	Enforce   bool         `json:"enforce"`
	Players   []PlayerInfo `json:"players"`
	// Solo en proxies: hay un plugin de baneos de red (LibertyBans) en la carpeta del proxy.
	BanPlugin bool `json:"banPlugin,omitempty"`
}

var playerName = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

func readJSONList(path string) []map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []map[string]any
	json.Unmarshal(b, &out)
	return out
}

func writeJSONList(path string, list []map[string]any) error {
	if list == nil {
		list = []map[string]any{}
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".uc-tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// levelOf da la carpeta del mundo principal (level-name), dentro del contenedor de Bukkit si lo hay.
func levelOf(dir string) string {
	p, _ := mc.ReadProps(filepath.Join(dir, "server.properties"))
	level := "world"
	if p != nil {
		level = p.Value("level-name", "world")
	}
	return filepath.Join(worldBase(dir), level)
}

// worldBase: Bukkit permite guardar los mundos en otra carpeta (bukkit.yml → settings.world-container).
func worldBase(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "bukkit.yml"))
	if err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(l)
			if v, ok := strings.CutPrefix(t, "world-container:"); ok {
				v = strings.Trim(strings.TrimSpace(v), `"'`)
				if v != "" && !strings.Contains(v, "..") {
					if filepath.IsAbs(v) {
						return v
					}
					return filepath.Join(dir, v)
				}
			}
		}
	}
	return dir
}

func propBool(dir, key string) bool {
	p, _ := mc.ReadProps(filepath.Join(dir, "server.properties"))
	return p != nil && strings.EqualFold(p.Value(key, "false"), "true")
}

func (m *Manager) Players(ctx context.Context, id string) (*PlayersView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Kind == "proxy" {
		return m.networkPlayers(ctx, s)
	}
	if s.Kind != "server" {
		return nil, bad("kind", "Este servidor no tiene jugadores.")
	}
	dir := s.Dir
	out := &PlayersView{Whitelist: propBool(dir, "white-list"), Enforce: propBool(dir, "enforce-whitelist"), Players: []PlayerInfo{}}
	byKey := map[string]*PlayerInfo{}
	get := func(uuid, name string) *PlayerInfo {
		uuid = strings.ToLower(uuid)
		if p := byKey["u:"+uuid]; uuid != "" && p != nil {
			if p.Name == "" {
				p.Name = name
			}
			return p
		}
		if p := byKey["n:"+strings.ToLower(name)]; name != "" && p != nil {
			if p.UUID == "" && uuid != "" {
				p.UUID = uuid
				byKey["u:"+uuid] = p
			}
			return p
		}
		p := &PlayerInfo{Name: name, UUID: uuid}
		if uuid != "" {
			byKey["u:"+uuid] = p
		}
		if name != "" {
			byKey["n:"+strings.ToLower(name)] = p
		}
		return p
	}
	for _, e := range readJSONList(filepath.Join(dir, "usercache.json")) {
		get(str(e, "uuid"), str(e, "name"))
	}
	for _, e := range readJSONList(filepath.Join(dir, "ops.json")) {
		p := get(str(e, "uuid"), str(e, "name"))
		p.Op = true
		if l, ok := e["level"].(float64); ok {
			p.OpLevel = int(l)
		}
	}
	for _, e := range readJSONList(filepath.Join(dir, "whitelist.json")) {
		get(str(e, "uuid"), str(e, "name")).White = true
	}
	temp := tempBans(s.Meta)
	for _, e := range readJSONList(filepath.Join(dir, "banned-players.json")) {
		p := get(str(e, "uuid"), str(e, "name"))
		b := &PlayerBan{Reason: str(e, "reason"), By: str(e, "source"), At: str(e, "created")}
		if t, err := time.Parse("2006-01-02 15:04:05 -0700", str(e, "expires")); err == nil {
			b.Expires = t.UnixMilli()
		}
		if exp := temp[strings.ToLower(p.Name)]; exp > 0 {
			b.Expires = exp
		}
		p.Ban = b
	}
	// Los que tienen datos guardados pero ya no están en la caché de nombres.
	level := levelOf(dir)
	for _, d := range []string{"playerdata", "players/data"} {
		ents, _ := os.ReadDir(filepath.Join(level, d))
		for _, e := range ents {
			if u, ok := strings.CutSuffix(e.Name(), ".dat"); ok && len(u) == 36 {
				get(u, "")
			}
		}
	}
	seen := map[*PlayerInfo]bool{}
	for _, p := range byKey {
		if seen[p] {
			continue
		}
		seen[p] = true
		if p.UUID != "" {
			readPlayerData(level, p)
		}
		if p.Name == "" {
			p.Name = p.UUID[:8]
		}
		out.Players = append(out.Players, *p)
	}
	sort.Slice(out.Players, func(i, j int) bool { return out.Players[i].Last > out.Players[j].Last })
	return out, nil
}

var gameModes = map[int64]string{0: "survival", 1: "creative", 2: "adventure", 3: "spectator"}

func readPlayerData(level string, p *PlayerInfo) {
	// Hasta 1.21: <mundo>/playerdata y <mundo>/stats. Desde 26.x: <mundo>/players/data y <mundo>/players/stats.
	path := filepath.Join(level, "playerdata", p.UUID+".dat")
	if !exists(path) {
		path = filepath.Join(level, "players", "data", p.UUID+".dat")
	}
	if st, err := os.Stat(path); err == nil {
		p.Last = st.ModTime().UnixMilli()
	}
	if root, err := mc.ReadNBTFile(path); err == nil {
		if v, ok := mc.NBTFloat(root["Health"]); ok {
			p.Health = &v
		}
		if v, ok := mc.NBTInt(root["foodLevel"]); ok {
			f := int(v)
			p.Food = &f
		}
		if pos, ok := root["Pos"].([]any); ok && len(pos) == 3 {
			for _, c := range pos {
				f, _ := mc.NBTFloat(c)
				p.Pos = append(p.Pos, int(f))
			}
		}
		switch d := root["Dimension"].(type) {
		case string:
			p.Dim = d
		default:
			if n, ok := mc.NBTInt(d); ok {
				p.Dim = map[int64]string{0: "minecraft:overworld", -1: "minecraft:the_nether", 1: "minecraft:the_end"}[n]
			}
		}
		if g, ok := mc.NBTInt(root["playerGameType"]); ok {
			p.Mode = gameModes[g]
		}
		// Bukkit y Paper guardan la primera y la última conexión.
		if v, ok := mc.NBTInt(mc.NBTPath(root, "bukkit", "firstPlayed")); ok && v > 0 {
			p.First = v
		}
		if v, ok := mc.NBTInt(mc.NBTPath(root, "bukkit", "lastPlayed")); ok && v > 0 {
			p.Last = v
		}
		if v, ok := mc.NBTInt(mc.NBTPath(root, "Paper", "LastSeen")); ok && v > p.Last {
			p.Last = v
		}
	}
	// Tiempo jugado: stats/<uuid>.json (ticks).
	statsPath := filepath.Join(level, "stats", p.UUID+".json")
	if !exists(statsPath) {
		statsPath = filepath.Join(level, "players", "stats", p.UUID+".json")
	}
	if b, err := os.ReadFile(statsPath); err == nil {
		var st struct {
			Stats map[string]map[string]float64 `json:"stats"`
		}
		var old map[string]any
		if json.Unmarshal(b, &st) == nil && st.Stats != nil {
			c := st.Stats["minecraft:custom"]
			t := c["minecraft:play_time"]
			if t == 0 {
				t = c["minecraft:play_one_minute"]
			}
			p.PlayMin = int(t / 20 / 60)
		} else if json.Unmarshal(b, &old) == nil {
			if t, ok := old["stat.playOneMinute"].(float64); ok {
				p.PlayMin = int(t / 20 / 60)
			}
		}
	}
}

/* ---------- Acciones ---------- */

type PlayerReq struct {
	Action string `json:"action"` // op, deop, white, unwhite, ban, pardon, kick, msg
	Reason string `json:"reason"`
	Days   int    `json:"days"`
	Text   string `json:"text"`
}

// PlayerAction aplica una acción. Encendido se manda como comando (el servidor guarda sus archivos);
// apagado se editan ops.json, whitelist.json y banned-players.json directamente.
func (m *Manager) PlayerAction(ctx context.Context, id, name string, req PlayerReq, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Control != "manage" {
		return ErrObserved
	}
	if !playerName.MatchString(name) {
		return bad("name", "Nombre de jugador no válido.")
	}
	clean := func(t string) string { return strings.TrimSpace(strings.NewReplacer("\n", " ", "\r", " ").Replace(t)) }
	reason := clean(req.Reason)
	v, _ := m.View(ctx, id)
	online := v != nil && v.State == "online"

	if req.Action == "ban" || req.Action == "pardon" {
		exp := int64(0)
		if req.Action == "ban" && req.Days > 0 {
			exp = time.Now().Add(time.Duration(req.Days) * 24 * time.Hour).UnixMilli()
		}
		m.setTempBan(ctx, id, name, exp)
	}

	if online {
		var cmd string
		switch req.Action {
		case "op":
			cmd = "op " + name
		case "deop":
			cmd = "deop " + name
		case "white":
			cmd = "whitelist add " + name
		case "unwhite":
			cmd = "whitelist remove " + name
		case "ban":
			cmd = strings.TrimSpace("ban " + name + " " + reason)
		case "pardon":
			cmd = "pardon " + name
		case "kick":
			cmd = strings.TrimSpace("kick " + name + " " + reason)
		case "msg":
			t := clean(req.Text)
			if t == "" {
				return bad("text", "Escribe el mensaje.")
			}
			cmd = "tell " + name + " " + t
		default:
			return bad("action", "Acción desconocida.")
		}
		if err := Send(s.Dir, cmd); err != nil {
			return err
		}
		m.Audit(by, "player."+req.Action, s.Name, name)
		return nil
	}

	if req.Action == "kick" || req.Action == "msg" {
		return bad("state", "El servidor está apagado.")
	}
	uuid, real := m.knownUUID(s.Dir, name)
	if uuid == "" {
		return bad("name", "%s nunca entró a este servidor. Enciéndelo para hacerlo con un comando.", name)
	}
	file := map[string]string{"op": "ops.json", "deop": "ops.json", "white": "whitelist.json", "unwhite": "whitelist.json", "ban": "banned-players.json", "pardon": "banned-players.json"}[req.Action]
	if file == "" {
		return bad("action", "Acción desconocida.")
	}
	path := filepath.Join(s.Dir, file)
	list := readJSONList(path)
	kept := list[:0]
	for _, e := range list {
		if !strings.EqualFold(str(e, "uuid"), uuid) && !strings.EqualFold(str(e, "name"), name) {
			kept = append(kept, e)
		}
	}
	switch req.Action {
	case "op":
		kept = append(kept, map[string]any{"uuid": uuid, "name": real, "level": 4, "bypassesPlayerLimit": false})
	case "white":
		kept = append(kept, map[string]any{"uuid": uuid, "name": real})
	case "ban":
		if reason == "" {
			reason = "Baneado por un administrador"
		}
		kept = append(kept, map[string]any{"uuid": uuid, "name": real, "created": time.Now().Format("2006-01-02 15:04:05 -0700"), "source": "UltraConsole", "expires": "forever", "reason": reason})
	}
	if err := writeJSONList(path, kept); err != nil {
		return err
	}
	m.Audit(by, "player."+req.Action, s.Name, name)
	return nil
}

func (m *Manager) knownUUID(dir, name string) (uuid, real string) {
	for _, f := range []string{"usercache.json", "whitelist.json", "ops.json", "banned-players.json"} {
		for _, e := range readJSONList(filepath.Join(dir, f)) {
			if strings.EqualFold(str(e, "name"), name) && str(e, "uuid") != "" {
				return str(e, "uuid"), str(e, "name")
			}
		}
	}
	return "", ""
}

// Whitelist enciende o apaga la whitelist. Encendido, `whitelist on|off` ya la guarda en server.properties.
func (m *Manager) Whitelist(ctx context.Context, id string, on bool, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Control != "manage" {
		return ErrObserved
	}
	if v, _ := m.View(ctx, id); v != nil && v.State == "online" {
		cmd := "whitelist off"
		if on {
			cmd = "whitelist on"
		}
		if err := Send(s.Dir, cmd); err != nil {
			return err
		}
	} else {
		path := filepath.Join(s.Dir, "server.properties")
		p, err := mc.ReadProps(path)
		if err != nil {
			return err
		}
		p.Set("white-list", fmt.Sprint(on))
		if err := p.Write(path); err != nil {
			return err
		}
	}
	m.Audit(by, "server.whitelist", s.Name, fmt.Sprint(on))
	return nil
}

/* ---------- Baneos temporales ----------
   Minecraft solo banea para siempre desde la consola: el panel anota hasta cuándo y quita el baneo al vencer. */

func tempBans(meta json.RawMessage) map[string]int64 {
	var m struct {
		T map[string]int64 `json:"tempbans"`
	}
	json.Unmarshal(meta, &m)
	if m.T == nil {
		return map[string]int64{}
	}
	return m.T
}

func (m *Manager) setTempBan(ctx context.Context, id, name string, exp int64) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return
	}
	t := tempBans(s.Meta)
	if exp > 0 {
		t[strings.ToLower(name)] = exp
	} else {
		delete(t, strings.ToLower(name))
	}
	var v any = t
	if len(t) == 0 {
		v = nil
	}
	s.Meta = MergeMeta(s.Meta, map[string]any{"tempbans": v})
	m.Reg.Save(ctx, s)
}

// expireBans revisa cada minuto los baneos temporales vencidos.
func (m *Manager) expireBans(ctx context.Context) {
	tk := time.NewTicker(time.Minute)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		list, _ := m.Reg.List(ctx)
		now := time.Now().UnixMilli()
		for _, s := range list {
			for name, exp := range tempBans(s.Meta) {
				if exp > now {
					continue
				}
				if err := m.PlayerAction(ctx, s.ID, name, PlayerReq{Action: "pardon"}, "UltraConsole"); err != nil {
					m.Log.Warn("baneo temporal", "servidor", s.Name, "jugador", name, "error", err)
				}
			}
		}
	}
}

// networkPlayers junta a quienes han jugado en los servidores del panel que están detrás del proxy.
// El proxy no guarda jugadores: cada servidor tiene los suyos y aquí se suman por nombre.
func (m *Manager) networkPlayers(ctx context.Context, proxy *Server) (*PlayersView, error) {
	out := &PlayersView{Players: []PlayerInfo{}}
	ents, _ := os.ReadDir(filepath.Join(proxy.Dir, "plugins"))
	for _, e := range ents {
		if n := strings.ToLower(e.Name()); strings.HasPrefix(n, "libertybans") && strings.HasSuffix(n, ".jar") {
			out.BanPlugin = true
		}
	}
	nm, _ := readNet(proxy.Meta)
	byName := map[string]*PlayerInfo{}
	var order []string
	for _, b := range nm.Backends {
		if b.ServerID == "" {
			continue
		}
		v, err := m.Players(ctx, b.ServerID)
		if errors.Is(err, ErrNotFound) && m.Peers != nil {
			// Está en otra máquina: se le pregunta a su agente, sin esperar de más si no contesta.
			rc, cancel := context.WithTimeout(ctx, 4*time.Second)
			v, err = m.Peers.Players(rc, b.ServerID)
			cancel()
		}
		if err != nil || v == nil {
			continue
		}
		for _, p := range v.Players {
			k := strings.ToLower(p.Name)
			cur := byName[k]
			if cur == nil {
				c := PlayerInfo{Name: p.Name, UUID: p.UUID}
				cur = &c
				byName[k] = cur
				order = append(order, k)
			}
			cur.PlayMin += p.PlayMin
			cur.Op = cur.Op || p.Op
			if p.Last > cur.Last {
				cur.Last = p.Last
			}
			if p.First > 0 && (cur.First == 0 || p.First < cur.First) {
				cur.First = p.First
			}
		}
	}
	for _, k := range order {
		out.Players = append(out.Players, *byName[k])
	}
	sort.Slice(out.Players, func(i, j int) bool { return out.Players[i].Last > out.Players[j].Last })
	return out, nil
}
