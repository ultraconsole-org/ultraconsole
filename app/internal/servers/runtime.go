package servers

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/template"
	"time"

	"ultraconsole/internal/mc"
)

// Cada servidor es un servicio de usuario de systemd (del usuario del panel, con linger): sigue encendido
// aunque el panel se reinicie o se actualice, y systemd lo vuelve a levantar si se cae.
// La consola entra por un FIFO (uc-<id>.socket) y sale a .ultraconsole/console.log dentro de su carpeta.

const metaDir = ".ultraconsole"

func ConsoleLog(dir string) string { return filepath.Join(dir, metaDir, "console.log") }
func stdinFIFO(dir string) string  { return filepath.Join(dir, metaDir, "stdin") }

// Systemd maneja las unidades de usuario.
type Systemd struct {
	Prefix string
	// Carpeta de unidades de usuario (~/.config/systemd/user).
	UnitDir string
	// Self es el binario del panel y Trash la papelera (data_dir/trash): antes de arrancar, el servicio aplica
	// los cambios de plugins en espera (ultraconsole apply-staged).
	Self  string
	Trash string
	env   []string
}

func NewSystemd(prefix string) *Systemd {
	home, _ := os.UserHomeDir()
	uid := os.Getuid()
	run := fmt.Sprintf("/run/user/%d", uid)
	return &Systemd{
		Prefix:  prefix,
		UnitDir: filepath.Join(home, ".config", "systemd", "user"),
		env:     append(os.Environ(), "XDG_RUNTIME_DIR="+run, "DBUS_SESSION_BUS_ADDRESS=unix:path="+run+"/bus"),
	}
}

func (d *Systemd) Unit(id string) string { return d.Prefix + id + ".service" }
func (d *Systemd) sock(id string) string { return d.Prefix + id + ".socket" }

