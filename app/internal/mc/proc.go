package mc

import (
	"bufio"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Process es un Java corriendo dentro de una carpeta de servidor, fuera de UltraConsole.
type Process struct {
	PID   int    `json:"pid"`
	User  string `json:"user"`
	Since int64  `json:"since"`
	RAMMB int    `json:"ramMB,omitempty"`
	// Unidad de systemd que lo mantiene vivo (minecraft.service); si se detiene solo el proceso, systemd lo relanza.
	Unit string `json:"unit,omitempty"`
	// screen o tmux, si corre dentro de una sesión de terminal.
	Session string `json:"session,omitempty"`
}

// FindProcesses busca procesos de Java cuya carpeta de trabajo es dir. Para ver procesos de otros
// usuarios hace falta root: el panel lo pide al ayudante.
func FindProcesses(dir string) []Process {
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		want = dir
	}
	ents, _ := os.ReadDir("/proc")
	var out []Process
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		base := "/proc/" + e.Name()
		cwd, err := os.Readlink(base + "/cwd")
		if err != nil || (cwd != want && cwd != dir) {
			continue
		}
		exe, _ := os.Readlink(base + "/exe")
		if !strings.Contains(filepath.Base(exe), "java") {
			continue
		}
		p := Process{PID: pid}
		if st, err := os.Stat(base); err == nil {
			if s, ok := st.Sys().(*syscall.Stat_t); ok {
				p.User = userName(int(s.Uid))
			}
		}
		p.Since = startTime(base)
		if cmd, err := os.ReadFile(base + "/cmdline"); err == nil {
			for _, a := range strings.Split(string(cmd), "\x00") {
				if m := xmx.FindStringSubmatch(a); m != nil {
					n, _ := strconv.Atoi(m[1])
					if strings.EqualFold(m[2], "g") {
						n *= 1024
					}
					p.RAMMB = n
				}
			}
		}
		p.Unit = systemdUnit(base)
		p.Session = terminalSession(pid)
		out = append(out, p)
	}
	return out
}

func userName(uid int) string {
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return u.Username
	}
	return strconv.Itoa(uid)
}

// startTime convierte el arranque del proceso (en ticks desde el encendido) a milisegundos Unix.
func startTime(base string) int64 {
	b, err := os.ReadFile(base + "/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return 0
	}
	ticks, _ := strconv.ParseInt(f[19], 10, 64)
	return bootTime() + ticks*10 // 100 ticks por segundo en Linux
}

func bootTime() int64 {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "btime "); ok {
			n, _ := strconv.ParseInt(v, 10, 64)
			return n * 1000
		}
	}
	return 0
}

// systemdUnit da la unidad de sistema que contiene al proceso, si no es una sesión de usuario.
func systemdUnit(base string) string {
	b, err := os.ReadFile(base + "/cgroup")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		_, path, ok := strings.Cut(l, "::")
		if !ok {
			continue
		}
		if strings.HasPrefix(path, "/system.slice/") {
			unit := strings.Split(strings.TrimPrefix(path, "/system.slice/"), "/")[0]
			if strings.HasSuffix(unit, ".service") && !strings.HasPrefix(unit, "ssh") && unit != "cron.service" {
				return unit
			}
		}
	}
	return ""
}

func terminalSession(pid int) string {
	for i := 0; i < 6 && pid > 1; i++ {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return ""
		}
		s := string(b)
		o, c := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if o < 0 || c < o {
			return ""
		}
		name := strings.ToLower(s[o+1 : c])
		if strings.HasPrefix(name, "screen") {
			return "screen"
		}
		if strings.HasPrefix(name, "tmux") {
			return "tmux"
		}
		f := strings.Fields(s[c+1:])
		if len(f) < 2 {
			return ""
		}
		pid, _ = strconv.Atoi(f[1])
	}
	return ""
}

// ListeningPorts son los puertos TCP en escucha en esta máquina (IPv4 e IPv6).
func ListeningPorts() map[int]bool {
	out := map[int]bool{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		file, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(file)
		sc.Scan()
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 4 || fs[3] != "0A" {
				continue
			}
			if i := strings.LastIndexByte(fs[1], ':'); i >= 0 {
				if p, err := strconv.ParseInt(fs[1][i+1:], 16, 32); err == nil {
					out[int(p)] = true
				}
			}
		}
		file.Close()
	}
	return out
}

// Uptime para mostrar: "6 d 3 h".
func Uptime(since int64) time.Duration {
	if since == 0 {
		return 0
	}
	return time.Since(time.UnixMilli(since))
}
