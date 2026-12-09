package servers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ultraconsole/internal/config"
	"ultraconsole/internal/helper"
	"ultraconsole/internal/mc"
	"ultraconsole/internal/store"
)

// Manager reúne todo lo de los servidores.
type Manager struct {
	Cfg     *config.Config
	Reg     *Registry
	Units   *Systemd
	Catalog *mc.Catalog
	Java    *mc.Java
	Helper  *helper.Client
	Jobs    *Jobs
	Log     *slog.Logger
	Audit   func(actor, action, target, detail string)
	// Peers: en el panel, quien configura los servidores de otras máquinas que entran a una red.
	Peers NetPeer

	mu    sync.Mutex
	cpu   map[string]cpuSample
	ping  map[string]pingSample
	busy  map[string]int           // trabajos en curso por servidor (no se puede quitar mientras haya alguno)
	locks map[string]*sync.RWMutex // respaldos en paralelo (lectura); restaurar y regenerar esperan su turno (escritura)
	saves map[string]int           // respaldos que tienen el guardado pausado (save-off)
	// Archivos guardados desde el panel que piden reiniciar: servidor → ruta → cuándo.
	fileChanges map[string]map[string]int64
	wf          *wfEngine
}

type cpuSample struct {
	ns uint64
	at time.Time
}

type pingSample struct {
	st *mc.Status
	at time.Time
}

func New(cfg *config.Config, st *store.Store, log *slog.Logger) *Manager {
	units := NewSystemd(cfg.Prefix())
	if exe, err := os.Executable(); err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		units.Self = exe
	}
	units.Trash = filepath.Join(cfg.DataDir, "trash")
	return &Manager{
		Cfg:     cfg,
		Reg:     &Registry{st: st},
		Units:   units,
		Catalog: mc.NewCatalog(),
		Java:    mc.NewJava(cfg.JavaDir()),
		Helper:  &helper.Client{Path: cfg.Helper()},
		Jobs:    newJobs(),
		Log:     log,
		Audit:   st.Audit,
		cpu:     map[string]cpuSample{},
		ping:    map[string]pingSample{},
		busy:    map[string]int{},
		locks:   map[string]*sync.RWMutex{},
		saves:   map[string]int{},
		wf:      newWfEngine(),
	}
}

// Recover se llama al arrancar el panel: lo que quedó instalándose cuando el panel se cerró ya no avanza.
func (m *Manager) Recover(ctx context.Context) {
	list, err := m.Reg.List(ctx)
	if err != nil {
		return
	}
	for _, s := range list {
		if s.Status == "installing" {
			s.Status, s.Error = "failed", "El panel se reinició durante la instalación. Bórralo y vuelve a crearlo."
			m.Reg.Save(ctx, s)
		}
	}
	os.RemoveAll(m.Cfg.UploadDir() + "/.tmp")
	// Unidades escritas antes de los cambios de plugins en espera o del registro del recolector: se reescriben.
	// El registro del recolector entra en vigor en el próximo reinicio de cada servidor.
	for _, s := range list {
		if s.Control != "manage" || s.Status != "ready" || m.Units.Self == "" {
			continue
		}
		legacyNetty(s)
		b, err := os.ReadFile(filepath.Join(m.Units.UnitDir, m.Units.Unit(s.ID)))
		if err == nil && (!strings.Contains(string(b), "apply-staged") || !strings.Contains(string(b), "java.awt.headless") || (len(gcLogFlags(s)) > 0 && !strings.Contains(string(b), gcLogName))) {
			if err := m.Units.WriteUnits(ctx, s, m.Java.Bin(s.Java)); err != nil {
				m.Log.Warn("reescribir unidad", "servidor", s.Name, "error", err)
			}
		}
	}
	if bootUptime() < 15*time.Minute {
		go m.bootStart(ctx, list)
	}
	go m.expireBans(ctx)
	go m.autoBackups(ctx)
	m.loadPanelSettings(ctx)
	go m.workflowLoop(ctx)
	go m.workflowEvents(ctx)
	go m.tickLoop(ctx)
	go m.notifyLoop(ctx)
}

// bootUptime dice cuánto lleva encendida la máquina (0 si no se puede leer).
func bootUptime() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Hour
	}
	f, _ := strconv.ParseFloat(strings.Fields(string(b) + " 0")[0], 64)
	return time.Duration(f * float64(time.Second))
}

