package servers

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ultraconsole/internal/mc"
)

// Datos reales para la página de Salud. Todo sale de la carpeta del servidor, de systemd y de /proc;
// lo que no se puede medir se manda vacío y la interfaz lo dice así.

type HealthCrash struct {
	Name   string `json:"name"`
	At     int64  `json:"at"`
	Reason string `json:"reason,omitempty"`
}

type HealthPlugin struct {
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type HealthFacts struct {
	At int64 `json:"at"`

	DiskTotal uint64   `json:"diskTotal"`
	DiskFree  uint64   `json:"diskFree"`
	SwapTotal int64    `json:"swapTotalMB"`
	SwapUsed  int64    `json:"swapUsedMB"`
	IOWait    *float64 `json:"iowait,omitempty"` // % del tiempo de CPU esperando al disco
	Load      float64  `json:"load"`
	Cores     int      `json:"cores"`

	Java     string `json:"java,omitempty"` // versión completa, p. ej. 21.0.5
	JavaMaj  int    `json:"javaMajor"`
	JavaNeed int    `json:"javaNeed"`
	Aikar    bool   `json:"aikar"`

	Restarts int           `json:"restarts"` // reinicios automáticos de systemd desde que se encendió
	Crashes  []HealthCrash `json:"crashes"`  // últimos 7 días

	KeepUp     int   `json:"keepUp"` // "Can't keep up!" en la última hora
	KeepUpAt   int64 `json:"keepUpAt,omitempty"`
	KeepUpMS   int   `json:"keepUpMs,omitempty"`
	LogErrors  int   `json:"logErrors"` // errores en latest.log
	PluginErrs []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"pluginErrors"`
	PluginErrSample string `json:"pluginErrorSample,omitempty"`

	PluginsOK bool           `json:"pluginsSupported"`
	Failed    []HealthPlugin `json:"failed"`
	Disabled  []string       `json:"disabled"`
	Warned    []HealthPlugin `json:"warned"`
	Updates   []HealthPlugin `json:"updates"`
	Checked   int64          `json:"updatesChecked,omitempty"`
	Via       bool           `json:"via"`

	Props       bool   `json:"props"` // hay server.properties
	Whitelist   bool   `json:"whitelist"`
	WhiteCount  int    `json:"whiteCount"`
	Ops         int    `json:"ops"`
	View        int    `json:"view"`
	Sim         int    `json:"sim"`
	OnlineMode  bool   `json:"onlineMode"`
	Rcon        bool   `json:"rcon"`
	RconPassLen int    `json:"rconPassLen"`
	RconPort    int    `json:"rconPort"`
	ServerIP    string `json:"serverIp"`

	Backups     int    `json:"backups"`
	BackupAt    int64  `json:"backupAt,omitempty"`
	BackupSize  int64  `json:"backupSize,omitempty"`
	BackupWhat  string `json:"backupWhat,omitempty"`
	BackupFree  int64  `json:"backupFree"`
	BackupAvg   int64  `json:"backupAvg"`
	BackupOK    int    `json:"backupOk"`   // desde que arrancó el panel
	BackupFail  int    `json:"backupFail"` // desde que arrancó el panel
	BackupError string `json:"backupError,omitempty"`

	Listening bool `json:"listening"`
	Spark     bool `json:"spark"`

	WfFailed     string `json:"wfFailed,omitempty"`
	WfFailedAt   int64  `json:"wfFailedAt,omitempty"`
	WfFailedStep string `json:"wfFailedStep,omitempty"`
}

var (
	keepUpRe   = regexp.MustCompile(`Can't keep up!.*?Running (\d+)ms`)
	timeRe     = regexp.MustCompile(`^\[(\d{2}):(\d{2}):(\d{2})`)
	pluginTag  = regexp.MustCompile(`\]: \[([A-Za-z0-9_.-]{2,40})\] `)
	passEvent  = regexp.MustCompile(`(?:Could not pass event \S+ to|Error occurred while enabling|Exception .*? in plugin) ([A-Za-z0-9_.-]{2,40})`)
	javaVerRe  = regexp.MustCompile(`version "([^"]+)"`)
	javaVers   sync.Map // ruta → versión
	healthMu   sync.Mutex
	healthMemo = map[string]*HealthFacts{}
	cpuPrev    [2]uint64 // total, iowait
)

// HealthFacts junta los datos; se guardan 20 segundos para que varias pestañas no repitan el trabajo.
func (m *Manager) HealthFacts(ctx context.Context, id string) (*HealthFacts, error) {
	healthMu.Lock()
	if f := healthMemo[id]; f != nil && time.Since(time.UnixMilli(f.At)) < 20*time.Second {
		healthMu.Unlock()
		return f, nil
	}
	healthMu.Unlock()

	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	f := &HealthFacts{At: time.Now().UnixMilli(), Cores: runtime.NumCPU(), Crashes: []HealthCrash{}, Failed: []HealthPlugin{}, Disabled: []string{}, Warned: []HealthPlugin{}, Updates: []HealthPlugin{}}
	// Lista vacía y no null: la interfaz lee el primero sin comprobar.
	f.PluginErrs = f.PluginErrs[:0:0]
	if f.PluginErrs == nil {
		f.PluginErrs = make([]struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		}, 0)
	}

	var st syscall.Statfs_t
	if syscall.Statfs(s.Dir, &st) == nil {
		f.DiskTotal = st.Blocks * uint64(st.Bsize)
		f.DiskFree = st.Bavail * uint64(st.Bsize)
	}
	f.SwapTotal, f.SwapUsed = swapMB()
	f.IOWait = ioWait()
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if fs := strings.Fields(string(b)); len(fs) > 0 {
			f.Load, _ = strconv.ParseFloat(fs[0], 64)
		}
	}

	f.JavaMaj = s.Java
	f.JavaNeed = 17
	if s.Kind == "server" {
		f.JavaNeed = mc.JavaGuess(s.Version)
	} else if strings.HasPrefix(s.Version, "4.") {
		f.JavaNeed = 25
	}
	if m.Java != nil && s.Java > 0 {
		f.Java = javaVersion(ctx, m.Java.Bin(s.Java))
	}
	f.Aikar = len(s.Flags) > 0

	if m.Units != nil && s.Control == "manage" {
		if out, err := m.Units.ctl(ctx, "show", "-p", "NRestarts", "--value", m.Units.Unit(s.ID)); err == nil {
			f.Restarts, _ = strconv.Atoi(strings.TrimSpace(out))
		}
	}

	f.Listening = mc.ListeningPorts()[s.Port]
	f.Crashes = recentCrashes(s.Dir)
	scanLatest(filepath.Join(s.Dir, "logs", "latest.log"), f)

	if pv, err := m.Plugins(ctx, id); err == nil && pv != nil {
		f.PluginsOK = pv.Supported
		f.Checked = pv.Checked
		for _, p := range pv.Plugins {
			name := p.Name
			if name == "" {
				name = p.ID
			}
			if strings.EqualFold(name, "ViaVersion") && p.Enabled {
				f.Via = true
			}
			if strings.EqualFold(name, "spark") && p.Enabled {
				f.Spark = true
			}
			switch {
			case p.State == "failed":
				d := p.Error
				if d == "" && len(p.Missing) > 0 {
					d = "Falta " + strings.Join(p.Missing, ", ")
				}
				f.Failed = append(f.Failed, HealthPlugin{Name: name, Detail: d})
			case !p.Enabled || p.State == "disabled":
				f.Disabled = append(f.Disabled, name)
			}
			if p.Warn != "" {
				f.Warned = append(f.Warned, HealthPlugin{Name: name, Detail: p.Warn})
			}
			if p.Update != nil {
				f.Updates = append(f.Updates, HealthPlugin{Name: name, Detail: p.Update.Version})
			}
		}
	}

	if p, err := mc.ReadProps(filepath.Join(s.Dir, "server.properties")); err == nil && s.Kind == "server" {
		f.Props = true
		f.Whitelist = p.Value("white-list", "false") == "true"
		f.View, _ = strconv.Atoi(p.Value("view-distance", "10"))
		f.Sim, _ = strconv.Atoi(p.Value("simulation-distance", "10"))
		f.OnlineMode = p.Value("online-mode", "true") == "true"
		f.Rcon = p.Value("enable-rcon", "false") == "true"
		f.RconPassLen = len(p.Value("rcon.password", ""))
		f.RconPort, _ = strconv.Atoi(p.Value("rcon.port", "25575"))
		f.ServerIP = p.Value("server-ip", "")
		f.WhiteCount = len(readJSONList(filepath.Join(s.Dir, "whitelist.json")))
		f.Ops = len(readJSONList(filepath.Join(s.Dir, "ops.json")))
	}

	if bv, err := m.Backups(ctx, id); err == nil && bv != nil {
		f.Backups = len(bv.Backups)
		f.BackupFree = bv.FreeB
		list := append([]Backup(nil), bv.Backups...)
		sort.Slice(list, func(i, j int) bool { return list[i].Created > list[j].Created })
		var sum int64
		for i, b := range list {
			if i < 5 {
				sum += b.Size
			}
		}
		if len(list) > 0 {
			b := list[0]
			f.BackupAt, f.BackupSize = b.Created, b.Size
			var labels []string
			for _, it := range b.Items {
				labels = append(labels, it.Label)
			}
			f.BackupWhat = strings.Join(labels, ", ")
			f.BackupAvg = sum / int64(min(5, len(list)))
		}
	}
	f.BackupOK, f.BackupFail, f.BackupError = m.Jobs.outcomes(id, "backup")

	if wv, err := m.Workflows(ctx, id); err == nil && wv != nil {
		week := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
		for _, w := range wv.Workflows {
			var lastRun *WfRun
			for _, r := range w.Runs {
				if r != nil && r.Status != "running" && (lastRun == nil || r.At > lastRun.At) {
					lastRun = r
				}
			}
			if lastRun == nil || lastRun.At < week || (lastRun.Status != "fail" && lastRun.Status != "timeout") || lastRun.At < f.WfFailedAt {
				continue
			}
			f.WfFailed, f.WfFailedAt = w.Name, lastRun.At
			f.WfFailedStep = lastRun.Error
			for _, st := range lastRun.Stages {
				for _, step := range st {
					if sr := lastRun.Steps[step.ID]; sr != nil && sr.Status == "fail" {
						f.WfFailedStep = step.Name
					}
				}
			}
		}
	}

	healthMu.Lock()
	healthMemo[id] = f
	healthMu.Unlock()
	return f, nil
}

