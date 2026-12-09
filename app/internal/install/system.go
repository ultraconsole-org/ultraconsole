package install

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/template"
	"time"

	"ultraconsole/internal/config"
)

// Preflight comprueba que la máquina sirva antes de preguntar nada.
func Preflight() error {
	if runtime.GOOS != "linux" {
		return errors.New("UltraConsole se instala en Linux")
	}
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole install")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("hace falta systemd para mantener el panel y los servidores encendidos")
	}
	return nil
}

func Installed() bool {
	_, err := os.Stat(config.File)
	return err == nil
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// LocalIP es la IP con la que esta máquina sale a la red; sirve para sugerir la URL del panel.
func LocalIP() string {
	c, err := net.Dial("udp", "1.1.1.1:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func PortFree(port int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// EnsureUser crea la cuenta de sistema sin login que corre el panel y los servidores.
func EnsureUser(home string) (uid, gid int, err error) {
	if _, err := user.Lookup(config.SystemUser); err != nil {
		if err := run("useradd", "--system", "--home-dir", home, "--no-create-home", "--shell", "/usr/sbin/nologin", config.SystemUser); err != nil {
			return 0, 0, err
		}
	}
	u, err := user.Lookup(config.SystemUser)
	if err != nil {
		return 0, 0, err
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

func chownTree(root string, uid, gid int) error {
	return filepath.Walk(root, func(p string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

// PrepareDirs crea las carpetas con dueño el usuario del panel. /etc/ultraconsole queda de root, legible por el panel.
func PrepareDirs(c *config.Config, uid, gid int) error {
	for _, d := range []string{c.DataDir, c.ServersDir, c.JavaDir(), c.BackupDir(), c.UploadDir(), c.BuildDir()} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	if err := chownTree(c.DataDir, uid, gid); err != nil {
		return err
	}
	if err := os.Lchown(c.ServersDir, uid, gid); err != nil {
		return err
	}
	if err := os.MkdirAll(config.Dir, 0o750); err != nil {
		return err
	}
	return os.Lchown(config.Dir, 0, gid)
}

func FixConfigPerms(gid int) error {
	for _, f := range []string{config.File, config.SecretFile} {
		if err := os.Lchown(f, 0, gid); err != nil {
			return err
		}
		if err := os.Chmod(f, 0o640); err != nil {
			return err
		}
	}
	return nil
}

// InstallBinary copia este ejecutable a /usr/local/bin, salvo que ya se esté corriendo desde ahí.
func InstallBinary() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, _ = filepath.EvalSymlinks(self)
	if self == config.BinPath {
		return nil
	}
	src, err := os.Open(self)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := config.BinPath + ".new"
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	dst.Close()
	if err := os.Rename(tmp, config.BinPath); err != nil {
		return err
	}
	installArchBinaries(filepath.Dir(self))
	return nil
}

// installArchBinaries copia los binarios de otras arquitecturas que vengan junto al instalador
// (ultraconsole-linux-amd64, ultraconsole-linux-arm64) a config.ArchDir.
func installArchBinaries(dir string) {
	for _, arch := range []string{"amd64", "arm64"} {
		name := "ultraconsole-linux-" + arch
		src, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		os.MkdirAll(config.ArchDir, 0o755)
		tmp := filepath.Join(config.ArchDir, name+".new")
		dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err == nil {
			_, err = io.Copy(dst, src)
			if cerr := dst.Close(); err == nil {
				err = cerr
			}
			if err == nil {
				os.Rename(tmp, filepath.Join(config.ArchDir, name))
			} else {
				os.Remove(tmp)
			}
		}
		src.Close()
	}
}

var unitTmpl = template.Must(template.New("unit").Parse(`[Unit]
Description=UltraConsole
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User={{.User}}
Group={{.User}}
ExecStart={{.Bin}} serve
Restart=always
RestartSec=3
{{- if .LowPorts}}
AmbientCapabilities=CAP_NET_BIND_SERVICE
{{- end}}
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
ReadWritePaths={{.DataDir}} {{.ServersDir}}
LimitNOFILE=65535
UMask=0027

[Install]
WantedBy=multi-user.target
`))

func WriteUnit(c *config.Config) error {
	low := c.HTTPS == config.HTTPSAuto
	if _, p, err := net.SplitHostPort(c.Listen); err == nil {
		if n, _ := strconv.Atoi(p); n < 1024 {
			low = true
		}
	}
	f, err := os.Create("/etc/systemd/system/" + config.Unit)
	if err != nil {
		return err
	}
	defer f.Close()
	return unitTmpl.Execute(f, map[string]any{"User": config.SystemUser, "Bin": config.BinPath, "LowPorts": low, "DataDir": c.DataDir, "ServersDir": c.ServersDir})
}

// EnableLinger deja que el usuario del panel tenga sus propios servicios (los servidores de Minecraft)
// que siguen vivos aunque el panel se reinicie o se actualice.
func EnableLinger() error { return run("loginctl", "enable-linger", config.SystemUser) }

func StartService() error {
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	return run("systemctl", "enable", "--now", config.Unit)
}

// WaitHealthy espera a que el panel responda en su puerto.
func WaitHealthy(c *config.Config, timeout time.Duration) error {
	_, port, _ := net.SplitHostPort(c.Listen)
	if c.HTTPS == config.HTTPSAuto {
		port = "80"
	}
	url := "http://127.0.0.1:" + port + "/api/health"
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r, err := http.Get(url)
		if err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	out, _ := exec.Command("journalctl", "-u", config.Unit, "-n", "15", "--no-pager").CombinedOutput()
	return fmt.Errorf("el panel no respondió en %s. Últimas líneas del registro:\n%s", url, out)
}

// UFWActive dice si el firewall ufw está encendido; si lo está, hay que abrir el puerto del panel.
func UFWActive() bool {
	out, err := exec.Command("ufw", "status").Output()
	return err == nil && strings.Contains(string(out), "Status: active")
}

func UFWAllow(ports ...string) error {
	for _, p := range ports {
		if err := run("ufw", "allow", p+"/tcp"); err != nil {
			return err
		}
	}
	return nil
}

// Uninstall quita el servicio y el binario. Con purge borra también la configuración, la base y el usuario,
// pero nunca la carpeta de servidores: los mundos se quedan.
func Uninstall(purge bool) error {
	RemoveHelper()
	run("systemctl", "disable", "--now", config.Unit)
	os.Remove("/etc/systemd/system/" + config.Unit)
	run("systemctl", "daemon-reload")
	os.Remove(config.BinPath)
	os.RemoveAll(config.ArchDir)
	if !purge {
		return nil
	}
	c, err := config.Load(config.File)
	if err == nil {
		os.RemoveAll(c.DataDir)
	}
	os.RemoveAll(config.Dir)
	run("loginctl", "disable-linger", config.SystemUser)
	run("userdel", config.SystemUser)
	return nil
}

const (
	HelperSocketUnit  = "ultraconsole-helper.socket"
	HelperServiceUnit = "ultraconsole-helper.service"
)

var helperSocket = `[Unit]
Description=Ayudante de UltraConsole (entrada)

[Socket]
ListenStream=/run/ultraconsole/helper.sock
SocketUser=root
SocketGroup={{.User}}
SocketMode=0660
DirectoryMode=0755

[Install]
WantedBy=sockets.target
`

var helperService = `[Unit]
Description=Ayudante de UltraConsole
Documentation=https://github.com/ultraconsole
Requires=ultraconsole-helper.socket
After=ultraconsole-helper.socket

[Service]
Type=simple
ExecStart={{.Bin}} helper
`

// WriteHelper instala el ayudante root: systemd lo arranca solo cuando el panel abre su socket,
// y se cierra solo a los dos minutos sin trabajo.
func WriteHelper() error {
	for name, text := range map[string]string{HelperSocketUnit: helperSocket, HelperServiceUnit: helperService} {
		t := template.Must(template.New(name).Parse(text))
		f, err := os.Create("/etc/systemd/system/" + name)
		if err != nil {
			return err
		}
		err = t.Execute(f, map[string]any{"User": config.SystemUser, "Bin": config.BinPath})
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	return run("systemctl", "enable", "--now", HelperSocketUnit)
}

func RemoveHelper() {
	run("systemctl", "disable", "--now", HelperSocketUnit)
	run("systemctl", "stop", HelperServiceUnit)
	os.Remove("/etc/systemd/system/" + HelperSocketUnit)
	os.Remove("/etc/systemd/system/" + HelperServiceUnit)
	run("systemctl", "daemon-reload")
}

func HelperInstalled() bool {
	_, err := os.Stat("/etc/systemd/system/" + HelperSocketUnit)
	return err == nil
}

// Update reescribe las unidades con lo que trae este binario y reinicia el panel. Los servidores siguen encendidos.
func Update(withHelper bool) error {
	c, err := config.Load(config.File)
	if err != nil {
		return err
	}
	if err := InstallBinary(); err != nil {
		return err
	}
	uid, gid, err := EnsureUser(c.DataDir)
	if err != nil {
		return err
	}
	if err := PrepareDirs(c, uid, gid); err != nil {
		return err
	}
	if err := WriteUnit(c); err != nil {
		return err
	}
	if withHelper {
		if err := WriteHelper(); err != nil {
			return err
		}
	} else {
		RemoveHelper()
	}
	EnableLinger()
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	// Por si una versión anterior no lo dejó activado: el panel tiene que volver solo tras reiniciar la VPS.
	run("systemctl", "enable", config.Unit)
	return run("systemctl", "restart", config.Unit)
}