// bootStart es el respaldo tras un reinicio de la VPS: systemd ya debería haber encendido los servidores
// con arranque automático; los que sigan apagados (unidad sin activar, Java borrado…) se encienden aquí.
func (m *Manager) bootStart(ctx context.Context, list []*Server) {
	if err := m.Units.Ready(ctx); err != nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
	}
	var ids []string
	for _, s := range list {
		if s.Autostart && s.Control == "manage" && s.Status == "ready" {
			ids = append(ids, s.ID)
		}
	}
	states := m.Units.States(ctx, ids)
	for _, s := range list {
		if !s.Autostart || s.Control != "manage" || s.Status != "ready" {
			continue
		}
		if st := states[s.ID]; st.Active == "active" || st.Active == "activating" {
			continue
		}
		if err := m.ensureRuntime(ctx, s); err != nil {
			m.Log.Warn("arranque tras reinicio", "servidor", s.Name, "error", err)
			continue
		}
		m.Units.ctl(ctx, "enable", m.Units.Unit(s.ID))
		if err := m.Units.Start(ctx, s.ID); err != nil {
			m.Log.Warn("arranque tras reinicio", "servidor", s.Name, "error", err)
		}
	}
}

// setBusy cuenta los trabajos en curso de un servidor. No excluye: varios pueden correr a la vez.
func (m *Manager) setBusy(id string, v bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v {
		m.busy[id]++
	} else if m.busy[id]--; m.busy[id] <= 0 {
		delete(m.busy, id)
	}
	return true
}

func (m *Manager) lockOf(id string) *sync.RWMutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.locks[id]
	if l == nil {
		l = &sync.RWMutex{}
		m.locks[id] = l
	}
	return l
}

// shared toma el turno compartido (respaldos): si hay una restauración en curso, avisa y espera.
func (m *Manager) shared(id string, wait func()) func() {
	l := m.lockOf(id)
	if !l.TryRLock() {
		wait()
		l.RLock()
	}
	return l.RUnlock
}

// exclusive toma el turno de quien reemplaza archivos (restaurar, regenerar): espera a los respaldos en curso.
func (m *Manager) exclusive(id string, wait func()) func() {
	l := m.lockOf(id)
	if !l.TryLock() {
		wait()
		l.Lock()
	}
	return l.Unlock
}

// holdSaves pausa el guardado del servidor mientras se copia. Con varios respaldos a la vez,
// el primero manda save-off y el último en terminar save-on.
func (m *Manager) holdSaves(s *Server) func() {
	m.mu.Lock()
	m.saves[s.ID]++
	first := m.saves[s.ID] == 1
	m.mu.Unlock()
	if first {
		Send(s.Dir, "save-off")
	}
	Send(s.Dir, "save-all flush")
	time.Sleep(4 * time.Second)
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			m.saves[s.ID]--
			last := m.saves[s.ID] <= 0
			if last {
				delete(m.saves, s.ID)
			}
			m.mu.Unlock()
			if last {
				Send(s.Dir, "save-on")
			}
		})
	}
}

/* ---------- Estado en vivo ---------- */

// View es un servidor tal como lo ve la interfaz: el registro más su estado ahora.
type View struct {
	*Server
	State   string   `json:"state"` // online, starting, stopping, restarting, offline
	Crashed bool     `json:"crashed,omitempty"`
	Players int      `json:"players"`
	Max     int      `json:"maxPlayers"`
	Names   []string `json:"names,omitempty"`
	// Proxy: en qué servidor de la red está cada jugador conectado.
	Where map[string]string `json:"where,omitempty"`
	CPU   float64           `json:"cpu"`
	MemMB int               `json:"memMB"`
	// Ticks: "ok" con TPS (y MSPT si el software lo da), "pending" mientras llega la primera lectura,
	// "unsupported" si el software no trae el comando tps (un jar propio).
	Ticks string   `json:"ticks,omitempty"`
	TPS   *float64 `json:"tps,omitempty"`
	MSPT  *float64 `json:"mspt,omitempty"`
	Since int64    `json:"since,omitempty"`
	PID   int      `json:"pid,omitempty"`
	Job   string   `json:"job,omitempty"`
	// Whitelist: lo que dice server.properties (el comando `whitelist on|off` lo guarda ahí).
	Whitelist bool `json:"whitelist"`
}

