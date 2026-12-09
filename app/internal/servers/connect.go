package servers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ultraconsole/internal/helper"
	"ultraconsole/internal/mc"
)

// Finding es una línea de lo encontrado en la carpeta, ya redactada para mostrar.
type Finding struct {
	K      string `json:"k"`
	Label  string `json:"label"`
	Value  string `json:"value"`
	State  string `json:"state"` // ok, warn, error, info
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// Inspection es una carpeta leída más lo que el panel opina de ella.
type Inspection struct {
	*mc.Detected
	Findings []Finding `json:"findings"`
	Java     int       `json:"java"`
	// Servidor del panel que ya usa esta carpeta.
	Managed string `json:"managed,omitempty"`
	// La carpeta se mueve a la de servidores del panel al conectarla.
	Move     string `json:"move,omitempty"`
	FreePort int    `json:"freePort"`
	PortBusy string `json:"portBusy,omitempty"`
	Usable   bool   `json:"usable"`
	Problem  string `json:"problem,omitempty"`
}

func (m *Manager) inServersDir(dir string) bool {
	root := filepath.Clean(m.Cfg.ServersDir)
	return strings.HasPrefix(filepath.Clean(dir), root+string(os.PathSeparator))
}

// Browse lista subcarpetas. Fuera de la carpeta del panel lo hace el ayudante (el panel no puede leer /home).
func (m *Manager) Browse(ctx context.Context, dir string) ([]mc.Entry, error) {
	if dir == "" {
		dir = "/home"
	}
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return nil, bad("path", "La ruta tiene que empezar con /.")
	}
	if m.inServersDir(dir) || dir == filepath.Clean(m.Cfg.ServersDir) {
		return mc.List(dir)
	}
	var out []mc.Entry
	if err := m.Helper.Call(ctx, helper.Request{Op: "list", Path: dir}, &out); err != nil {
		if errors.Is(err, helper.ErrUnavailable) {
			if l, lerr := mc.List(dir); lerr == nil {
				return l, nil
			}
		}
		return nil, err
	}
	return out, nil
}

func (m *Manager) detect(ctx context.Context, dir string) (*mc.Detected, error) {
	if m.inServersDir(dir) {
		d, err := mc.Detect(dir)
		if err != nil {
			return nil, err
		}
		if p := mc.FindProcesses(dir); len(p) > 0 {
			d.Running = &p[0]
		}
		return d, nil
	}
	var d mc.Detected
	err := m.Helper.Call(ctx, helper.Request{Op: "detect", Path: dir}, &d)
	if errors.Is(err, helper.ErrUnavailable) {
		if ld, lerr := mc.Detect(dir); lerr == nil {
			return ld, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// Inspect lee una carpeta y arma lo que se muestra antes de conectarla.
func (m *Manager) Inspect(ctx context.Context, dir string) (*Inspection, error) {
	dir = filepath.Clean(dir)
	d, err := m.detect(ctx, dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, bad("path", "No existe %s.", dir)
		}
		return nil, err
	}
	in := &Inspection{Detected: d, Findings: []Finding{}}
	list, _ := m.Reg.List(ctx)
	for _, s := range list {
		if filepath.Clean(s.Dir) == dir {
			in.Managed = s.ID
		}
	}
	if d.Kind == "" {
		in.Problem = "Aquí no hay un servidor de Minecraft: falta server.properties, velocity.toml o el config.yml de BungeeCord."
		return in, nil
	}
	if in.Managed != "" {
		in.Problem = "Esta carpeta ya está en UltraConsole."
	}
	if !m.inServersDir(dir) {
		in.Move = filepath.Join(m.Cfg.ServersDir, Slug(filepath.Base(dir)))
	}
	in.Java, _ = m.Catalog.JavaFor(ctx, d.Software, d.Version)
	in.FreePort = m.FreePort(ctx, 25565)
	in.Findings = m.findings(ctx, in, list)
	in.Usable = in.Problem == ""
	for _, f := range in.Findings {
		if f.State == "error" && f.Fix == "" {
			in.Usable = false
		}
	}
	return in, nil
}

func human(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(b)/(1<<20))
	}
	return fmt.Sprintf("%d KB", b>>10)
}

