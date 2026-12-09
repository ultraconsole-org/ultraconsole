// Package install prepara la máquina: pregunta lo mínimo por consola y deja el panel corriendo.
package install

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"ultraconsole/internal/auth"
	"ultraconsole/internal/config"
	"ultraconsole/internal/store"
)

// Answers es todo lo que se decide en la terminal. El resto se configura después desde el panel.
type Answers struct {
	Name, Email, Password string
	HTTPS                 string
	Domain                string
	Port                  int
	ServersDir            string
	OpenFirewall          bool
	NoHelper              bool
	AutoUpdate            bool
}

var (
	accent = lipgloss.Color("#3987E5")
	muted  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	ok     = lipgloss.NewStyle().Foreground(lipgloss.Color("#3FB950")).Render("✓")
	bad    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F85149")).Render("✗")
	title  = lipgloss.NewStyle().Bold(true).Foreground(accent)
	bold   = lipgloss.NewStyle().Bold(true)
)

func theme() *huh.Theme {
	t := huh.ThemeBase16()
	t.Focused.Title = t.Focused.Title.Foreground(accent).Bold(true)
	t.Focused.SelectSelector = t.Focused.SelectSelector.Foreground(accent)
	t.Focused.SelectedOption = t.Focused.SelectedOption.Foreground(accent)
	t.Focused.FocusedButton = t.Focused.FocusedButton.Background(accent)
	return t
}

// keys traduce la ayuda de teclas que muestra la consola.
func keys() *huh.KeyMap {
	k := huh.NewDefaultKeyMap()
	k.Quit.SetHelp("ctrl+c", "salir")
	k.Input.Prev.SetHelp("shift+tab", "atrás")
	k.Input.Next.SetHelp("enter", "siguiente")
	k.Input.Submit.SetHelp("enter", "continuar")
	k.Select.Prev.SetHelp("shift+tab", "atrás")
	k.Select.Up.SetHelp("↑", "subir")
	k.Select.Down.SetHelp("↓", "bajar")
	k.Select.Next.SetHelp("enter", "elegir")
	k.Select.Submit.SetHelp("enter", "elegir")
	k.Select.Filter.SetEnabled(false)
	k.Confirm.Prev.SetHelp("shift+tab", "atrás")
	k.Confirm.Toggle.SetHelp("←/→", "cambiar")
	k.Confirm.Next.SetHelp("enter", "aceptar")
	k.Confirm.Submit.SetHelp("enter", "aceptar")
	return k
}

func Banner() {
	fmt.Println()
	fmt.Println("  " + title.Render("UltraConsole") + muted.Render("  ·  instalación"))
	fmt.Println(muted.Render("  Panel para tus servidores de Minecraft. Lo demás se configura desde el navegador."))
	fmt.Println()
}

func validPort(s string) error {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return errors.New("un número entre 1 y 65535")
	}
	if !PortFree(n) {
		return fmt.Errorf("el puerto %d ya está en uso", n)
	}
	return nil
}

func validDomain(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return errors.New("escribe el dominio, por ejemplo panel.midominio.com")
	}
	if strings.Contains(s, "://") || strings.ContainsAny(s, "/ ") || !strings.Contains(s, ".") {
		return errors.New("solo el dominio, sin http:// ni rutas")
	}
	return nil
}

// domainReachesHere comprueba lo mismo que Let's Encrypt antes de dar el certificado: que el dominio
// llegue a esta máquina por el puerto 80. Levanta un servidor temporal con un código aleatorio y lo pide por el dominio.
func domainReachesHere(domain string) error {
	if err := validDomain(domain); err != nil {
		return err
	}
	domain = strings.TrimSpace(domain)
	if !PortFree(80) || !PortFree(443) {
		return errors.New("los puertos 80 y 443 están ocupados por otro programa; si ya tienes un servidor web, usa la opción de proxy")
	}
	ips, err := net.LookupIP(domain)
	if err != nil || len(ips) == 0 {
		return errors.New("ese dominio no existe o aún no apunta a ninguna IP. Crea un registro A hacia la IP pública de esta máquina")
	}
	code := auth.Token()
	l, err := net.Listen("tcp", ":80")
	if err != nil {
		return fmt.Errorf("no se pudo abrir el puerto 80: %v", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, code) })}
	go srv.Serve(l)
	defer srv.Close()
	client := &http.Client{Timeout: 6 * time.Second}
	r, err := client.Get("http://" + domain + "/.well-known/ultraconsole-check")
	if err == nil {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 256))
		r.Body.Close()
		if string(b) == code {
			return nil
		}
	}
	return fmt.Errorf("%s apunta a %s, pero desde ahí no se llega a esta máquina por el puerto 80. Revisa el DNS y el firewall, o elige otra opción", domain, ips[0])
}