func (m *Manager) Views(ctx context.Context) ([]*View, error) {
	list, err := m.Reg.List(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, s := range list {
		if s.Control == "manage" && s.Status == "ready" {
			ids = append(ids, s.ID)
		}
	}
	states := m.Units.States(ctx, ids)
	out := make([]*View, 0, len(list))
	for _, s := range list {
		out = append(out, m.view(s, states[s.ID]))
	}
	return out, nil
}

func (m *Manager) View(ctx context.Context, id string) (*View, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	var st UnitState
	if s.Control == "manage" && s.Status == "ready" {
		st = m.Units.States(ctx, []string{id})[id]
	}
	return m.view(s, st), nil
}

func (m *Manager) view(s *Server, u UnitState) *View {
	v := &View{Server: s, State: "offline"}
	if j := m.Jobs.ForServer(s.ID); j != nil && !j.Done {
		v.Job = j.ID
	}
	if s.Status != "ready" {
		return v
	}
	if s.Kind == "server" {
		v.Whitelist = propBool(s.Dir, "white-list")
	}
	if s.Control == "observe" {
		if st := m.pingCached(s); st != nil {
			v.State, v.Players, v.Max, v.Names = "online", st.Online, st.Max, st.Players
		}
		return v
	}
	switch u.Active {
	case "active":
		v.State = "starting"
		if m.booted(s) {
			v.State = "online"
		}
	case "activating":
		v.State = "starting"
		if u.Sub == "auto-restart" {
			v.State = "restarting"
		}
	case "deactivating":
		v.State = "stopping"
	case "failed":
		v.Crashed = true
	}
	v.PID, v.Since = u.PID, u.Since
	v.MemMB = int(u.MemB >> 20)
	if u.MemB == ^uint64(0) {
		v.MemMB = 0
	}
	m.mu.Lock()
	if prev, ok := m.cpu[s.ID]; ok && u.CPUNs >= prev.ns && u.Active == "active" {
		dt := time.Since(prev.at).Seconds()
		if dt > 0.5 {
			v.CPU = float64(u.CPUNs-prev.ns) / 1e9 / dt * 100 / float64(runtime.NumCPU())
		}
	}
	if prev, ok := m.cpu[s.ID]; !ok || time.Since(prev.at) > 2*time.Second {
		m.cpu[s.ID] = cpuSample{u.CPUNs, time.Now()}
	}
	m.mu.Unlock()
	if v.State == "online" {
		if st := m.pingCached(s); st != nil {
			v.Players, v.Max, v.Names = st.Online, st.Max, st.Players
			// El ping del proxy no trae nombres: salen de su consola. Si el ping dice que no hay nadie, no hay nadie.
			if s.Kind == "proxy" && st.Online > 0 && len(st.Players) == 0 {
				v.Names, v.Where = proxyPlayers(s)
			}
		}
	}
	if s.Kind == "server" {
		switch t, ok := lastTicks(s.ID); {
		case !tickSupported(s):
			v.Ticks = "unsupported"
		case ok && v.State == "online":
			v.Ticks, v.TPS = "ok", &t.TPS
			if t.MSPT >= 0 {
				v.MSPT = &t.MSPT
			}
		default:
			v.Ticks = "pending"
		}
	}
	return v
}

func (m *Manager) pingCached(s *Server) *mc.Status {
	m.mu.Lock()
	p, ok := m.ping[s.ID]
	m.mu.Unlock()
	if ok && time.Since(p.at) < 4*time.Second {
		return p.st
	}
	st, err := mc.Ping("127.0.0.1", s.Port, 800*time.Millisecond)
	if err != nil {
		st = nil
	}
	m.mu.Lock()
	m.ping[s.ID] = pingSample{st, time.Now()}
	m.mu.Unlock()
	return st
}

// booted mira la consola desde el último arranque: Minecraft y Velocity escriben "Done (", BungeeCord "Listening on".
func (m *Manager) booted(s *Server) bool {
	tail := tailText(ConsoleLog(s.Dir), 256<<10)
	if i := strings.LastIndex(tail, "[UltraConsole] Arrancando"); i >= 0 {
		tail = tail[i:]
	}
	return strings.Contains(tail, "Done (") || strings.Contains(tail, "Listening on /")
}

func tailText(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := st.Size() - max
	if off < 0 {
		off = 0
	}
	b := make([]byte, st.Size()-off)
	n, _ := f.ReadAt(b, off)
	return string(b[:n])
}

/* ---------- Encendido ---------- */

var ErrObserved = errors.New("este servidor solo se observa: se enciende y apaga fuera de UltraConsole")

func (m *Manager) Power(ctx context.Context, id, action, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Control != "manage" {
		return ErrObserved
	}
	if s.Status != "ready" {
		return fmt.Errorf("el servidor todavía no está listo")
	}
	switch action {
	case "start":
		if err := m.ensureRuntime(ctx, s); err != nil {
			return err
		}
		err = m.Units.Start(ctx, id)
	case "stop":
		err = m.Units.Stop(ctx, id)
	case "restart":
		if err := m.ensureRuntime(ctx, s); err != nil {
			return err
		}
		err = m.Units.Restart(ctx, id)
	case "kill":
		_, err = m.Units.ctl(ctx, "kill", "--signal=SIGKILL", m.Units.Unit(id))
	default:
		return fmt.Errorf("acción desconocida")
	}
	if err == nil && s.Kind == "proxy" && (action == "start" || action == "restart") {
		// Al arrancar, el proxy lee la red entera: ya no queda nada sin aplicar.
		var meta map[string]any
		if json.Unmarshal(s.Meta, &meta) == nil {
			if n, ok := meta["net"].(map[string]any); ok && (n["pending"] != nil || n["live"] != nil) {
				delete(n, "pending")
				delete(n, "live")
				s.Meta = MergeMeta(s.Meta, map[string]any{"net": n})
				m.Reg.Save(ctx, s)
			}
		}
	}
	if err == nil {
		m.Audit(by, "server."+action, s.Name, "")
	}
	return err
}

// ensureRuntime revisa antes de encender que estén el Java y las unidades (pueden faltar tras mover el panel de máquina).
func (m *Manager) ensureRuntime(ctx context.Context, s *Server) error {
	legacyNetty(s)
	if !m.Java.Has(s.Java) {
		if _, err := m.Java.Ensure(ctx, s.Java, nil); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(m.Units.UnitDir, m.Units.Unit(s.ID))); err != nil {
		return m.Units.WriteUnits(ctx, s, m.Java.Bin(s.Java))
	}
	return nil
}

/* ---------- Consola ---------- */

// Console devuelve lo escrito en la consola desde el byte `from` (como mucho 256 KB). Con from < 0, el final.
func (m *Manager) Console(ctx context.Context, id string, from int64) (lines []string, next int64, err error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(ConsoleLog(s.Dir))
	if err != nil {
		return nil, 0, nil
	}
	defer f.Close()
	st, _ := f.Stat()
	size := st.Size()
	aligned := from >= 0 && from <= size && size-from <= 256<<10
	if from < 0 || from > size {
		from = size - 64<<10
	}
	if from < 0 {
		from = 0
	}
	if size-from > 256<<10 {
		from = size - 256<<10
	}
	f.Seek(from, io.SeekStart)
	r := bufio.NewReader(io.LimitReader(f, size-from))
	// Si se empezó a mitad de línea, se descarta ese pedazo.
	if from > 0 && !aligned {
		if _, err := r.ReadString('\n'); err != nil {
			return nil, size, nil
		}
	}
	read := from
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			break
		}
		read += int64(len(l))
		lines = append(lines, strings.TrimRight(l, "\r\n"))
	}
	return hideTickLines(s.ID, lines), read, nil
}