func javaVersion(ctx context.Context, bin string) string {
	if v, ok := javaVers.Load(bin); ok {
		return v.(string)
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-version").CombinedOutput()
	if err != nil {
		return ""
	}
	v := ""
	if m := javaVerRe.FindSubmatch(out); m != nil {
		v = string(m[1])
	}
	javaVers.Store(bin, v)
	return v
}

func swapMB() (total, used int64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var free int64
	for _, l := range strings.Split(string(b), "\n") {
		fs := strings.Fields(l)
		if len(fs) < 2 {
			continue
		}
		n, _ := strconv.ParseInt(fs[1], 10, 64)
		switch fs[0] {
		case "SwapTotal:":
			total = n / 1024
		case "SwapFree:":
			free = n / 1024
		}
	}
	return total, total - free
}

func procStatCPU() (total, wait uint64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	fs := strings.Fields(line)
	if len(fs) < 6 || fs[0] != "cpu" {
		return 0, 0, false
	}
	for i, x := range fs[1:] {
		n, _ := strconv.ParseUint(x, 10, 64)
		total += n
		if i == 4 {
			wait = n
		}
	}
	return total, wait, true
}

// ioWait compara con la muestra anterior; la primera vez toma dos muestras seguidas.
func ioWait() *float64 {
	t, w, ok := procStatCPU()
	if !ok {
		return nil
	}
	healthMu.Lock()
	prev := cpuPrev
	cpuPrev = [2]uint64{t, w}
	healthMu.Unlock()
	if prev[0] == 0 || t <= prev[0] {
		time.Sleep(300 * time.Millisecond)
		t2, w2, ok := procStatCPU()
		if !ok || t2 <= t {
			return nil
		}
		healthMu.Lock()
		cpuPrev = [2]uint64{t2, w2}
		healthMu.Unlock()
		prev, t, w = [2]uint64{t, w}, t2, w2
	}
	p := float64(w-prev[1]) / float64(t-prev[0]) * 100
	return &p
}

func recentCrashes(dir string) []HealthCrash {
	out := []HealthCrash{}
	week := time.Now().Add(-7 * 24 * time.Hour)
	ents, _ := os.ReadDir(filepath.Join(dir, "crash-reports"))
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().Before(week) {
			continue
		}
		c := HealthCrash{Name: e.Name(), At: fi.ModTime().UnixMilli()}
		if fh, err := os.Open(filepath.Join(dir, "crash-reports", e.Name())); err == nil {
			sc := bufio.NewScanner(io.LimitReader(fh, 16<<10))
			for sc.Scan() {
				l := sc.Text()
				if d, ok := strings.CutPrefix(l, "Description: "); ok {
					c.Reason = d
				} else if c.Reason != "" && (strings.Contains(l, "Exception") || strings.Contains(l, "Error")) {
					c.Reason += " · " + strings.TrimSpace(l)
					break
				}
			}
			fh.Close()
		}
		if len(c.Reason) > 160 {
			c.Reason = c.Reason[:160] + "…"
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

// scanLatest lee el final de latest.log: avisos de lag y errores por plugin.
func scanLatest(path string, f *HealthFacts) {
	fh, err := os.Open(path)
	if err != nil {
		return
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	const tail = 8 << 20
	if fi.Size() > tail {
		fh.Seek(fi.Size()-tail, io.SeekStart)
	}
	day := fi.ModTime()
	now := time.Now()
	hourAgo := now.Add(-time.Hour)
	byPlugin := map[string]int{}
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		lv := lineLevel(l)
		if m := keepUpRe.FindStringSubmatch(l); m != nil {
			if t := timeRe.FindStringSubmatch(l); t != nil {
				h, _ := strconv.Atoi(t[1])
				mi, _ := strconv.Atoi(t[2])
				se, _ := strconv.Atoi(t[3])
				at := time.Date(day.Year(), day.Month(), day.Day(), h, mi, se, 0, time.Local)
				if at.After(now) {
					at = at.Add(-24 * time.Hour)
				}
				if at.After(hourAgo) {
					f.KeepUp++
				}
				f.KeepUpAt = at.UnixMilli()
				f.KeepUpMS, _ = strconv.Atoi(m[1])
			}
		}
		if lv != "error" {
			continue
		}
		f.LogErrors++
		name := ""
		if m := passEvent.FindStringSubmatch(l); m != nil {
			name = strings.TrimSuffix(m[1], ",")
		} else if m := pluginTag.FindStringSubmatch(l); m != nil {
			name = m[1]
		}
		if name != "" {
			byPlugin[name]++
			if f.PluginErrSample == "" || byPlugin[name] == 1 {
				if _, msg, ok := strings.Cut(l, "]: "); ok {
					if len(msg) > 160 {
						msg = msg[:160] + "…"
					}
					f.PluginErrSample = msg
				}
			}
		}
	}
	for n, c := range byPlugin {
		f.PluginErrs = append(f.PluginErrs, struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		}{n, c})
	}
	sort.Slice(f.PluginErrs, func(i, j int) bool { return f.PluginErrs[i].Count > f.PluginErrs[j].Count })
	if len(f.PluginErrs) > 5 {
		f.PluginErrs = f.PluginErrs[:5]
	}
}

// outcomes cuenta los trabajos terminados de un tipo (los que el panel recuerda desde que arrancó).
func (j *Jobs) outcomes(serverID, kind string) (ok, fail int, lastErr string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var lastAt int64
	for _, job := range j.jobs {
		if job.ServerID != serverID || job.Kind != kind {
			continue
		}
		job.mu.Lock()
		done, e, at := job.Done, job.Error, job.At
		job.mu.Unlock()
		if !done {
			continue
		}
		if e != "" {
			fail++
			if at > lastAt {
				lastAt, lastErr = at, e
			}
		} else {
			ok++
		}
	}
	return
}

// HealthPrefs: comprobaciones ignoradas y umbrales de aviso de un servidor.
type HealthPrefs struct {
	Ignored []string           `json:"ignored"`
	Th      map[string]float64 `json:"th,omitempty"`
}

var (
	checkIDRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
	thRange   = map[string][2]float64{"tps": {1, 20}, "mspt": {1, 1000}, "heap": {10, 100}, "disk": {10, 100}, "backupH": {1, 24 * 60}}
)

func (m *Manager) HealthPrefs(ctx context.Context, id string) (HealthPrefs, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return HealthPrefs{}, err
	}
	var v struct {
		H *HealthPrefs `json:"health"`
	}
	json.Unmarshal(s.Meta, &v)
	if v.H == nil {
		return HealthPrefs{Ignored: []string{}}, nil
	}
	if v.H.Ignored == nil {
		v.H.Ignored = []string{}
	}
	return *v.H, nil
}

// SaveHealthPrefs cambia lo que venga: nil deja lo que había.
func (m *Manager) SaveHealthPrefs(ctx context.Context, id string, ignored []string, th map[string]float64, by string) (HealthPrefs, error) {
	cur, err := m.HealthPrefs(ctx, id)
	if err != nil {
		return cur, err
	}
	if ignored != nil {
		if len(ignored) > 100 {
			return cur, bad("ignored", "Demasiadas comprobaciones.")
		}
		out := []string{}
		seen := map[string]bool{}
		for _, x := range ignored {
			if !checkIDRe.MatchString(x) {
				return cur, bad("ignored", "Comprobación no válida.")
			}
			if !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
		cur.Ignored = out
	}
	if th != nil {
		next := map[string]float64{}
		for k, v := range th {
			r, ok := thRange[k]
			if !ok || v < r[0] || v > r[1] {
				return cur, bad("th", "Umbral fuera de rango: %s", k)
			}
			next[k] = v
		}
		cur.Th = next
	}
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return cur, err
	}
	s.Meta = MergeMeta(s.Meta, map[string]any{"health": cur})
	if err := m.Reg.Save(ctx, s); err != nil {
		return cur, err
	}
	m.Audit(by, "health.prefs", s.Name, "")
	return cur, nil
}

// ForgetHealth hace que la próxima lectura vuelva a juntar todo.
func (m *Manager) ForgetHealth(id string) {
	healthMu.Lock()
	delete(healthMemo, id)
	healthMu.Unlock()
}