// Ask hace las preguntas en la terminal.
func Ask() (Answers, error) {
	a := Answers{HTTPS: config.HTTPSNone, ServersDir: config.Default().ServersDir, AutoUpdate: true}
	var repeat, port = "", "8800"
	if !PortFree(8800) {
		port = ""
	}
	ufw := UFWActive()
	a.OpenFirewall = ufw

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewNote().Title("Tu cuenta").Description("Eres el propietario del panel: tienes todos los permisos y eres quien invita a los demás."),
			huh.NewInput().Title("Nombre").Value(&a.Name).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("escribe tu nombre")
				}
				return nil
			}),
			huh.NewInput().Title("Email").Description("Con él inicias sesión.").Value(&a.Email).Validate(func(s string) error {
				_, err := auth.NormalizeEmail(s)
				return err
			}),
			huh.NewInput().Title("Contraseña").Description(fmt.Sprintf("Al menos %d caracteres.", auth.MinPassword)).EchoMode(huh.EchoModePassword).Value(&a.Password).Validate(func(s string) error {
				return auth.ValidatePassword(s, a.Email)
			}),
			huh.NewInput().Title("Repítela").EchoMode(huh.EchoModePassword).Value(&repeat).Validate(func(s string) error {
				if s != a.Password {
					return errors.New("no coinciden")
				}
				return nil
			}),
		),
		huh.NewGroup(
			huh.NewSelect[string]().Title("¿Cómo vas a entrar al panel?").Options(
				huh.NewOption("Con la IP y un puerto, sin HTTPS (red local o pruebas)", config.HTTPSNone),
				huh.NewOption("Detrás de mi proxy: Caddy, Nginx o Cloudflare ponen el HTTPS", config.HTTPSProxy),
				huh.NewOption("Con mi dominio y certificado automático de Let's Encrypt", config.HTTPSAuto),
			).Value(&a.HTTPS),
		),
		huh.NewGroup(
			huh.NewInput().Title("Dominio").Description("Debe apuntar a esta máquina. Los puertos 80 y 443 tienen que estar libres y abiertos.").Placeholder("panel.midominio.com").Value(&a.Domain).Validate(domainReachesHere),
		).WithHideFunc(func() bool { return a.HTTPS != config.HTTPSAuto }),
		huh.NewGroup(
			huh.NewInput().Title("Dominio del proxy").Description("Opcional. Se usa para armar los enlaces de invitación.").Placeholder("panel.midominio.com").Value(&a.Domain).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return nil
				}
				return validDomain(s)
			}),
			huh.NewInput().Title("Puerto local").Description("El proxy reenvía a 127.0.0.1 en este puerto.").Value(&port).Validate(validPort),
		).WithHideFunc(func() bool { return a.HTTPS != config.HTTPSProxy }),
		huh.NewGroup(
			huh.NewInput().Title("Puerto del panel").Value(&port).Validate(validPort),
		).WithHideFunc(func() bool { return a.HTTPS != config.HTTPSNone }),
		huh.NewGroup(
			huh.NewInput().Title("Carpeta de los servidores").Description("Aquí se crean los mundos, plugins y archivos de cada servidor.").Value(&a.ServersDir).Validate(func(s string) error {
				if !filepath.IsAbs(strings.TrimSpace(s)) {
					return errors.New("tiene que ser una ruta completa, por ejemplo /srv/ultraconsole")
				}
				return nil
			}),
		),
		huh.NewGroup(
			huh.NewConfirm().Title("¿Actualizar el panel automáticamente?").
				Description("Cada 6 horas el panel revisa si hay una versión estable nueva en GitHub. Antes de instalarla verifica\n"+
					"su firma digital y su SHA-256, y respalda el binario, la configuración y la base de datos. Si el panel\n"+
					"no arranca con la versión nueva, vuelve solo a la anterior. Los servidores de Minecraft no se reinician.\n"+
					"Las versiones que traen cambios incompatibles nunca se instalan solas. Se puede cambiar en Ajustes del panel.").
				Affirmative("Sí, automáticamente").Negative("No, solo avisarme").Value(&a.AutoUpdate),
		),
		huh.NewGroup(
			huh.NewConfirm().Title("El firewall (ufw) está activo. ¿Abro los puertos del panel?").Affirmative("Sí").Negative("No").Value(&a.OpenFirewall),
		).WithHideFunc(func() bool { return !ufw || a.HTTPS == config.HTTPSProxy }),
	).WithTheme(theme()).WithKeyMap(keys())
	if err := form.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return a, errors.New("instalación cancelada")
		}
		return a, err
	}
	a.Port, _ = strconv.Atoi(strings.TrimSpace(port))
	a.Email, _ = auth.NormalizeEmail(a.Email)
	a.Domain = strings.TrimSpace(a.Domain)
	a.ServersDir = filepath.Clean(strings.TrimSpace(a.ServersDir))
	if !ufw {
		a.OpenFirewall = false
	}
	return a, nil
}