func (d *Systemd) ctl(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	cmd.Env = d.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("systemctl --user %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// Ready dice si el administrador de servicios del usuario del panel responde.
func (d *Systemd) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := d.ctl(ctx, "is-system-running"); err != nil && !strings.Contains(err.Error(), "degraded") && !strings.Contains(err.Error(), "starting") {
		return fmt.Errorf("los servicios del usuario del panel no responden (¿falta 'loginctl enable-linger %s'?): %w", os.Getenv("USER"), err)
	}
	return nil
}

var serviceTmpl = template.Must(template.New("svc").Funcs(template.FuncMap{"q": quoteArg}).Parse(`# Creado por UltraConsole. Se reescribe al cambiar el servidor desde el panel.
[Unit]
Description=UltraConsole · {{.Name}}
Requires={{.Socket}}
After={{.Socket}} network-online.target

[Service]
Type=simple
WorkingDirectory={{q .Dir}}
ExecStartPre=/bin/echo "[UltraConsole] Arrancando"
{{if .Self}}ExecStartPre=-{{q .Self}} apply-staged {{q .Dir}} {{q .Trash}}
{{end}}
ExecStart={{q .Java}}{{range .Args}} {{q .}}{{end}}
Sockets={{.Socket}}
StandardInput=socket
StandardOutput=append:{{.Log}}
StandardError=inherit
Restart={{.Restart}}
RestartSec=10
StartLimitIntervalSec=300
StartLimitBurst=4
TimeoutStopSec=120
SuccessExitStatus=0 1 130 143
KillSignal=SIGTERM
LimitNOFILE=65535

[Install]
WantedBy=default.target
`))

var socketTmpl = template.Must(template.New("sock").Parse(`# Creado por UltraConsole: la entrada de la consola.
[Unit]
Description=Consola de {{.Name}}

[Socket]
ListenFIFO={{.FIFO}}
SocketMode=0600
RemoveOnStop=false
`))

// quoteArg cita un argumento para ExecStart de systemd.
func quoteArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\;$%") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(s) + `"`
}

// JavaArgs arma la línea de Java de un servidor.
func JavaArgs(s *Server) []string {
	args := []string{fmt.Sprintf("-Xms%dM", s.RAMMB), fmt.Sprintf("-Xmx%dM", s.RAMMB)}
	args = append(args, s.Flags...)
	args = append(args, gcLogFlags(s)...)
	// Sin pantalla igual: la ventana del servidor nunca se abre bajo systemd.
	args = append(args, "-Djava.awt.headless=true", "-Dfile.encoding=UTF-8", "-jar", s.Jar)
	// CraftBukkit y sus derivados anteriores a 1.14 no conocen --nogui y se cierran al verlo.
	if s.Kind == "server" && (s.Version == "" || mc.CompareVersions(s.Version, "1.14") >= 0) {
		args = append(args, "--nogui")
	}
	return args
}

// legacyNetty: hasta 1.12 Minecraft trae un Netty cuyo transporte nativo (epoll) no funciona con Java 9 o más
// ("Unable to access address of buffer" en cada lectura). Con use-native-transport=false usa el de Java.
func legacyNetty(s *Server) {
	if s.Kind != "server" || s.Control != "manage" || s.Java <= 8 || s.Version == "" || mc.CompareVersions(s.Version, "1.13") >= 0 {
		return
	}
	path := filepath.Join(s.Dir, "server.properties")
	p, err := mc.ReadProps(path)
	if err != nil {
		return
	}
	if v, _ := p.Get("use-native-transport"); v == "false" {
		return
	}
	p.Set("use-native-transport", "false")
	p.Write(path)
}

// WriteUnits escribe las unidades del servidor y recarga systemd. La activación al arrancar la máquina sigue a Autostart.
func (d *Systemd) WriteUnits(ctx context.Context, s *Server, java string) error {
	legacyNetty(s)
	if err := os.MkdirAll(d.UnitDir, 0o750); err != nil {
		return err
	}
	md := filepath.Join(s.Dir, metaDir)
	if err := os.MkdirAll(md, 0o750); err != nil {
		return err
	}
	var svc, sock bytes.Buffer
	data := map[string]any{
		"Name": s.Name, "Dir": s.Dir, "Java": java, "Args": JavaArgs(s), "Socket": d.sock(s.ID),
		"Log": ConsoleLog(s.Dir), "FIFO": stdinFIFO(s.Dir),
		"Self": d.Self, "Trash": filepath.Join(d.Trash, s.ID),
		"Restart": map[bool]string{true: "on-failure", false: "no"}[autoRestart(s.Meta)],
	}
	if err := serviceTmpl.Execute(&svc, data); err != nil {
		return err
	}
	if err := socketTmpl.Execute(&sock, data); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(d.UnitDir, d.Unit(s.ID)), svc.Bytes(), 0o640); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(d.UnitDir, d.sock(s.ID)), sock.Bytes(), 0o640); err != nil {
		return err
	}
	if _, err := d.ctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if s.Autostart {
		_, err := d.ctl(ctx, "enable", d.Unit(s.ID))
		return err
	}
	_, err := d.ctl(ctx, "disable", d.Unit(s.ID))
	return err
}

// RemoveUnits apaga y borra las unidades. La carpeta del servidor no se toca.
func (d *Systemd) RemoveUnits(ctx context.Context, id string) {
	d.ctl(ctx, "disable", "--now", d.Unit(id))
	d.ctl(ctx, "stop", d.sock(id))
	os.Remove(filepath.Join(d.UnitDir, d.Unit(id)))
	os.Remove(filepath.Join(d.UnitDir, d.sock(id)))
	d.ctl(ctx, "daemon-reload")
	d.ctl(ctx, "reset-failed", d.Unit(id))
}

func (d *Systemd) Start(ctx context.Context, id string) error {
	d.ctl(ctx, "reset-failed", d.Unit(id))
	_, err := d.ctl(ctx, "start", "--no-block", d.Unit(id))
	return err
}

func (d *Systemd) Stop(ctx context.Context, id string) error {
	_, err := d.ctl(ctx, "stop", "--no-block", d.Unit(id))
	return err
}

// StopWait detiene y espera a que el proceso termine (para tocar archivos que lee al arrancar).
func (d *Systemd) StopWait(ctx context.Context, id string) error {
	_, err := d.ctl(ctx, "stop", d.Unit(id))
	return err
}

func (d *Systemd) Restart(ctx context.Context, id string) error {
	d.ctl(ctx, "reset-failed", d.Unit(id))
	_, err := d.ctl(ctx, "restart", "--no-block", d.Unit(id))
	return err
}

// UnitState es lo que systemd sabe de un servicio.
type UnitState struct {
	Active string // active, activating, deactivating, inactive, failed
	Sub    string
	PID    int
	Since  int64 // ms
	CPUNs  uint64
	MemB   uint64
	Result string
}

// States consulta varias unidades de una vez.
func (d *Systemd) States(ctx context.Context, ids []string) map[string]UnitState {
	out := map[string]UnitState{}
	if len(ids) == 0 {
		return out
	}
	args := []string{"show", "-p", "Id,ActiveState,SubState,MainPID,ActiveEnterTimestamp,CPUUsageNSec,MemoryCurrent,Result", "--timestamp=unix"}
	for _, id := range ids {
		args = append(args, d.Unit(id))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	txt, err := d.ctl(ctx, args...)
	if err != nil && txt == "" {
		return out
	}
	for _, block := range strings.Split(txt, "\n\n") {
		var st UnitState
		var unit string
		for _, l := range strings.Split(block, "\n") {
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				continue
			}
			switch k {
			case "Id":
				unit = v
			case "ActiveState":
				st.Active = v
			case "SubState":
				st.Sub = v
			case "MainPID":
				st.PID, _ = strconv.Atoi(v)
			case "ActiveEnterTimestamp":
				if n, err := strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64); err == nil {
					st.Since = n * 1000
				}
			case "CPUUsageNSec":
				st.CPUNs, _ = strconv.ParseUint(v, 10, 64)
			case "MemoryCurrent":
				st.MemB, _ = strconv.ParseUint(v, 10, 64)
			case "Result":
				st.Result = v
			}
		}
		if id, ok := strings.CutSuffix(strings.TrimPrefix(unit, d.Prefix), ".service"); ok && unit != "" {
			out[id] = st
		}
	}
	return out
}

// Send escribe un comando en la consola del servidor.
func Send(dir, command string) error {
	f, err := os.OpenFile(stdinFIFO(dir), os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("la consola no está disponible: el servidor está apagado")
	}
	defer f.Close()
	_, err = f.WriteString(strings.TrimRight(command, "\r\n") + "\n")
	return err
}
