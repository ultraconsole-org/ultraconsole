package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ultraconsole/internal/mc"
)

// Red de un proxy, como la guarda meta.net (la misma forma que usa la interfaz).
type netBackend struct {
	Name     string `json:"name"`
	ServerID string `json:"serverId,omitempty"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
}

type netMeta struct {
	Forwarding string           `json:"forwarding"`
	Secret     string           `json:"secret"`
	Backends   []netBackend     `json:"backends"`
	Try        []string         `json:"try"`
	Hosts      []map[string]any `json:"hosts"`
	OnlineMode bool             `json:"onlineMode"`
	Motd       string           `json:"motd"`
	ShowMax    int              `json:"showMax"`
}

type ProxyReq struct {
	Software   string   `json:"software"`
	Name       string   `json:"name"`
	Members    []string `json:"members"`
	Takeover   bool     `json:"takeover"`
	Forwarding string   `json:"forwarding"`
	RAMMB      int      `json:"ramMB"`
	Steal      string   `json:"steal"`
	Online     bool     `json:"online"`
	Autostart  bool     `json:"autostart"`
}

// NetworkReq: al conectar un proxy existente, cómo queda su red.
type NetworkReq struct {
	Forwarding string   `json:"forwarding"`
	Drop       []string `json:"drop"`
	Online     bool     `json:"online"`
	Steal      string   `json:"steal"`
	// Interno: lo arma el panel al validar.
	members []*Server
	decl    []mc.ProxyServer
	proxy   *mc.ProxyConfig
}

var forwardings = map[string][]string{mc.Velocity: {"modern", "bungeeguard", "legacy", "none"}, mc.BungeeCord: {"bungeeguard", "legacy", "none"}}

// supportsModern: el reenvío moderno de Velocity lo entienden Paper y derivados desde 1.13.
func supportsModern(s *Server) bool {
	return (s.Software == mc.Paper || s.Software == mc.Purpur || s.Software == mc.Folia) && mc.CompareVersions(s.Version, "1.13") >= 0
}

type portMove struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// portPlan: el proxy se queda con 25565 si lo tenía uno de los servidores que pasan detrás (y este se mueve).
func (m *Manager) portPlan(ctx context.Context, members []*Server, takeover bool) (int, []portMove) {
	list, _ := m.Reg.List(ctx)
	var holder *Server
	for _, s := range list {
		if s.Port == 25565 && s.Kind == "server" {
			holder = s
		}
	}
	isMember := false
	for _, x := range members {
		if holder != nil && x.ID == holder.ID {
			isMember = true
		}
	}
	if isMember && takeover {
		to := m.FreePort(ctx, 25566)
		return 25565, []portMove{{holder.ID, holder.Name, 25565, to}}
	}
	if m.usedPorts(ctx)[25565] == "" {
		return 25565, nil
	}
	return m.FreePort(ctx, 25577), nil
}

// CreateProxy valida y arma un proxy nuevo con servidores del panel detrás.
func (m *Manager) CreateProxy(ctx context.Context, req ProxyReq, by string) (*Job, error) {
	req.Name = strings.TrimSpace(req.Name)
	if err := m.CheckName(ctx, req.Name, ""); err != nil {
		return nil, err
	}
	if !has(forwardings[req.Software], req.Forwarding) {
		return nil, bad("forwarding", "Modo de reenvío no válido para %s.", mc.Names[req.Software])
	}
	var members []*Server
	for _, id := range req.Members {
		s, err := m.Reg.Get(ctx, id)
		if err != nil {
			return nil, bad("members", "No existe el servidor %s.", id)
		}
		if s.Kind != "server" || s.Control != "manage" || s.Status != "ready" {
			return nil, bad("members", "%s no se puede poner detrás de un proxy.", s.Name)
		}
		if behind := metaString(s.Meta, "behind"); behind != "" {
			return nil, bad("members", "%s ya está detrás de otro proxy.", s.Name)
		}
		if req.Forwarding == "modern" && !supportsModern(s) {
			return nil, bad("forwarding", "%s (%s %s) no acepta el reenvío moderno.", s.Name, mc.Names[s.Software], s.Version)
		}
		members = append(members, s)
	}
	release := map[string]int{}
	var steal *Server
	if req.Steal != "" {
		var err error
		if steal, err = m.Reg.Get(ctx, req.Steal); err != nil {
			return nil, bad("ram", "No existe el servidor del que tomar memoria.")
		}
	}
	if err := m.checkRAM(ctx, req.RAMMB, nil); err != nil {
		if steal == nil {
			return nil, err
		}
		mach := m.Machine(ctx)
		list, _ := m.Reg.List(ctx)
		used := 0
		for _, s := range list {
			used += s.RAMMB
		}
		need := req.RAMMB - (mach.RAMMB - mach.ReservedMB - used)
		if steal.RAMMB-need < 512 {
			return nil, bad("ram", "%s se quedaría con menos de 512 MB.", steal.Name)
		}
		release[steal.ID] = need
	}
	art, err := m.Catalog.Resolve(ctx, req.Software, latestProxy(ctx, m, req.Software), "")
	if err != nil {
		return nil, bad("software", "%s", err.Error())
	}
	port, moves := m.portPlan(ctx, members, req.Takeover)
	id := Slug(req.Name)
	s := &Server{
		ID: id, Name: req.Name, Kind: "proxy", Software: req.Software, Version: art.Version, Build: art.Build,
		Dir: filepath.Join(m.Cfg.ServersDir, id), Java: art.Java, RAMMB: req.RAMMB, Port: port, Flags: art.Flags,
		Autostart: req.Autostart, Control: "manage", Status: "installing", Origin: "created", CreatedBy: by,
	}
	secret := mc.NewSecret()
	net := netMeta{Forwarding: req.Forwarding, Secret: secret, OnlineMode: req.Online, Motd: req.Name + " · UltraConsole", ShowMax: 500, Hosts: []map[string]any{}, Backends: []netBackend{}, Try: []string{}}
	for _, x := range members {
		p := x.Port
		for _, mv := range moves {
			if mv.ID == x.ID {
				p = mv.To
			}
		}
		net.Backends = append(net.Backends, netBackend{Name: x.ID, ServerID: x.ID, Host: "127.0.0.1", Port: p})
		net.Try = append(net.Try, x.ID)
	}
	s.Meta = MergeMeta(nil, map[string]any{
		"setup": map[string]any{"origin": "created", "build": art.Build, "java": art.Java, "aikar": true, "autostart": req.Autostart, "via": []any{}},
		"net":   net, "bind": "public",
	})
	if err := m.Reg.Insert(ctx, s); err != nil {
		return nil, err
	}
	m.Audit(by, "proxy.create", s.Name, fmt.Sprintf("%s · %d servidores", mc.Names[s.Software], len(members)))

	job := m.Jobs.New("proxy", id, "Creando "+s.Name)
	stages := []Stage{
		{Key: "java", Label: fmt.Sprintf("Java %d", art.Java)},
		{Key: "jar", Label: fmt.Sprintf("Descargando %s %s", mc.Names[req.Software], art.Version)},
	}
	if req.Forwarding == "bungeeguard" {
		stages = append(stages, Stage{Key: "bg", Label: "Descargando BungeeGuard"})
	}
	stages = append(stages, Stage{Key: "net-config", Label: "Escribiendo " + configName(req.Software)})
	if steal != nil && release[steal.ID] > 0 {
		stages = append(stages, Stage{Key: "steal", Label: fmt.Sprintf("%s: memoria %s → %s", steal.Name, humanMB(steal.RAMMB), humanMB(steal.RAMMB-release[steal.ID]))})
	}
	for _, x := range members {
		stages = append(stages, Stage{Key: "member-" + x.ID, Label: memberLabel(m, ctx, x, moves)})
	}
	stages = append(stages, Stage{Key: "units", Label: "Servicio del proxy"}, Stage{Key: "boot", Label: "Arrancando " + mc.Names[req.Software]})
	job.Plan(stages...)
	m.setBusy(id, true)
	go func() {
		defer m.setBusy(id, false)
		err := m.runProxy(context.Background(), job, s, art, net, members, moves, steal, release, by)
		res := map[string]any{"port": s.Port}
		m.finishJob(job, s, err, res)
	}()
	return job, nil
}

func memberLabel(m *Manager, ctx context.Context, x *Server, moves []portMove) string {
	p := x.Port
	for _, mv := range moves {
		if mv.ID == x.ID {
			p = mv.To
		}
	}
	l := fmt.Sprintf("%s: 127.0.0.1:%d, online-mode=false", x.Name, p)
	if v, _ := m.View(ctx, x.ID); v != nil && v.State == "online" {
		l += " · reiniciando"
	}
	return l
}

func configName(sw string) string {
	if sw == mc.Velocity {
		return "velocity.toml"
	}
	return "config.yml"
}

func latestProxy(ctx context.Context, m *Manager, sw string) string {
	vs, err := m.Catalog.Versions(ctx, sw)
	if err != nil {
		return ""
	}
	for _, v := range vs {
		if !v.Experimental {
			return v.ID
		}
	}
	if len(vs) > 0 {
		return vs[0].ID
	}
	return ""
}

func metaString(meta json.RawMessage, key string) string {
	var m map[string]any
	json.Unmarshal(meta, &m)
	s, _ := m[key].(string)
	return s
}

func (m *Manager) runProxy(ctx context.Context, job *Job, s *Server, art *mc.Artifact, net netMeta, members []*Server, moves []portMove, steal *Server, release map[string]int, by string) error {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return err
	}
	java, err := m.stageJava(ctx, job, "java", art.Java)
	if err != nil {
		return err
	}
	job.Begin("jar", "")
	if err := mc.Download(ctx, art.URL, filepath.Join(s.Dir, art.File), art.Sum, func(d, t int64) { job.Detail("jar", MB(d, t), frac(d, t)) }); err != nil {
		return err
	}
	s.Jar = art.File
	job.OK("jar", sumNote(art.Sum))

	var bg *mc.Plugin
	if net.Forwarding == "bungeeguard" {
		job.Begin("bg", "")
		if bg, err = m.Catalog.BungeeGuard(ctx); err != nil {
			return err
		}
		if s.Software == mc.BungeeCord {
			if err := mc.Download(ctx, bg.URL, filepath.Join(s.Dir, "plugins", bg.File), bg.Sum, nil); err != nil {
				return err
			}
		}
		job.OK("bg", bg.Version)
	}

	job.Begin("net-config", "")
	n := mc.Network{Port: s.Port, Online: net.OnlineMode, Forwarding: net.Forwarding, Secret: net.Secret, Motd: net.Motd, ShowMax: net.ShowMax, Try: net.Try}
	for _, b := range net.Backends {
		n.Servers = append(n.Servers, mc.ProxyServer{Name: b.Name, Host: b.Host, Port: b.Port})
	}
	if s.Software == mc.Velocity {
		err = mc.WriteVelocity(s.Dir, n)
	} else {
		err = mc.WriteBungee(s.Dir, n)
	}
	if err != nil {
		return err
	}
	job.OK("net-config", "")

	if steal != nil && release[steal.ID] > 0 {
		job.Begin("steal", "")
		cur, err := m.Reg.Get(ctx, steal.ID)
		if err != nil {
			return err
		}
		cur.RAMMB -= release[steal.ID]
		if err := m.Reg.Save(ctx, cur); err != nil {
			return err
		}
		m.Units.WriteUnits(ctx, cur, m.Java.Bin(cur.Java))
		job.OK("steal", "Se aplica al reiniciarlo")
	}

	for _, x := range members {
		port := x.Port
		for _, mv := range moves {
			if mv.ID == x.ID {
				port = mv.To
			}
		}
		if err := m.joinMember(ctx, job, s, x, port, net.Forwarding, net.Secret, bg, by); err != nil {
			return err
		}
	}
	return m.installAndBoot(ctx, job, s, java, true)
}

// joinMember deja un servidor del panel detrás del proxy y lo reinicia si estaba encendido.
func (m *Manager) joinMember(ctx context.Context, job *Job, proxy, x *Server, port int, forwarding, secret string, bg *mc.Plugin, by string) error {
	key := "member-" + x.ID
	job.Begin(key, "")
	v, _ := m.View(ctx, x.ID)
	wasOn := v != nil && (v.State == "online" || v.State == "starting")
	if err := mc.JoinProxy(x.Dir, mc.Backend{Port: port, Forwarding: forwarding, Secret: secret, Version: x.Version, Software: x.Software}); err != nil {
		return fmt.Errorf("%s: %w", x.Name, err)
	}
	if forwarding == "bungeeguard" && bg != nil {
		if err := installGuard(ctx, x, bg); err != nil {
			return err
		}
	}
	cur, err := m.Reg.Get(ctx, x.ID)
	if err != nil {
		return err
	}
	cur.Port = port
	cur.Meta = MergeMeta(cur.Meta, map[string]any{"behind": proxy.ID, "bind": "local"})
	if err := m.Reg.Save(ctx, cur); err != nil {
		return err
	}
	m.Audit(by, "proxy.join", cur.Name, proxy.Name)
	if wasOn {
		if err := m.Units.Restart(ctx, x.ID); err != nil {
			return err
		}
		job.OK(key, "Reiniciado")
	} else {
		job.OK(key, "Se aplica al encenderlo")
	}
	return nil
}

/* ---------- Conectar un proxy existente ---------- */

func (m *Manager) networkStages(ctx context.Context, nr *NetworkReq) []Stage {
	st := []Stage{{Key: "net-config", Label: "Reescribiendo la red del proxy"}}
	if nr.Forwarding == "bungeeguard" {
		st = append([]Stage{{Key: "bg", Label: "Descargando BungeeGuard"}}, st...)
	}
	for _, x := range nr.members {
		st = append(st, Stage{Key: "member-" + x.ID, Label: memberLabel(m, ctx, x, nil)})
	}
	return st
}

// PrepareNetwork empareja los servidores que declara el proxy con los del panel (por puerto, en esta máquina).
func (m *Manager) PrepareNetwork(ctx context.Context, in *Inspection, nr *NetworkReq) error {
	if in.Proxy == nil {
		return bad("network", "La carpeta no es un proxy.")
	}
	if !has(forwardings[in.Software], nr.Forwarding) {
		return bad("forwarding", "Modo de reenvío no válido para %s.", mc.Names[in.Software])
	}
	list, _ := m.Reg.List(ctx)
	nr.proxy = in.Proxy
	for _, d := range in.Proxy.Servers {
		if has(nr.Drop, d.Name) {
			continue
		}
		local := d.Host == "127.0.0.1" || d.Host == "localhost" || d.Host == "0.0.0.0"
		if !local {
			nr.decl = append(nr.decl, d)
			continue
		}
		var match *Server
		for _, s := range list {
			if s.Port == d.Port && s.Kind == "server" && s.Status == "ready" && s.Control == "manage" {
				match = s
			}
		}
		if match == nil {
			continue // nada escucha ahí: se quita de la configuración
		}
		if b := metaString(match.Meta, "behind"); b != "" {
			continue
		}
		if nr.Forwarding == "modern" && !supportsModern(match) {
			return bad("forwarding", "%s (%s %s) no acepta el reenvío moderno.", match.Name, mc.Names[match.Software], match.Version)
		}
		nr.decl = append(nr.decl, mc.ProxyServer{Name: d.Name, Host: "127.0.0.1", Port: match.Port})
		nr.members = append(nr.members, match)
	}
	return nil
}

func (m *Manager) applyNetwork(ctx context.Context, job *Job, s *Server, nr *NetworkReq, by string) error {
	old := nr.proxy
	secret := old.Secret
	signed := nr.Forwarding == "modern" || nr.Forwarding == "bungeeguard"
	changed := nr.Forwarding != old.Forwarding || (signed && secret == "")
	if changed && signed {
		secret = mc.NewSecret()
	}
	var bg *mc.Plugin
	if nr.Forwarding == "bungeeguard" {
		job.Begin("bg", "")
		var err error
		if bg, err = m.Catalog.BungeeGuard(ctx); err != nil {
			return err
		}
		if s.Software == mc.BungeeCord {
			if err := mc.Download(ctx, bg.URL, filepath.Join(s.Dir, "plugins", bg.File), bg.Sum, nil); err != nil {
				return err
			}
		}
		job.OK("bg", bg.Version)
	}
	job.Begin("net-config", "")
	keep := map[string]bool{}
	for _, d := range nr.decl {
		keep[d.Name] = true
	}
	n := mc.Network{Port: s.Port, Online: nr.Online, Forwarding: nr.Forwarding, Secret: secret, Motd: old.Motd, ShowMax: old.ShowMax, Servers: nr.decl}
	for _, t := range old.Try {
		if keep[t] {
			n.Try = append(n.Try, t)
		}
	}
	for _, h := range old.Hosts {
		if keep[h.To] {
			n.Hosts = append(n.Hosts, h)
		}
	}
	var err error
	if s.Software == mc.Velocity {
		err = mc.WriteVelocity(s.Dir, n)
	} else {
		err = mc.WriteBungee(s.Dir, n)
	}
	if err != nil {
		return err
	}
	job.OK("net-config", fmt.Sprintf("%d servidores", len(n.Servers)))

	net := netMeta{Forwarding: nr.Forwarding, Secret: secret, OnlineMode: nr.Online, Motd: old.Motd, ShowMax: old.ShowMax, Try: append([]string{}, n.Try...), Hosts: []map[string]any{}, Backends: []netBackend{}}
	for _, h := range n.Hosts {
		net.Hosts = append(net.Hosts, map[string]any{"domain": h.Domain, "to": h.To})
	}
	byPort := map[int]*Server{}
	for _, x := range nr.members {
		byPort[x.Port] = x
	}
	external := []string{}
	for _, d := range n.Servers {
		b := netBackend{Name: d.Name, Host: d.Host, Port: d.Port}
		if x := byPort[d.Port]; x != nil && d.Host == "127.0.0.1" {
			b.ServerID = x.ID
		} else {
			external = append(external, fmt.Sprintf("%s (%s)", d.Name, d.Host))
		}
		net.Backends = append(net.Backends, b)
	}
	cur, err := m.Reg.Get(ctx, s.ID)
	if err != nil {
		return err
	}
	cur.Meta = MergeMeta(cur.Meta, map[string]any{"net": net, "bind": "public"})
	if err := m.Reg.Save(ctx, cur); err != nil {
		return err
	}
	s.Meta = cur.Meta
	for _, x := range nr.members {
		if err := m.joinMember(ctx, job, s, x, x.Port, nr.Forwarding, secret, bg, by); err != nil {
			return err
		}
	}
	if len(external) > 0 && signed && changed {
		job.mu.Lock()
		if job.Result == nil {
			job.Result = map[string]any{}
		}
		job.Result["manual"] = map[string]any{"servers": external, "secret": secret, "forwarding": nr.Forwarding}
		job.mu.Unlock()
	}
	return nil
}