func (m *Manager) Command(ctx context.Context, id, cmd, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Control != "manage" {
		return ErrObserved
	}
	noteUserTicks(s.ID, cmd)
	if err := Send(s.Dir, cmd); err != nil {
		return err
	}
	m.Audit(by, "server.command", s.Name, cmd)
	return nil
}

/* ---------- Máquina ---------- */

type Machine struct {
	Host       string         `json:"host"`
	IP         string         `json:"ip"`
	OS         string         `json:"os"`
	Cores      int            `json:"cores"`
	RAMMB      int            `json:"ramMB"`
	ReservedMB int            `json:"reservedMB"`
	DiskMB     int64          `json:"diskMB"`
	FreeDiskMB int64          `json:"freeDiskMB"`
	ServersDir string         `json:"serversDir"`
	Java       []int          `json:"java"`
	Git        bool           `json:"git"`
	Helper     bool           `json:"helper"`
	Ports      map[int]string `json:"ports"`
	Families   []string       `json:"families"`
	Home       string         `json:"home"`
}

func (m *Manager) Machine(ctx context.Context) *Machine {
	mm := &Machine{OS: osName(), Cores: runtime.NumCPU(), ServersDir: m.Cfg.ServersDir, Java: m.Java.Installed()}
	mm.Host, _ = os.Hostname()
	mm.IP = localIP()
	mm.RAMMB = memTotalMB()
	mm.ReservedMB = 2048
	if mm.RAMMB <= 4096 {
		mm.ReservedMB = 1024
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(m.Cfg.ServersDir, &fs) == nil {
		mm.DiskMB = int64(fs.Blocks) * int64(fs.Bsize) >> 20
		mm.FreeDiskMB = int64(fs.Bavail) * int64(fs.Bsize) >> 20
	}
	_, err := exec.LookPath("git")
	mm.Git = err == nil
	mm.Helper = m.Helper.Available(ctx)
	mm.Ports = m.usedPorts(ctx)
	mm.Families, _ = m.Catalog.Families(ctx)
	// Listas vacías como [] y no null: la interfaz las recorre sin revisar.
	if mm.Java == nil {
		mm.Java = []int{}
	}
	if mm.Families == nil {
		mm.Families = []string{}
	}
	if mm.Ports == nil {
		mm.Ports = map[int]string{}
	}
	mm.Home = "/home"
	return mm
}

// usedPorts: los de los servidores del panel (aunque estén apagados) y lo que esté escuchando en la máquina.
func (m *Manager) usedPorts(ctx context.Context) map[int]string {
	out := map[int]string{}
	for p := range mc.ListeningPorts() {
		out[p] = "Otro programa"
	}
	if _, p, err := net.SplitHostPort(m.Cfg.Listen); err == nil {
		n, _ := strconv.Atoi(p)
		out[n] = "UltraConsole"
	}
	if out[22] != "" {
		out[22] = "SSH"
	}
	list, _ := m.Reg.List(ctx)
	for _, s := range list {
		out[s.Port] = s.Name + " (UltraConsole)"
	}
	return out
}

func osName() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return "Linux"
}

