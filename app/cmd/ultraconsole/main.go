// UltraConsole: un solo binario que instala, sirve el panel y administra los servidores.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"ultraconsole/internal/account"
	"ultraconsole/internal/auth"
	"ultraconsole/internal/config"
	"ultraconsole/internal/helper"
	"ultraconsole/internal/install"
	"ultraconsole/internal/mc"
	"ultraconsole/internal/nodes"
	"ultraconsole/internal/servers"
	"ultraconsole/internal/store"
	"ultraconsole/internal/updater"
	"ultraconsole/internal/web"
)

// Se fijan al compilar: -ldflags "-X main.version=1.0.0 -X main.build=42 -X main.commit=… -X main.date=…".
var (
	version = "dev"
	build   = "0"
	commit  = ""
	date    = ""
)

const usage = `UltraConsole %s

Uso:
  ultraconsole install            instala el panel completo o un agente (pregunta cuál)
  ultraconsole install --agent --panel URL --token CÓDIGO
                                  instala un agente sin preguntas: suma esta máquina a un panel
  ultraconsole status             estado del panel o del agente
  ultraconsole add-machine NOMBRE [--panel URL]
                                  genera un código para sumar otra máquina con el agente (en el panel)
  ultraconsole reset-password EMAIL
                                  cambia la contraseña de una cuenta y cierra sus sesiones
  ultraconsole uninstall [--purge] quita el panel; --purge borra también su configuración y base de datos.
                                  La carpeta de los servidores nunca se borra.
  ultraconsole verify-update CARPETA
                                  verifica una versión descargada por el panel (el panel muestra el comando)
  ultraconsole rollback [--list] [--to RESPALDO]
                                  vuelve a la versión anterior: binario, configuración y base de datos
  ultraconsole update [--no-helper]
                                  instala este binario y reescribe los servicios; los servidores siguen encendidos
  ultraconsole serve              arranca el panel (lo usa systemd)
  ultraconsole agent              arranca el agente (lo usa systemd)
  ultraconsole helper             ayudante root (lo arranca systemd cuando el panel lo necesita)
  ultraconsole version
`