// ToConfig traduce las respuestas a la configuración que se guarda.
func (a Answers) ToConfig() *config.Config {
	c := config.Default()
	c.HTTPS = a.HTTPS
	c.Domain = a.Domain
	c.ServersDir = a.ServersDir
	c.NoAutoUpdate = !a.AutoUpdate
	switch a.HTTPS {
	case config.HTTPSAuto:
		c.Listen = "0.0.0.0:443"
		c.PublicURL = "https://" + a.Domain
	case config.HTTPSProxy:
		c.Listen = fmt.Sprintf("127.0.0.1:%d", a.Port)
		if a.Domain != "" {
			c.PublicURL = "https://" + a.Domain
		} else {
			c.PublicURL = fmt.Sprintf("http://%s:%d", LocalIP(), a.Port)
		}
	default:
		c.Listen = fmt.Sprintf("0.0.0.0:%d", a.Port)
		c.PublicURL = fmt.Sprintf("http://%s:%d", LocalIP(), a.Port)
	}
	return &c
}

func (a Answers) Validate() error {
	if _, err := auth.NormalizeEmail(a.Email); err != nil {
		return fmt.Errorf("email: %w", err)
	}
	if strings.TrimSpace(a.Name) == "" {
		return errors.New("falta el nombre")
	}
	if err := auth.ValidatePassword(a.Password, a.Email); err != nil {
		return fmt.Errorf("contraseña: %w", err)
	}
	switch a.HTTPS {
	case config.HTTPSAuto:
		if err := domainReachesHere(a.Domain); err != nil {
			return err
		}
	case config.HTTPSNone, config.HTTPSProxy:
		if err := validPort(strconv.Itoa(a.Port)); err != nil {
			return fmt.Errorf("puerto: %w", err)
		}
	default:
		return fmt.Errorf("https debe ser none, proxy o auto")
	}
	if !filepath.IsAbs(a.ServersDir) {
		return errors.New("la carpeta de servidores tiene que ser una ruta completa")
	}
	return nil
}

func listenText(c *config.Config) string {
	if c.HTTPS == config.HTTPSAuto {
		return "puertos 80 y 443"
	}
	host, port, _ := net.SplitHostPort(c.Listen)
	if host == "127.0.0.1" {
		return "puerto " + port + ", solo desde esta máquina"
	}
	return "puerto " + port + ", desde la red"
}

func Summary(a Answers) {
	c := a.ToConfig()
	https := map[string]string{config.HTTPSNone: "Sin HTTPS", config.HTTPSProxy: "Detrás de un proxy", config.HTTPSAuto: "Let's Encrypt"}[a.HTTPS]
	rows := [][2]string{
		{"Propietario", fmt.Sprintf("%s · %s", a.Name, a.Email)},
		{"Acceso", https},
		{"Escucha en", listenText(c)},
		{"URL", c.PublicURL},
		{"Servidores", c.ServersDir},
		{"Datos", c.DataDir},
	}
	if a.OpenFirewall {
		rows = append(rows, [2]string{"Firewall", "abrir puertos en ufw"})
	}
	if a.AutoUpdate {
		rows = append(rows, [2]string{"Versiones", "se instalan solas, verificadas"})
	} else {
		rows = append(rows, [2]string{"Versiones", "solo aviso"})
	}
	fmt.Println()
	for _, r := range rows {
		fmt.Printf("  %s %s\n", muted.Render(fmt.Sprintf("%-12s", r[0])), r[1])
	}
	fmt.Println()
}