func ago(ms int64) string {
	d := time.Since(time.UnixMilli(ms))
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d d %d h", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}

func (m *Manager) findings(ctx context.Context, in *Inspection, list []*Server) []Finding {
	d := in.Detected
	out := []Finding{}
	add := func(f Finding) { out = append(out, f) }

	// Software
	switch {
	case d.Software == "" || d.Software == "vanilla" && d.Version == "":
		add(Finding{K: "jar", Label: "Software", Value: "No se reconoce", State: "warn", Detail: orDefault(d.Jar, "No hay ningún .jar en la carpeta")})
		if d.Jar == "" {
			out[len(out)-1].State = "error"
		}
	case d.Software == "fabric" || d.Software == "vanilla":
		add(Finding{K: "jar", Label: "Software", Value: strings.Title(d.Software) + " " + d.Version, State: "ok", Detail: d.Jar})
	default:
		v := mc.Names[d.Software] + " " + d.Version
		if d.Build != "" {
			v += " · build " + d.Build
		}
		f := Finding{K: "jar", Label: "Software", Value: v, State: "ok", Detail: d.Jar}
		if latest, _ := m.Catalog.Latest(ctx, d.Software, d.Version); latest != "" && mc.CompareVersions(latest, d.Version) > 0 {
			f.Detail = fmt.Sprintf("%s · la más reciente de esa línea es %s", d.Jar, latest)
		}
		add(f)
	}

	// Java
	if m.Java.Has(in.Java) {
		add(Finding{K: "java", Label: "Java", Value: fmt.Sprintf("Java %d", in.Java), State: "ok", Detail: "Ya instalado para UltraConsole"})
	} else {
		add(Finding{K: "java", Label: "Java", Value: fmt.Sprintf("Java %d", in.Java), State: "info", Detail: "Se descarga al conectarlo; no cambia el Java del sistema"})
	}

	// Puerto
	busy := ""
	for _, s := range list {
		if s.Port == d.Port && filepath.Clean(s.Dir) != filepath.Clean(d.Dir) {
			busy = s.Name + " (UltraConsole)"
		}
	}
	if busy == "" && d.Running == nil && mc.ListeningPorts()[d.Port] {
		busy = "otro programa de esta máquina"
	}
	in.PortBusy = busy
	if d.Kind == "server" {
		if !d.Props {
			add(Finding{K: "props", Label: "server.properties", Value: "No existe todavía", State: "info", Detail: "Se crea en el primer arranque"})
		} else {
			f := Finding{K: "props", Label: "server.properties", Value: fmt.Sprintf("Puerto %d · %d jugadores máx.", d.Port, d.MaxPlayers), State: "ok"}
			if busy != "" {
				f.State, f.Detail, f.Fix = "warn", fmt.Sprintf("El puerto %d lo usa %s", d.Port, busy), "port"
			} else if !d.OnlineMode && d.Velocity == nil && !d.Bungee {
				f.State, f.Detail = "warn", "online-mode=false sin proxy delante: cualquiera puede entrar con el nombre de otro"
			}
			add(f)
		}
		if len(d.Worlds) > 0 {
			names := make([]string, len(d.Worlds))
			var size int64
			for i, w := range d.Worlds {
				names[i] = w.Name
				size += w.Size
			}
			add(Finding{K: "worlds", Label: "Mundos", Value: strings.Join(names, ", "), State: "ok", Detail: human(size)})
		} else {
			add(Finding{K: "worlds", Label: "Mundos", Value: "Ninguno todavía", State: "info", Detail: "Se genera al encenderlo"})
		}
	} else if d.Proxy != nil {
		f := Finding{K: "config", Label: map[string]string{mc.Velocity: "velocity.toml", mc.BungeeCord: "config.yml"}[d.Software], Value: fmt.Sprintf("Puerto %d", d.Proxy.Port), State: "ok"}
		if d.Proxy.Online {
			f.Value += " · verifica cuentas"
		} else {
			f.State, f.Detail = "warn", "No verifica cuentas: cualquiera entra con el nombre de otro"
		}
		if busy != "" {
			f.State, f.Detail, f.Fix = "warn", fmt.Sprintf("El puerto %d lo usa %s", d.Port, busy), "port"
		}
		add(f)
		if len(d.Proxy.Servers) > 0 {
			names := make([]string, len(d.Proxy.Servers))
			local := 0
			for i, s := range d.Proxy.Servers {
				names[i] = s.Name
				if s.Host == "127.0.0.1" || s.Host == "localhost" {
					local++
				}
			}
			add(Finding{K: "servers", Label: "Servidores", Value: strings.Join(names, ", "), State: "info", Detail: fmt.Sprintf("%d en esta máquina · %d en otras", local, len(names)-local)})
		}
		fw := map[string]string{"modern": "Moderno", "bungeeguard": "BungeeGuard", "legacy": "BungeeCord (legacy)", "none": "Sin reenvío"}[d.Proxy.Forwarding]
		ff := Finding{K: "forwarding", Label: "Reenvío", Value: orDefault(fw, d.Proxy.Forwarding), State: "ok"}
		if d.Proxy.Forwarding == "legacy" {
			ff.State, ff.Detail = "warn", "Sin firma: los servidores aceptan a quien llegue a su puerto"
		}
		add(ff)
	}

	if len(d.Plugins) > 0 {
		f := Finding{K: "plugins", Label: "Plugins", Value: fmt.Sprintf("%d %s", len(d.Plugins), plural(len(d.Plugins), "plugin", "plugins")), State: "ok"}
		show := d.Plugins
		if len(show) > 6 {
			show = append(append([]string{}, show[:6]...), fmt.Sprintf("y %d más", len(d.Plugins)-6))
		}
		f.Detail = strings.Join(show, ", ")
		add(f)
	}

	if d.Start != nil {
		v := d.Start.File
		if d.Start.RAMMB > 0 {
			v += " · " + humanMB(d.Start.RAMMB)
		}
		add(Finding{K: "start", Label: "Script de arranque", Value: v, State: "ok", Detail: "UltraConsole arranca el servidor con su propio servicio; el script se deja como está"})
	} else {
		add(Finding{K: "start", Label: "Script de arranque", Value: "No encontrado", State: "info", Detail: "Se arranca con la memoria que elijas y flags de Aikar"})
	}

	if d.Kind == "server" {
		switch {
		case d.EULA:
			add(Finding{K: "eula", Label: "EULA", Value: "Aceptado", State: "ok"})
		case d.EULAFile:
			add(Finding{K: "eula", Label: "EULA", Value: "Sin aceptar", State: "error", Detail: "eula=false en eula.txt", Fix: "eula"})
		default:
			add(Finding{K: "eula", Label: "EULA", Value: "Sin aceptar", State: "error", Detail: "Falta eula.txt", Fix: "eula"})
		}
	}

	if r := d.Running; r != nil {
		det := fmt.Sprintf("PID %d · usuario %s", r.PID, r.User)
		if r.Since > 0 {
			det += " · " + ago(r.Since)
		}
		switch {
		case r.Unit != "":
			det += " · servicio " + r.Unit
		case r.Session != "":
			det += " · en " + r.Session
		}
		add(Finding{K: "proc", Label: "Proceso", Value: "Corriendo fuera de UltraConsole", State: "info", Detail: det})
	}
	add(Finding{K: "size", Label: "Tamaño", Value: human(d.Size), State: "ok"})
	return out
}

func humanMB(mb int) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

/* ---------- Conectar ---------- */

type ConnectReq struct {
	Dir     string       `json:"dir"`
	Name    string       `json:"name"`
	RAMMB   int          `json:"ramMB"`
	Fixes   []string     `json:"fixes"` // eula, port
	Port    int          `json:"port"`  // con el arreglo "port"
	Control string       `json:"control"`
	Backup  bool         `json:"backup"`
	Warn    bool         `json:"warn"`
	Via     *ClientRange `json:"via"`
	// Proxy encontrado: cómo queda la red.
	Network *NetworkReq `json:"network"`
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// Connect valida, registra y pasa el servidor a UltraConsole en segundo plano.
func (m *Manager) Connect(ctx context.Context, req ConnectReq, by string) (*Job, error) {
	in, err := m.Inspect(ctx, req.Dir)
	if err != nil {
		return nil, err
	}
	if in.Problem != "" {
		return nil, bad("dir", "%s", in.Problem)
	}
	d := in.Detected
	if d.Jar == "" {
		return nil, bad("dir", "No hay un .jar con el que arrancar el servidor.")
	}
	req.Name = strings.TrimSpace(req.Name)
	if err := m.CheckName(ctx, req.Name, ""); err != nil {
		return nil, err
	}
	observe := req.Control == "observe"
	port := d.Port
	if has(req.Fixes, "port") {
		if err := m.CheckPort(ctx, req.Port, ""); err != nil {
			return nil, err
		}
		port = req.Port
	} else if in.PortBusy != "" && !observe {
		return nil, bad("port", "El puerto %d lo usa %s: cámbialo antes de conectar.", d.Port, in.PortBusy)
	}
	if d.Kind == "server" && !d.EULA && !has(req.Fixes, "eula") && !observe {
		return nil, bad("eula", "Hay que aceptar el EULA de Minecraft para poder encenderlo.")
	}
	if !observe {
		if err := m.checkRAM(ctx, req.RAMMB, nil); err != nil {
			return nil, err
		}
	}
	needHelper := d.Running != nil || in.Move != ""
	if !observe && needHelper && !m.Helper.Available(ctx) {
		return nil, helper.ErrUnavailable
	}
	var via []mc.Plugin
	if req.Via != nil && d.Kind == "server" && !observe {
		if via, err = m.Catalog.ViaPlan(ctx, d.Software, d.Version, req.Via.Lo, req.Via.Hi, 0); err != nil {
			return nil, bad("via", "No se pudieron preparar los plugins de compatibilidad: %s", err.Error())
		}
	}
	if req.Network != nil && !observe {
		if err := m.PrepareNetwork(ctx, in, req.Network); err != nil {
			return nil, err
		}
	} else {
		req.Network = nil
	}
	java, flags := m.Catalog.JavaFor(ctx, d.Software, d.Version)
	id := Slug(req.Name)
	s := &Server{
		ID: id, Name: req.Name, Kind: d.Kind, Software: orDefault(d.Software, "custom"), Version: d.Version, Build: d.Build,
		Dir: d.Dir, Jar: d.Jar, Java: java, RAMMB: req.RAMMB, Port: port, Flags: flags, Autostart: true,
		Control: "manage", Status: "installing", Origin: "connected", CreatedBy: by,
	}
	if observe {
		s.Control, s.Status, s.RAMMB = "observe", "ready", max(req.RAMMB, 0)
		if d.Running != nil && d.Running.RAMMB > 0 {
			s.RAMMB = d.Running.RAMMB
		}
	}
	if in.Move != "" && !observe {
		s.Dir = filepath.Join(m.Cfg.ServersDir, id)
	}
	worlds := []string{}
	var wsize int64
	for _, w := range d.Worlds {
		worlds = append(worlds, w.Name)
		wsize += w.Size
	}
	viaMeta := []map[string]string{}
	for _, p := range via {
		viaMeta = append(viaMeta, map[string]string{"name": p.Name, "version": p.Version})
	}
	s.Meta = MergeMeta(nil, map[string]any{"setup": map[string]any{
		"origin": "connected", "build": d.Build, "java": java, "aikar": true, "autostart": true, "via": viaMeta,
		"from":  d.Dir,
		"found": map[string]any{"plugins": len(d.Plugins), "worlds": worlds, "worldSize": human(wsize), "backup": req.Backup, "maxPlayers": d.MaxPlayers},
	}})
	if err := m.Reg.Insert(ctx, s); err != nil {
		return nil, err
	}
	m.Audit(by, "server.connect", s.Name, d.Dir)

	job := m.Jobs.New("connect", id, "Conectando "+s.Name)
	if observe {
		job.Plan(Stage{Key: "register", Label: "Registrando en UltraConsole"})
		job.OK("register", "Solo se observa: sigue corriendo como hasta ahora")
		job.Finish(map[string]any{"port": s.Port})
		return job, nil
	}
	running := d.Running != nil
	var stages []Stage
	if req.Backup {
		stages = append(stages, Stage{Key: "backup", Label: fmt.Sprintf("Respaldando la carpeta (%s)", human(d.Size))})
	}
	if running {
		if req.Warn && d.RCON != nil && d.RCON.Password != "" {
			stages = append(stages, Stage{Key: "warn", Label: "Avisando a los jugadores"})
		}
		stages = append(stages, Stage{Key: "stop", Label: fmt.Sprintf("Deteniendo el proceso %d", d.Running.PID)})
	}
	if in.Move != "" {
		stages = append(stages, Stage{Key: "move", Label: "Pasando la carpeta a " + s.Dir})
	}
	if len(req.Fixes) > 0 {
		stages = append(stages, Stage{Key: "fixes", Label: "Aplicando los arreglos"})
	}
	stages = append(stages, Stage{Key: "java", Label: fmt.Sprintf("Java %d", java)})
	for _, p := range via {
		stages = append(stages, Stage{Key: "via-" + p.ID, Label: fmt.Sprintf("%s %s", p.Name, p.Version)})
	}
	if req.Network != nil {
		stages = append(stages, m.networkStages(ctx, req.Network)...)
	}
	stages = append(stages, Stage{Key: "units", Label: "Servicio del servidor"}, Stage{Key: "boot", Label: "Arrancando desde UltraConsole"})
	job.Plan(stages...)
	m.setBusy(id, true)
	go func() {
		defer m.setBusy(id, false)
		err := m.runConnect(context.Background(), job, s, in, req, via, running, by)
		m.finishJob(job, s, err, map[string]any{"port": s.Port, "dir": s.Dir, "symlink": in.Move != ""})
	}()
	return job, nil
}

func (m *Manager) runConnect(ctx context.Context, job *Job, s *Server, in *Inspection, req ConnectReq, via []mc.Plugin, running bool, by string) error {
	d := in.Detected
	if req.Backup {
		job.Begin("backup", "")
		os.MkdirAll(m.Cfg.BackupDir(), 0o750)
		dest := filepath.Join(m.Cfg.BackupDir(), fmt.Sprintf("%s-antes-de-conectar-%s.tar.gz", s.ID, time.Now().Format("20060102-150405")))
		var res struct {
			Size int64 `json:"size"`
		}
		if err := m.Helper.Call(ctx, helper.Request{Op: "backup", Path: d.Dir, Dest: dest, By: by}, &res); err != nil {
			if !errors.Is(err, helper.ErrUnavailable) || !m.inServersDir(d.Dir) {
				return err
			}
			n, err := helper.TarGz(ctx, d.Dir, dest)
			if err != nil {
				return err
			}
			res.Size = n
		}
		job.OK("backup", human(res.Size)+" · "+dest)
	}
	if running {
		if req.Warn && d.RCON != nil && d.RCON.Password != "" {
			job.Begin("warn", "")
			host := "127.0.0.1"
			for _, left := range []int{60, 30, 10, 5} {
				mc.RCON(host, d.RCON.Port, d.RCON.Password, fmt.Sprintf("say El servidor se reinicia en %d s para pasar a UltraConsole.", left), 3*time.Second)
				next := map[int]int{60: 30, 30: 20, 10: 5, 5: 5}[left]
				for t := 0; t < next; t++ {
					job.Detail("warn", fmt.Sprintf("reinicio en %d s", left-t), 0)
					time.Sleep(time.Second)
				}
			}
			mc.RCON(host, d.RCON.Port, d.RCON.Password, "save-all", 10*time.Second)
			job.OK("warn", "")
		}
		job.Begin("stop", "")
		var res struct {
			Units  []string `json:"units"`
			Killed bool     `json:"killed"`
		}
		if err := m.Helper.Call(ctx, helper.Request{Op: "stop", Path: d.Dir, By: by}, &res); err != nil {
			return err
		}
		detail := "Se guardó el mundo"
		if len(res.Units) > 0 {
			detail = fmt.Sprintf("Se desactivó %s para que no lo vuelva a encender", strings.Join(res.Units, ", "))
		}
		if res.Killed {
			detail = "No respondió en 2 minutos y se forzó el cierre"
		}
		job.OK("stop", detail)
	}
	if in.Move != "" {
		job.Begin("move", "")
		var res struct {
			Dir string `json:"dir"`
		}
		if err := m.Helper.Call(ctx, helper.Request{Op: "adopt", Path: d.Dir, Dest: s.Dir, By: by}, &res); err != nil {
			return err
		}
		job.OK("move", "En "+d.Dir+" queda un enlace a la carpeta nueva")
	}
	if len(req.Fixes) > 0 {
		job.Begin("fixes", "")
		var done []string
		if has(req.Fixes, "eula") {
			if err := mc.AcceptEULA(s.Dir); err != nil {
				return err
			}
			done = append(done, "EULA aceptado")
		}
		if has(req.Fixes, "port") {
			if err := setPort(s, s.Port); err != nil {
				return err
			}
			done = append(done, fmt.Sprintf("puerto %d", s.Port))
		}
		job.OK("fixes", strings.Join(done, " · "))
	}
	java, err := m.stageJava(ctx, job, "java", s.Java)
	if err != nil {
		return err
	}
	if err := m.installPlugins(ctx, job, s.Dir, via); err != nil {
		return err
	}
	if req.Network != nil {
		if err := m.applyNetwork(ctx, job, s, req.Network, by); err != nil {
			return err
		}
	}
	// Arranca si estaba corriendo (o si es un proxy recién armado: sin él nadie entra a la red).
	return m.installAndBoot(ctx, job, s, java, running || req.Network != nil)
}

// setPort cambia el puerto en la configuración del servidor o del proxy.
func setPort(s *Server, port int) error {
	switch {
	case s.Software == mc.Velocity:
		d, err := mc.Detect(s.Dir)
		if err != nil || d.Proxy == nil {
			return err
		}
		n := proxyNetwork(d.Proxy)
		n.Port = port
		return mc.WriteVelocity(s.Dir, n)
	case s.Software == mc.BungeeCord:
		d, err := mc.Detect(s.Dir)
		if err != nil || d.Proxy == nil {
			return err
		}
		n := proxyNetwork(d.Proxy)
		n.Port = port
		return mc.WriteBungee(s.Dir, n)
	}
	p, err := mc.ReadProps(filepath.Join(s.Dir, "server.properties"))
	if err != nil {
		p = mc.ParseProps("")
	}
	p.Set("server-port", strconv.Itoa(port))
	return p.Write(filepath.Join(s.Dir, "server.properties"))
}

func proxyNetwork(c *mc.ProxyConfig) mc.Network {
	return mc.Network{Port: c.Port, Online: c.Online, Forwarding: c.Forwarding, Secret: c.Secret, Motd: c.Motd, ShowMax: c.ShowMax, Servers: c.Servers, Try: c.Try, Hosts: c.Hosts}
}