func main() {
	updater.SetCurrent(version, build, commit, date)
	if len(os.Args) < 2 {
		fmt.Printf(usage, version)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "install":
		err = cmdInstall(os.Args[2:])
	case "serve":
		err = cmdServe(os.Args[2:])
	case "agent":
		err = cmdAgent()
	case "add-machine":
		err = cmdAddMachine(os.Args[2:])
	case "status":
		err = cmdStatus()
	case "uninstall":
		err = cmdUninstall(os.Args[2:])
	case "helper":
		err = cmdHelper()
	case "update":
		err = cmdUpdate(os.Args[2:])
	case "reset-password":
		err = cmdResetPassword(os.Args[2:])
	case "apply-staged":
		// Lo corre el servicio de cada servidor antes de arrancar: aplica los cambios de plugins en espera.
		if len(os.Args) < 4 {
			os.Exit(2)
		}
		if e := servers.ApplyStaged(os.Args[2], os.Args[3]); e != nil {
			fmt.Fprintln(os.Stderr, "[UltraConsole] plugins en espera:", e)
		}
	case "version", "--version", "-v":
		if len(os.Args) > 2 && os.Args[2] == "--json" {
			json.NewEncoder(os.Stdout).Encode(updater.Current)
		} else {
			fmt.Println(updater.Current)
		}
	case "verify-update":
		err = cmdVerifyUpdate(os.Args[2:])
	case "rollback":
		err = cmdRollback(os.Args[2:])
	case "sign-manifest":
		// Lo usa GitHub Actions al publicar: firma manifest.json con la clave de UC_SIGNING_KEY.
		err = cmdSignManifest(os.Args[2:])
	case "help", "--help", "-h":
		fmt.Printf(usage, version)
	default:
		fmt.Printf(usage, version)
		os.Exit(2)
	}
	if err != nil {
		install.Fail(err)
		os.Exit(1)
	}
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	var a install.Answers
	fs.StringVar(&a.Email, "email", "", "email del propietario (instalación sin preguntas)")
	fs.StringVar(&a.Name, "name", "", "nombre del propietario")
	pwStdin := fs.Bool("password-stdin", false, "leer la contraseña de la entrada estándar")
	fs.StringVar(&a.HTTPS, "https", config.HTTPSNone, "none, proxy o auto")
	fs.StringVar(&a.Domain, "domain", "", "dominio (obligatorio con --https auto)")
	fs.IntVar(&a.Port, "port", 8800, "puerto del panel (none y proxy)")
	fs.StringVar(&a.ServersDir, "servers-dir", config.Default().ServersDir, "carpeta de los servidores")
	fs.BoolVar(&a.OpenFirewall, "open-firewall", false, "abrir los puertos en ufw si está activo")
	fs.BoolVar(&a.NoHelper, "no-helper", false, "no instalar el ayudante root (conectar servidores de otras carpetas y BuildTools sin git quedan desactivados)")
	noAuto := fs.Bool("no-auto-update", false, "no descargar solas las versiones nuevas (solo avisar)")
	yes := fs.Bool("yes", false, "no pedir confirmación")
	agent := fs.Bool("agent", false, "instalar el agente en vez del panel")
	var ag install.AgentAnswers
	fs.StringVar(&ag.Panel, "panel", "", "dirección del panel (agente)")
	fs.StringVar(&ag.Token, "token", "", "código de vinculación (agente)")
	fs.Parse(args)
	a.AutoUpdate = !*noAuto

	if err := install.Preflight(); err != nil {
		return err
	}
	if install.Installed() || install.AgentInstalled() {
		// Ya hay una instalación: esto es una actualización.
		return cmdUpgradeInstall(*yes)
	}
	install.Banner()

	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	mode := install.ModePanel
	switch {
	case *agent || ag.Token != "":
		mode = install.ModeAgent
	case a.Email == "" && interactive:
		var err error
		if mode, err = install.AskMode(); err != nil {
			return err
		}
	}
	if mode == install.ModeAgent {
		ag.ServersDir, ag.NoHelper = a.ServersDir, a.NoHelper
		if ag.Panel == "" || ag.Token == "" {
			if !interactive {
				return errors.New("sin terminal interactiva: usa --agent --panel URL --token CÓDIGO")
			}
			var err error
			if ag, err = install.AskAgent(ag); err != nil {
				return err
			}
		}
		return install.ApplyAgent(ag, version)
	}

	if a.Email != "" {
		// Sin preguntas: para scripts y automatización.
		if *pwStdin {
			b, err := io.ReadAll(bufio.NewReader(os.Stdin))
			if err != nil {
				return err
			}
			a.Password = strings.TrimRight(string(b), "\r\n")
		}
		a.Email, _ = auth.NormalizeEmail(a.Email)
		if err := a.Validate(); err != nil {
			return err
		}
	} else {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("sin terminal interactiva: usa --email, --name y --password-stdin")
		}
		var err error
		if a, err = install.Ask(); err != nil {
			return err
		}
	}

	install.Summary(a)
	if !*yes && term.IsTerminal(int(os.Stdin.Fd())) {
		ok, err := install.ConfirmApply()
		if err != nil || !ok {
			return errors.New("instalación cancelada: no se cambió nada")
		}
	}
	return install.Apply(a)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", config.File, "archivo de configuración")
	fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return fmt.Errorf("abrir la base de datos: %w", err)
	}
	defer st.Close()

	key, err := config.EnsureSecret(config.SecretFile)
	if err != nil {
		return fmt.Errorf("leer la clave de cifrado: %w", err)
	}
	sealer, err := auth.NewSealer(key)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	accounts := account.NewService(st, sealer, "UltraConsole")
	accounts.StartCleanup(ctx)
	mc.UserAgent = "UltraConsole/" + version + " (panel autoalojado de Minecraft)"
	mc.CacheDir = filepath.Join(cfg.DataDir, "cache", "descargas")
	srv := servers.New(cfg, st, log)
	srv.Recover(ctx)
	hub, err := nodes.NewHub(st.DB, key, log, version)
	if err != nil {
		return err
	}
	hub.Audit = st.Audit
	upd := &updater.Service{
		DataDir: cfg.DataDir,
		Log:     log,
		UA:      mc.UserAgent,
		Auto: func(ctx context.Context) bool {
			if v, ok := srv.Reg.Setting(ctx, "auto_update"); ok && v != "" {
				return v == "on"
			}
			return !cfg.NoAutoUpdate
		},
		// Los avisos son por servidor: el de una versión nueva se anota en cada uno, con la misma clave.
		Notify: func(ctx context.Context, title, body, key string) {
			list, err := srv.Reg.List(ctx)
			if err != nil {
				return
			}
			for _, s := range list {
				srv.Notify(ctx, s.ID, "info", title, body, "/panel", key)
			}
		},
	}
	go upd.Loop(ctx)
	return (&web.Server{Cfg: cfg, Store: st, Accounts: accounts, Servers: srv, Hub: hub, Version: version, Log: log, Updater: upd}).Run(ctx)
}

