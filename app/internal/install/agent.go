package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"ultraconsole/internal/config"
	"ultraconsole/internal/nodes"
)

// Modos de instalación del mismo binario.
const (
	ModePanel = "panel"
	ModeAgent = "agent"
)

// AskMode pregunta qué se instala en esta máquina y explica qué hace cada opción.
func AskMode() (string, error) {
	mode := ModePanel
	err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("¿Qué instalo en esta máquina?").Options(
			huh.NewOption("Panel completo", ModePanel),
			huh.NewOption("Agente (máquina remota)", ModeAgent),
		).Value(&mode).DescriptionFunc(func() string {
			if mode == ModeAgent {
				return "Para una VPS más, administrada desde el panel que ya tienes. Sin página web ni cuentas, y sin\n" +
					"abrir puertos: se conecta hacia el panel con una conexión cifrada. Desde el panel podrás crear,\n" +
					"encender y configurar sus servidores y proxies, ver la consola, los archivos y respaldos, y\n" +
					"transferir archivos entre máquinas. Solo toca su propia carpeta de servidores. Necesitas un\n" +
					"código de vinculación: en el panel, Máquinas → Agregar máquina."
			}
			return "El panel web con las cuentas, los permisos y tus servidores. Es la instalación principal: una\n" +
				"sola por grupo de máquinas. Las demás VPS se suman después como agentes."
		}, &mode),
	)).WithTheme(theme()).WithKeyMap(keys()).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return "", errors.New("instalación cancelada")
	}
	return mode, err
}

// AgentAnswers: lo que pide la instalación del agente.
type AgentAnswers struct {
	Panel      string
	Token      string
	ServersDir string
	NoHelper   bool
}

func AskAgent(a AgentAnswers) (AgentAnswers, error) {
	if a.ServersDir == "" {
		a.ServersDir = config.Default().ServersDir
	}
	err := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().Title("Dirección del panel").Description("La misma con la que lo abres en el navegador.").Placeholder("https://panel.midominio.com").Value(&a.Panel).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("escribe la dirección del panel")
				}
				return nil
			}),
			huh.NewInput().Title("Código de vinculación").Description("En el panel: Máquinas → Agregar máquina. Sirve una vez y vence en una hora.").Value(&a.Token).Validate(func(s string) error {
				_, err := nodes.ParseInvite(s)
				return err
			}),
		),
		huh.NewGroup(
			huh.NewInput().Title("Carpeta de los servidores").Description("El agente solo trabaja dentro de esta carpeta.").Value(&a.ServersDir).Validate(func(s string) error {
				if !filepath.IsAbs(strings.TrimSpace(s)) {
					return errors.New("tiene que ser una ruta completa, por ejemplo /srv/ultraconsole")
				}
				return nil
			}),
		),
	).WithTheme(theme()).WithKeyMap(keys()).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return a, errors.New("instalación cancelada")
	}
	a.Panel = strings.TrimSpace(a.Panel)
	a.Token = strings.TrimSpace(a.Token)
	a.ServersDir = filepath.Clean(strings.TrimSpace(a.ServersDir))
	return a, err
}

// AgentInstalled: ya hay un agente en esta máquina.
func AgentInstalled() bool {
	_, err := os.Stat(config.AgentFile)
	return err == nil
}