func ConfirmApply() (bool, error) {
	yes := true
	err := huh.NewConfirm().Title("¿Instalar con estos datos?").Affirmative("Instalar").Negative("Cancelar").Value(&yes).WithTheme(theme()).WithKeyMap(keys()).Run()
	return yes, err
}

type step struct {
	label string
	fn    func() error
}

// Apply deja todo listo. Si un paso falla se detiene y dice cuál; los pasos son seguros de repetir.
func Apply(a Answers) error {
	c := a.ToConfig()
	var uid, gid int
	steps := []step{
		{"Usuario de sistema " + config.SystemUser, func() (err error) { uid, gid, err = EnsureUser(c.DataDir); return }},
		{"Carpetas", func() error { return PrepareDirs(c, uid, gid) }},
		{"Binario en " + config.BinPath, InstallBinary},
		{"Configuración en " + config.File, func() error {
			if err := config.Save(config.File, c); err != nil {
				return err
			}
			if _, err := config.EnsureSecret(config.SecretFile); err != nil {
				return err
			}
			return FixConfigPerms(gid)
		}},
		{"Base de datos y tu cuenta", func() error {
			s, err := store.Open(c.DBPath())
			if err != nil {
				return err
			}
			defer s.Close()
			if err := auth.CreateOwner(s, a.Email, a.Name, a.Password); err != nil {
				return err
			}
			s.Close()
			if err := chownTree(c.DataDir, uid, gid); err != nil {
				return err
			}
			// Tiene los hashes de contraseñas y las sesiones: solo la lee el panel.
			return os.Chmod(c.DBPath(), 0o600)
		}},
		{"Servicios del usuario del panel", EnableLinger},
	}
	if !a.NoHelper {
		steps = append(steps, step{"Ayudante root (mover carpetas, detener servidores externos, instalar git)", WriteHelper})
	}
	steps = append(steps, []step{
		{"Servicio " + config.Unit, func() error {
			if err := WriteUnit(c); err != nil {
				return err
			}
			return StartService()
		}},
	}...)
	if a.OpenFirewall {
		ports := []string{}
		if a.HTTPS == config.HTTPSAuto {
			ports = append(ports, "80", "443")
		} else if a.HTTPS == config.HTTPSNone {
			ports = append(ports, strconv.Itoa(a.Port))
		}
		if len(ports) > 0 {
			steps = append(steps, step{"Firewall: puertos " + strings.Join(ports, ", "), func() error { return UFWAllow(ports...) }})
		}
	}
	steps = append(steps, step{"El panel responde", func() error { return WaitHealthy(c, 20*time.Second) }})

	for _, s := range steps {
		fmt.Printf("  %s %s", muted.Render("·"), s.label)
		if err := s.fn(); err != nil {
			fmt.Printf("\r\033[K  %s %s\n", bad, s.label)
			return err
		}
		fmt.Printf("\r\033[K  %s %s\n", ok, s.label)
	}

	fmt.Println()
	fmt.Println("  " + bold.Render("Listo. Abre el panel:") + " " + lipgloss.NewStyle().Foreground(accent).Underline(true).Render(c.PublicURL))
	fmt.Println(muted.Render("  Inicia sesión con " + a.Email + "."))
	if a.HTTPS == config.HTTPSProxy {
		_, port, _ := net.SplitHostPort(c.Listen)
		fmt.Println(muted.Render("  Configura tu proxy para que reenvíe a http://127.0.0.1:" + port + "."))
	}
	fmt.Println()
	fmt.Println(muted.Render("  Comandos útiles:"))
	fmt.Println(muted.Render("    ultraconsole status                 estado del panel"))
	fmt.Println(muted.Render("    ultraconsole reset-password EMAIL   cambiar una contraseña desde aquí"))
	fmt.Println(muted.Render("    journalctl -u ultraconsole -f       ver el registro"))
	fmt.Println()
	return nil
}

func Fail(err error) {
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  "+bad+" "+err.Error())
	fmt.Fprintln(os.Stderr)
}