// cmdAddMachine genera un código de vinculación desde la terminal del panel (lo mismo que Máquinas → Agregar).
func cmdAddMachine(args []string) error {
	fs := flag.NewFlagSet("add-machine", flag.ExitOnError)
	panel := fs.String("panel", "", "dirección del panel vista desde la otra máquina (por defecto, la URL pública)")
	// El nombre puede ir antes o después de las opciones.
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	fs.Parse(args)
	if name == "" && fs.NArg() == 1 {
		name = fs.Arg(0)
	}
	if name == "" || fs.NArg() > 1 || (fs.NArg() == 1 && name != fs.Arg(0)) {
		return errors.New("uso: ultraconsole add-machine NOMBRE [--panel URL]")
	}
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole add-machine " + name)
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	secret, err := config.EnsureSecret(config.SecretFile)
	if err != nil {
		return fmt.Errorf("leer la clave de cifrado: %w", err)
	}
	hub, err := nodes.NewHub(st.DB, secret, slog.New(slog.NewTextHandler(io.Discard, nil)), version)
	if err != nil {
		return err
	}
	hub.Audit = st.Audit
	tok, _, err := hub.CreateInvite(context.Background(), name, "terminal")
	if err != nil {
		return err
	}
	url := strings.TrimRight(*panel, "/")
	if url == "" {
		url = strings.TrimRight(cfg.PublicURL, "/")
	}
	fmt.Println()
	fmt.Println("  Código (sirve una vez, vence en una hora):")
	fmt.Println("    " + tok)
	fmt.Println()
	fmt.Println("  En la otra máquina, como root:")
	fmt.Printf("    curl -fsSL \"%s/api/nodes/binary?t=%s\" -o ultraconsole && chmod +x ultraconsole && sudo ./ultraconsole install --agent --panel %s --token %s\n", url, tok, url, tok)
	fmt.Println()
	return nil
}

// cmdAgent corre el agente: administra los servidores de esta máquina y atiende al panel por el túnel.
func cmdAgent() error {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ag, err := config.LoadAgent(config.AgentFile)
	if err != nil {
		return err
	}
	key, err := nodes.LoadOrCreateKey(config.AgentKeyFile)
	if err != nil {
		return err
	}
	panelKey, err := nodes.DecodeKey(ag.PanelKey)
	if err != nil {
		return fmt.Errorf("%s: la clave del panel no es válida; vuelve a instalar el agente", config.AgentFile)
	}
	st, err := store.Open(ag.DBPath())
	if err != nil {
		return fmt.Errorf("abrir la base de datos: %w", err)
	}
	defer st.Close()
	os.Chmod(ag.DBPath(), 0o600)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mc.UserAgent = "UltraConsole/" + version + " (agente)"
	mc.CacheDir = filepath.Join(ag.DataDir, "cache", "descargas")
	srv := servers.New(ag.Config(), st, log)
	// Los trabajos llevan la máquina delante: el panel sabe a quién preguntar por ellos.
	srv.Jobs.Prefix = ag.NodeID + "~"
	srv.Recover(ctx)
	state := install.AgentStateFile(ag.DataDir)
	onConn := func(up bool) {
		s := "disconnected"
		if up {
			s = "connected"
		}
		os.WriteFile(state, []byte(s+" "+time.Now().Format(time.RFC3339)+"\n"), 0o640)
	}
	log.Info("agente iniciado", "máquina", ag.Name, "panel", ag.PanelURL)
	return nodes.Run(ctx, ag.PanelURL, ag.NodeID, panelKey, key, web.AgentHandler(srv, version, log), log, onConn)
}