func memTotalMB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "MemTotal:"); ok {
			n, _ := strconv.Atoi(strings.Fields(v)[0])
			return n / 1024
		}
	}
	return 0
}

func localIP() string {
	c, err := net.Dial("udp", "1.1.1.1:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

// Remove quita un servidor del panel. Con files borra también su carpeta (solo si está dentro de la del panel).
func (m *Manager) Remove(ctx context.Context, id string, files bool, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	busy := m.busy[id] > 0
	m.mu.Unlock()
	if busy {
		return &UserError{"", "Espera a que termine lo que está haciendo."}
	}
	// Una instalación del panel que no llegó a terminar no deja su carpeta a medias: bloquearía el nombre.
	if !files && s.Status != "ready" && createdByPanel(s.Meta) {
		files = true
	}
	// Solo se borra lo que está dentro de la carpeta de servidores (y nunca esa carpeta entera).
	if files && (!m.inServersDir(s.Dir) || filepath.Clean(s.Dir) == filepath.Clean(m.Cfg.ServersDir)) {
		return bad("files", "La carpeta %s está fuera de la de servidores: el panel no la borra. Quítalo del panel y bórrala a mano si quieres.", s.Dir)
	}
	if s.Control == "manage" {
		m.Units.RemoveUnits(ctx, id)
	}
	// Los servidores que estaban detrás de este proxy vuelven a recibir jugadores por su cuenta.
	if s.Kind == "proxy" {
		list, _ := m.Reg.List(ctx)
		local := map[string]bool{}
		for _, x := range list {
			local[x.ID] = true
			nets := netsOf(x)
			if !slices.Contains(nets, id) {
				continue
			}
			rest := slices.DeleteFunc(nets, func(n string) bool { return n == id })
			if len(rest) > 0 {
				x.Meta = MergeMeta(x.Meta, map[string]any{"behind": rest[0], "nets": rest})
			} else {
				x.Meta = MergeMeta(x.Meta, map[string]any{"behind": nil, "bind": "public", "nets": nil})
			}
			m.Reg.Save(ctx, x)
		}
		// Los de otras máquinas también salen de esta red.
		if net, ok := readNet(s.Meta); ok && m.Peers != nil {
			for _, b := range net.Backends {
				if b.ServerID != "" && !local[b.ServerID] {
					m.Peers.NetLeave(ctx, b.ServerID, NetLeaveReq{Proxy: id, ProxyName: s.Name}, by)
				}
			}
		}
	}
	if err := m.Reg.Delete(ctx, id); err != nil {
		return err
	}
	m.forgetNotifs(ctx, id)
	var rmErr error
	if files {
		rmErr = os.RemoveAll(s.Dir)
		os.RemoveAll(m.historyRepo(id)) // el historial de archivos ya no tiene a qué apuntar
	}
	m.wfDrop(id)
	m.Audit(by, "server.remove", s.Name, map[bool]string{true: "con archivos", false: "archivos conservados"}[files])
	if rmErr != nil {
		return fmt.Errorf("se quitó del panel, pero no se pudo borrar toda la carpeta %s: %v", s.Dir, rmErr)
	}
	return nil
}

// Update cambia lo editable desde el panel. Lo que necesita reiniciar se aplica en el próximo arranque.
type UpdateReq struct {
	Name      *string        `json:"name"`
	RAMMB     *int           `json:"ramMB"`
	Autostart *bool          `json:"autostart"`
	Meta      map[string]any `json:"meta"`
}

func (m *Manager) Update(ctx context.Context, id string, u UpdateReq, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	units := false
	if u.Name != nil && *u.Name != s.Name {
		if err := m.CheckName(ctx, *u.Name, id); err != nil {
			return err
		}
		s.Name = strings.TrimSpace(*u.Name)
		units = true
	}
	if u.RAMMB != nil && *u.RAMMB != s.RAMMB {
		if err := m.checkRAM(ctx, *u.RAMMB, map[string]int{id: s.RAMMB}); err != nil {
			return err
		}
		s.RAMMB = *u.RAMMB
		units = true
	}
	if u.Autostart != nil {
		s.Autostart = *u.Autostart
		units = true
	}
	// Entrar o salir de una red lo hace el proxy (syncNetwork): aquí se ignora para no pisar el puerto que deja.
	if s.Kind == "server" && u.Meta != nil {
		// Cerrar al exterior un servidor que ya está detrás de un proxy sí se hace aquí.
		if u.Meta["bind"] == "local" && s.Meta != nil {
			var cur struct {
				Behind string `json:"behind"`
				Bind   string `json:"bind"`
			}
			json.Unmarshal(s.Meta, &cur)
			if cur.Behind != "" && cur.Bind != "local" {
				if err := m.bindLocal(ctx, s, by); err != nil {
					return err
				}
			}
		}
		delete(u.Meta, "behind")
		delete(u.Meta, "bind")
		delete(u.Meta, "nets")
		if len(u.Meta) == 0 && u.Name == nil && u.RAMMB == nil && u.Autostart == nil {
			return nil
		}
	}
	oldNet, hadNet := readNet(s.Meta)
	_, netChanged := u.Meta["net"]
	prevMeta := s.Meta
	if u.Meta != nil {
		s.Meta = MergeMeta(s.Meta, u.Meta)
	}
	if err := m.Reg.Save(ctx, s); err != nil {
		return err
	}
	if s.Kind == "proxy" && netChanged {
		if cur, ok := readNet(s.Meta); ok {
			if !hadNet {
				oldNet = netMeta{}
			}
			if err := m.syncNetwork(ctx, s, oldNet, cur, by); err != nil {
				// Si no se pudo llevar a todos los servidores, la red queda como estaba: así al reintentar
				// se vuelve a aplicar entero y no se saltan los que quedaron sin cambiar.
				s.Meta = prevMeta
				if serr := m.Reg.Save(ctx, s); serr != nil {
					return errors.Join(err, serr)
				}
				return err
			}
		}
	}
	if units && s.Control == "manage" && s.Status == "ready" {
		return m.Units.WriteUnits(ctx, s, m.Java.Bin(s.Java))
	}
	return nil
}

// createdByPanel: lo instaló el panel (no se conectó una carpeta que ya existía).
func createdByPanel(meta json.RawMessage) bool {
	var m struct {
		Setup struct {
			Origin string `json:"origin"`
		} `json:"setup"`
	}
	json.Unmarshal(meta, &m)
	return m.Setup.Origin == "created"
}