var agentUnit = template.Must(template.New("agent").Parse(`[Unit]
Description=UltraConsole (agente)
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User={{.User}}
Group={{.User}}
ExecStart={{.Bin}} agent
Restart=always
RestartSec=3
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

func writeAgentUnit(a *config.Agent) error {
	f, err := os.Create("/etc/systemd/system/" + config.AgentUnit)
	if err != nil {
		return err
	}
	defer f.Close()
	return agentUnit.Execute(f, map[string]any{"User": config.SystemUser, "Bin": config.BinPath, "DataDir": a.DataDir, "ServersDir": a.ServersDir})
}

// AgentStateFile: el agente escribe aquí si está conectado al panel (lo lee la instalación y `status`).
func AgentStateFile(dataDir string) string { return filepath.Join(dataDir, "agent.state") }

func ownConfig(path string, gid int) error {
	if err := os.Lchown(path, 0, gid); err != nil {
		return err
	}
	return os.Chmod(path, 0o640)
}

// ApplyAgent instala el agente y lo vincula con el panel.
func ApplyAgent(in AgentAnswers, version string) error {
	d := config.Default()
	ag := &config.Agent{PanelURL: in.Panel, DataDir: d.DataDir, ServersDir: in.ServersDir}
	c := ag.Config()
	var uid, gid int
	steps := []step{
		{"Usuario de sistema " + config.SystemUser, func() (err error) { uid, gid, err = EnsureUser(c.DataDir); return }},
		{"Carpetas", func() error { return PrepareDirs(c, uid, gid) }},
		{"Binario en " + config.BinPath, InstallBinary},
		{"Vínculo con el panel", func() error {
			key, err := nodes.LoadOrCreateKey(config.AgentKeyFile)
			if err != nil {
				return err
			}
			if err := ownConfig(config.AgentKeyFile, gid); err != nil {
				return err
			}
			host, _ := os.Hostname()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := nodes.Join(ctx, in.Panel, in.Token, key, nodes.Info{Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: version})
			if err != nil {
				return err
			}
			ag.NodeID, ag.Name, ag.PanelKey = res.NodeID, res.Name, res.PanelKey
			if err := config.SaveAgent(config.AgentFile, ag); err != nil {
				return err
			}
			return ownConfig(config.AgentFile, gid)
		}},
		{"Servicios del usuario del panel", EnableLinger},
	}
	if !in.NoHelper {
		steps = append(steps, step{"Ayudante root (mover carpetas, detener servidores externos, instalar git)", WriteHelper})
	}
	steps = append(steps,
		step{"Servicio " + config.AgentUnit, func() error {
			os.Remove(AgentStateFile(ag.DataDir))
			if err := writeAgentUnit(ag); err != nil {
				return err
			}
			if err := run("systemctl", "daemon-reload"); err != nil {
				return err
			}
			return run("systemctl", "enable", "--now", config.AgentUnit)
		}},
		step{"Conectado al panel", func() error { return waitAgent(ag, 25*time.Second) }},
	)
	for _, s := range steps {
		fmt.Printf("  %s %s", muted.Render("·"), s.label)
		if err := s.fn(); err != nil {
			fmt.Printf("\r\033[K  %s %s\n", bad, s.label)
			return err
		}
		fmt.Printf("\r\033[K  %s %s\n", ok, s.label)
	}
	fmt.Println()
	fmt.Println("  " + bold.Render("Listo.") + " Esta máquina aparece en el panel como " + lipgloss.NewStyle().Foreground(accent).Render(ag.Name) + ".")
	fmt.Println(muted.Render("  Ya puedes crear o conectar servidores en ella desde el panel."))
	fmt.Println()
	fmt.Println(muted.Render("  Comandos útiles:"))
	fmt.Println(muted.Render("    ultraconsole status                      estado del agente"))
	fmt.Println(muted.Render("    journalctl -u ultraconsole-agent -f      ver el registro"))
	fmt.Println()
	return nil
}

func waitAgent(a *config.Agent, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(AgentStateFile(a.DataDir)); err == nil && strings.HasPrefix(string(b), "connected") {
			return nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	out, _ := exec.Command("journalctl", "-u", config.AgentUnit, "-n", "15", "--no-pager").CombinedOutput()
	return fmt.Errorf("el agente quedó instalado pero todavía no se conecta a %s. Últimas líneas del registro:\n%s", a.PanelURL, out)
}

// UpdateAgent reinstala el binario y la unidad del agente; los servidores siguen encendidos.
func UpdateAgent(withHelper bool) error {
	a, err := config.LoadAgent(config.AgentFile)
	if err != nil {
		return err
	}
	if err := InstallBinary(); err != nil {
		return err
	}
	uid, gid, err := EnsureUser(a.DataDir)
	if err != nil {
		return err
	}
	if err := PrepareDirs(a.Config(), uid, gid); err != nil {
		return err
	}
	if err := writeAgentUnit(a); err != nil {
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
	run("systemctl", "enable", config.AgentUnit)
	return run("systemctl", "restart", config.AgentUnit)
}

// UninstallAgent quita el agente. Con purge borra también su clave, configuración y datos (no los servidores).
func UninstallAgent(purge bool) error {
	RemoveHelper()
	run("systemctl", "disable", "--now", config.AgentUnit)
	os.Remove("/etc/systemd/system/" + config.AgentUnit)
	run("systemctl", "daemon-reload")
	os.Remove(config.BinPath)
	if !purge {
		return nil
	}
	if a, err := config.LoadAgent(config.AgentFile); err == nil {
		os.RemoveAll(a.DataDir)
	}
	os.RemoveAll(config.Dir)
	run("loginctl", "disable-linger", config.SystemUser)
	run("userdel", config.SystemUser)
	return nil
}