func cmdStatus() error {
	if !install.Installed() && install.AgentInstalled() {
		ag, err := config.LoadAgent(config.AgentFile)
		if err != nil {
			return err
		}
		state, _ := exec.Command("systemctl", "is-active", config.AgentUnit).Output()
		conn := "sin datos"
		if b, err := os.ReadFile(install.AgentStateFile(ag.DataDir)); err == nil {
			conn = map[bool]string{true: "conectado", false: "sin conexión"}[strings.HasPrefix(string(b), "connected")]
		}
		fmt.Printf("  Agente     %s · %s\n", ag.Name, strings.TrimSpace(string(state)))
		fmt.Printf("  Panel      %s (%s)\n", ag.PanelURL, conn)
		fmt.Printf("  Datos      %s\n", ag.DataDir)
		fmt.Printf("  Servidores %s\n", ag.ServersDir)
		return nil
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return err
	}
	state, _ := exec.Command("systemctl", "is-active", config.Unit).Output()
	fmt.Printf("  Servicio   %s\n", strings.TrimSpace(string(state)))
	fmt.Printf("  URL        %s\n", cfg.PublicURL)
	fmt.Printf("  Escucha en %s\n", cfg.Listen)
	fmt.Printf("  Datos      %s\n", cfg.DataDir)
	fmt.Printf("  Servidores %s\n", cfg.ServersDir)
	if st, err := store.Open(cfg.DBPath()); err == nil {
		defer st.Close()
		var users int
		st.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users)
		owner, _ := auth.OwnerEmail(st)
		fmt.Printf("  Cuentas    %d · propietario %s\n", users, owner)
	}
	return nil
}

func cmdResetPassword(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: ultraconsole reset-password EMAIL")
	}
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole reset-password " + args[0])
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	var pw string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print("  Contraseña nueva: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		fmt.Print("  Repítela: ")
		b2, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		if string(b) != string(b2) {
			return errors.New("no coinciden")
		}
		pw = string(b)
	} else {
		b, _ := io.ReadAll(os.Stdin)
		pw = strings.TrimRight(string(b), "\r\n")
	}
	if err := auth.ResetPassword(st, args[0], pw); err != nil {
		return err
	}
	fmt.Println("  Contraseña cambiada. Se cerraron las sesiones abiertas de esa cuenta.")
	return nil
}

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	purge := fs.Bool("purge", false, "borrar también configuración, base de datos y usuario de sistema")
	yes := fs.Bool("yes", false, "no pedir confirmación")
	fs.Parse(args)
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole uninstall")
	}
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("sin terminal: confirma con --yes")
		}
		what := "el servicio y el binario. La configuración y la base de datos se conservan"
		if *purge {
			what = "el servicio, el binario, la configuración, la base de datos con las cuentas, y el usuario de sistema. No se puede deshacer"
		}
		fmt.Printf("  Se quitará %s. Los servidores de Minecraft no se tocan.\n  Escribe 'desinstalar' para continuar: ", what)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != "desinstalar" {
			return errors.New("cancelado: no se cambió nada")
		}
	}
	uninstall := install.Uninstall
	if !install.Installed() && install.AgentInstalled() {
		uninstall = install.UninstallAgent
	}
	if err := uninstall(*purge); err != nil {
		return err
	}
	fmt.Println("  UltraConsole desinstalado.")
	return nil
}

// cmdVerifyUpdate copia a una carpeta de root la versión que el panel descargó y la verifica allí. Lo ejecuta el
// binario instalado, que es de confianza: no ejecuta lo descargado.
func cmdVerifyUpdate(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: sudo ultraconsole verify-update CARPETA (el panel muestra el comando completo)")
	}
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole verify-update " + args[0])
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return errors.New("las actualizaciones se instalan en la máquina del panel")
	}
	dir, _ := filepath.Abs(args[0])
	m, err := updater.PrepareInstall(cfg.DataDir, dir)
	if err != nil {
		return err
	}
	a := m.Assets[updater.ArchAsset()]
	fmt.Printf("  ✓ Firma Ed25519 del manifiesto válida\n  ✓ SHA-256 de %s: %s\n  ✓ UltraConsole %s listo en %s\n", a.Name, a.SHA256, m.Info(), updater.IncomingDir())
	return nil
}

// cmdUpgradeInstall: «install» en una máquina que ya tiene UltraConsole. Compara versiones y, si esta es más
// nueva, actualiza.
func cmdUpgradeInstall(yes bool) error {
	from, err := updater.InstalledInfo()
	if err != nil {
		return fmt.Errorf("no se pudo leer la versión instalada: %w", err)
	}
	to := updater.Current
	switch {
	case from == to:
		fmt.Printf("  UltraConsole %s ya está instalado. No hay nada que actualizar.\n", to)
		return nil
	case updater.Newer(from, to):
		return fmt.Errorf("la versión instalada (%s) es más nueva que esta (%s). Para volver a una anterior: sudo ultraconsole rollback", from, to)
	}
	self, _ := os.Executable()
	m := updater.LocalManifest(filepath.Dir(self))
	if !yes {
		ok, err := install.AskUpgrade(from, to, m, install.AgentInstalled() && !install.Installed())
		if err != nil {
			return err
		}
		if !ok {
			fmt.Println("  No se cambió nada.")
			return nil
		}
	}
	if !install.Installed() {
		// Agente: sin respaldo de base de datos (no tiene); reemplaza y reinicia.
		if err := install.UpdateAgent(install.HelperInstalled()); err != nil {
			return err
		}
		fmt.Printf("  Agente actualizado a %s.\n", to)
		return nil
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return err
	}
	err = updater.Upgrade(cfg.DataDir, from, m, os.Getenv("SUDO_USER"), func() error { return install.Update(install.HelperInstalled()) },
		func(s string) { fmt.Println("  · " + s) })
	if strings.HasPrefix(filepath.Dir(self), updater.IncomingDir()) {
		os.RemoveAll(updater.IncomingDir())
	}
	if err != nil {
		return err
	}
	fmt.Printf("\n  UltraConsole actualizado a %s. Los servidores no se reiniciaron.\n", to)
	return nil
}

// cmdRollback vuelve a la versión de un respaldo (binario, configuración y base de datos).
func cmdRollback(args []string) error {
	fs := flag.NewFlagSet("rollback", flag.ExitOnError)
	to := fs.String("to", "", "respaldo al que volver (por defecto, la versión anterior)")
	list := fs.Bool("list", false, "listar los respaldos")
	yes := fs.Bool("yes", false, "no pedir confirmación")
	fs.Parse(args)
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole rollback")
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return errors.New("volver a una versión anterior es para la máquina del panel")
	}
	backups := updater.Backups(cfg.DataDir)
	if len(backups) == 0 {
		return errors.New("no hay respaldos de versiones anteriores")
	}
	if *list {
		for _, b := range backups {
			fmt.Printf("  %s  %s\n", b.ID, b.Info)
		}
		return nil
	}
	id, target := *to, updater.Info{}
	for _, b := range backups {
		if (id == "" && b.Info != updater.Current) || b.ID == id {
			id, target = b.ID, b.Info
			break
		}
	}
	if target.Version == "" {
		return errors.New("no hay un respaldo con ese nombre (ver: sudo ultraconsole rollback --list)")
	}
	if !*yes {
		ok, err := install.AskRollback(updater.Current, target)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Println("  No se cambió nada.")
			return nil
		}
	}
	if err := updater.Rollback(cfg.DataDir, id, os.Getenv("SUDO_USER")); err != nil {
		return err
	}
	fmt.Printf("  Se volvió a %s.\n", target)
	return nil
}

func cmdSignManifest(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: ultraconsole sign-manifest manifest.json  (clave en UC_SIGNING_KEY)")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	sig, err := updater.Sign(raw, os.Getenv("UC_SIGNING_KEY"))
	if err != nil {
		return err
	}
	if _, err := updater.Verify(raw, sig); err != nil {
		return fmt.Errorf("la firma no verifica con la clave pública de este binario: %w", err)
	}
	return os.WriteFile(args[0]+".sig", []byte(sig+"\n"), 0o644)
}

func cmdHelper() error {
	if os.Geteuid() != 0 {
		return errors.New("el ayudante corre como root y lo arranca systemd")
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return (&helper.Server{User: config.SystemUser, Log: log}).Serve(ctx, helper.Socket, 2*time.Minute)
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	noHelper := fs.Bool("no-helper", false, "quitar el ayudante root")
	fs.Parse(args)
	if os.Geteuid() != 0 {
		return errors.New("ejecútalo como root: sudo ultraconsole update")
	}
	update := install.Update
	switch {
	case install.Installed():
	case install.AgentInstalled():
		update = install.UpdateAgent
	default:
		return errors.New("UltraConsole no está instalado: usa 'sudo ultraconsole install'")
	}
	if err := update(!*noHelper); err != nil {
		return err
	}
	fmt.Println("  UltraConsole actualizado. Los servidores no se reiniciaron.")
	return nil
}
