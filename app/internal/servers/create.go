package servers

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ultraconsole/internal/helper"
	"ultraconsole/internal/mc"
)

// UserError es un fallo de validación que se le muestra tal cual a quien usa el panel.
type UserError struct {
	Field string
	Msg   string
}

func (e *UserError) Error() string { return e.Msg }

func bad(field, f string, a ...any) error { return &UserError{field, fmt.Sprintf(f, a...)} }

// World es el mundo de un servidor nuevo.
type World struct {
	Mode       string `json:"mode"` // new o import
	Seed       string `json:"seed"`
	Type       string `json:"type"` // normal, flat, void, large_biomes, amplified
	Gamemode   string `json:"gamemode"`
	Difficulty string `json:"difficulty"`
	Hardcore   bool   `json:"hardcore"`
	Upload     string `json:"upload"` // id de un .zip subido
}

// ClientRange: versiones de cliente que pueden entrar (líneas como 1.12 o 26.1). Vacío: solo la del servidor.
type ClientRange struct {
	Lo string `json:"lo"`
	Hi string `json:"hi"`
}

type CreateReq struct {
	Software  string       `json:"software"`
	Version   string       `json:"version"`
	Source    string       `json:"source"` // Spigot: buildtools o mirror
	JarUpload string       `json:"jarUpload"`
	Name      string       `json:"name"`
	Port      int          `json:"port"`
	RAMMB     int          `json:"ramMB"`
	Aikar     bool         `json:"aikar"`
	Autostart bool         `json:"autostart"`
	EULA      bool         `json:"eula"`
	Online    *bool        `json:"online"` // online-mode; sin valor, verificadas
	World     World        `json:"world"`
	Via       *ClientRange `json:"via"`
	// Java con el que corre; 0 es el recomendado para la versión. No puede ser menor que el mínimo de la versión.
	Java int `json:"java"`
}

// CheckName valida un nombre nuevo (o un cambio de nombre de `self`).
func (m *Manager) CheckName(ctx context.Context, name, self string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return bad("name", "Ponle un nombre.")
	}
	if len([]rune(name)) > 40 {
		return bad("name", "Máximo 40 caracteres.")
	}
	list, _ := m.Reg.List(ctx)
	for _, s := range list {
		if s.ID != self && (strings.EqualFold(s.Name, name) || s.ID == Slug(name)) {
			return bad("name", "Ya hay un servidor llamado %s.", s.Name)
		}
	}
	if self == "" {
		if _, err := os.Lstat(filepath.Join(m.Cfg.ServersDir, Slug(name))); err == nil {
			return bad("name", "Ya existe la carpeta %s.", filepath.Join(m.Cfg.ServersDir, Slug(name)))
		}
	}
	return nil
}

// CheckPort dice si un puerto sirve para un servidor (que no sea `self`).
func (m *Manager) CheckPort(ctx context.Context, port int, self string) error {
	if port < 1024 || port > 65535 {
		return bad("port", "Elige un puerto entre 1024 y 65535.")
	}
	list, _ := m.Reg.List(ctx)
	for _, s := range list {
		if s.ID != self && s.Port == port {
			return bad("port", "El puerto %d lo tiene %s.", port, s.Name)
		}
	}
	if self == "" && mc.ListeningPorts()[port] {
		return bad("port", "Otro programa de esta máquina ya usa el puerto %d.", port)
	}
	return nil
}

// FreePort es el primer puerto libre desde `from`.
func (m *Manager) FreePort(ctx context.Context, from int, skip ...int) int {
	used := m.usedPorts(ctx)
	for p := from; p < 65535; p++ {
		if used[p] == "" && !contains(skip, p) {
			return p
		}
	}
	return from
}

func contains(l []int, x int) bool {
	for _, v := range l {
		if v == x {
			return true
		}
	}
	return false
}

func (m *Manager) checkRAM(ctx context.Context, ram int, release map[string]int) error {
	if ram < 512 {
		return bad("ram", "Asigna al menos 512 MB.")
	}
	mach := m.Machine(ctx)
	list, _ := m.Reg.List(ctx)
	used := 0
	for _, s := range list {
		used += s.RAMMB - release[s.ID]
	}
	if free := mach.RAMMB - mach.ReservedMB - used; ram > free {
		return bad("ram", "Quedan %d MB sin asignar en esta máquina.", max(0, free))
	}
	return nil
}

// Create valida, registra el servidor y empieza a instalarlo en segundo plano.
func (m *Manager) Create(ctx context.Context, req CreateReq, by string) (*Job, error) {
	req.Name = strings.TrimSpace(req.Name)
	if err := m.CheckName(ctx, req.Name, ""); err != nil {
		return nil, err
	}
	if err := m.CheckPort(ctx, req.Port, ""); err != nil {
		return nil, err
	}
	if err := m.checkRAM(ctx, req.RAMMB, nil); err != nil {
		return nil, err
	}
	if !req.EULA {
		return nil, bad("eula", "Para crear un servidor hay que aceptar el EULA de Minecraft.")
	}
	if req.World.Mode == "import" && req.World.Upload == "" {
		return nil, bad("world", "Sube el .zip del mundo.")
	}

	var art *mc.Artifact
	switch req.Software {
	case "custom":
		p, err := m.uploadPath(req.JarUpload, ".jar")
		if err != nil {
			return nil, bad("jar", "Sube el .jar del servidor.")
		}
		sw, v, b := identify(p)
		if v == "" {
			v = req.Version
		}
		art = &mc.Artifact{File: filepath.Base(p), Version: v, Build: b, Java: mc.JavaGuess(v)}
		if req.Version != "" {
			art.Java = mc.JavaGuess(req.Version)
		}
		if sw != "" && sw != "vanilla" {
			req.Software = sw
		}
		art.Flags = mc.AikarFlags
	case mc.Paper, mc.Purpur, mc.Folia, mc.Spigot:
		var err error
		if art, err = m.Catalog.Resolve(ctx, req.Software, req.Version, req.Source); err != nil {
			return nil, bad("version", "%s", err.Error())
		}
	default:
		return nil, bad("software", "Software no válido.")
	}
	// art.Java es el que pide la versión (y con el que compila BuildTools); runJava, con el que va a correr.
	runJava := art.Java
	if req.Java != 0 {
		if !slices.Contains(mc.JavaChoices, req.Java) {
			return nil, bad("java", "Java %d no está disponible.", req.Java)
		}
		if req.Java < art.Java {
			return nil, bad("java", "%s %s necesita Java %d o más nuevo.", orDefault(mc.Names[req.Software], "Este servidor"), orDefault(art.Version, req.Version), art.Java)
		}
		runJava = req.Java
	}
	var via []mc.Plugin
	if req.Via != nil && req.Software != "custom" {
		var err error
		if via, err = m.Catalog.ViaPlan(ctx, req.Software, req.Version, req.Via.Lo, req.Via.Hi, runJava); err != nil {
			return nil, bad("via", "No se pudieron preparar los plugins de compatibilidad: %s", err.Error())
		}
	}

	id := Slug(req.Name)
	s := &Server{
		ID: id, Name: req.Name, Kind: "server", Software: req.Software, Version: art.Version, Build: art.Build,
		Dir: filepath.Join(m.Cfg.ServersDir, id), Java: runJava, RAMMB: req.RAMMB, Port: req.Port,
		Autostart: req.Autostart, Control: "manage", Status: "installing", Origin: "created", CreatedBy: by,
	}
	if req.Aikar {
		s.Flags = art.Flags
	}
	// Paper de versiones viejas se niega a arrancar con un Java más nuevo que el suyo sin esta propiedad
	// (wiki de ViaVersion, «Java Requirements»).
	if runJava > art.Java && (req.Software == mc.Paper || req.Software == mc.Purpur) {
		s.Flags = append(slices.Clone(s.Flags), "-DPaper.IgnoreJavaVersion=true")
	}
	if s.Version == "" {
		s.Version = req.Version
	}
	viaMeta := []map[string]string{}
	for _, p := range via {
		viaMeta = append(viaMeta, map[string]string{"name": p.Name, "version": p.Version})
	}
	s.Meta = MergeMeta(nil, map[string]any{"setup": map[string]any{
		"origin": "created", "build": art.Build, "java": runJava, "javaRecommended": art.Java, "aikar": req.Aikar, "autostart": req.Autostart, "via": viaMeta,
		"source": req.Source, "world": req.World,
	}})
	if err := m.Reg.Insert(ctx, s); err != nil {
		return nil, err
	}
	m.Audit(by, "server.create", s.Name, fmt.Sprintf("%s %s", mc.Names[s.Software], s.Version))

	job := m.Jobs.New("create", id, "Creando "+s.Name)
	stages := []Stage{{Key: "java", Label: fmt.Sprintf("Java %d", runJava)}}
	switch {
	case art.BuildTools:
		if runJava != art.Java {
			stages = append(stages, Stage{Key: "java-bt", Label: fmt.Sprintf("Java %d (para compilar)", art.Java)})
		}
		stages = append(stages,
			Stage{Key: "git", Label: "git (lo necesita BuildTools)"},
			Stage{Key: "bt", Label: "Descargando BuildTools"},
			Stage{Key: "compile", Label: fmt.Sprintf("Compilando Spigot %s con BuildTools", art.Version)})
	case req.Software == "custom":
		stages = append(stages, Stage{Key: "jar", Label: "Copiando " + art.File})
	default:
		stages = append(stages, Stage{Key: "jar", Label: fmt.Sprintf("Descargando %s %s", mc.Names[req.Software], art.Version)})
	}
	for _, p := range via {
		stages = append(stages, Stage{Key: "via-" + p.ID, Label: fmt.Sprintf("%s %s", p.Name, p.Version)})
	}
	if req.World.Mode == "import" {
		stages = append(stages, Stage{Key: "world", Label: "Importando el mundo"})
	}
	stages = append(stages,
		Stage{Key: "config", Label: "server.properties y EULA"},
		Stage{Key: "units", Label: "Servicio del servidor"},
		Stage{Key: "boot", Label: "Primer arranque"})
	job.Plan(stages...)
	m.setBusy(id, true)
	go func() {
		defer m.setBusy(id, false)
		err := m.runCreate(context.Background(), job, s, req, art, via)
		m.finishJob(job, s, err, map[string]any{"port": s.Port})
	}()
	return job, nil
}

// finishJob deja el registro y el trabajo según cómo terminó.
func (m *Manager) finishJob(job *Job, s *Server, err error, result map[string]any) {
	ctx := context.Background()
	cur, gerr := m.Reg.Get(ctx, s.ID)
	if gerr != nil {
		cur = s
	}
	if err != nil {
		m.Log.Warn("trabajo fallido", "server", s.ID, "job", job.Kind, "err", err)
		job.Fail(err)
		if cur.Status == "installing" {
			cur.Status, cur.Error = "failed", err.Error()
			m.Reg.Save(ctx, cur)
		}
		return
	}
	job.Finish(result)
}

func (m *Manager) runCreate(ctx context.Context, job *Job, s *Server, req CreateReq, art *mc.Artifact, via []mc.Plugin) error {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return err
	}
	java, err := m.stageJava(ctx, job, "java", s.Java)
	if err != nil {
		return err
	}

	switch {
	case art.BuildTools:
		// BuildTools compila con el Java que pide esa versión, aunque el servidor vaya a correr con otro.
		btJava := java
		if s.Java != art.Java {
			if btJava, err = m.stageJava(ctx, job, "java-bt", art.Java); err != nil {
				return err
			}
		}
		jar, err := m.buildSpigot(ctx, job, art, btJava, s.Dir)
		if err != nil {
			return err
		}
		s.Jar = jar
	case req.Software == "custom" || art.URL == "":
		job.Begin("jar", "")
		src, _ := m.uploadPath(req.JarUpload, ".jar")
		s.Jar = "server.jar"
		if err := moveFile(src, filepath.Join(s.Dir, s.Jar)); err != nil {
			return err
		}
		job.OK("jar", "")
	default:
		job.Begin("jar", "")
		if err := mc.Download(ctx, art.URL, filepath.Join(s.Dir, art.File), art.Sum, func(d, t int64) {
			job.Detail("jar", MB(d, t), frac(d, t))
		}); err != nil {
			return err
		}
		s.Jar = art.File
		if req.Software == mc.Paper {
			if err := m.Catalog.PaperclipVanilla(ctx, filepath.Join(s.Dir, s.Jar), s.Dir); err != nil {
				return fmt.Errorf("jar original de Minecraft: %w", err)
			}
		}
		job.OK("jar", sumNote(art.Sum))
	}

	if err := m.installPlugins(ctx, job, s.Dir, via); err != nil {
		return err
	}

	level := "world"
	if req.World.Mode == "import" {
		job.Begin("world", "")
		src, err := m.uploadPath(req.World.Upload, ".zip")
		if err != nil {
			return errors.New("no se encontró el .zip del mundo subido")
		}
		n, err := extractWorld(src, filepath.Join(s.Dir, level))
		if err != nil {
			return err
		}
		os.Remove(src)
		job.OK("world", fmt.Sprintf("%d archivos", n))
	}

	job.Begin("config", "")
	p, _ := mc.ReadProps(filepath.Join(s.Dir, "server.properties"))
	if p == nil {
		p = mc.ParseProps("")
	}
	p.Set("server-port", strconv.Itoa(s.Port))
	p.Set("query.port", strconv.Itoa(s.Port))
	p.Set("motd", s.Name)
	p.Set("level-name", level)
	p.Set("online-mode", strconv.FormatBool(req.Online == nil || *req.Online))
	// Primer arranque abierto; después la whitelist la decide el usuario.
	p.Set("white-list", "false")
	p.Set("enforce-whitelist", "false")
	if req.World.Mode != "import" {
		w := req.World
		p.Set("level-seed", w.Seed)
		p.Set("level-type", levelType(w.Type, s.Version))
		p.Set("gamemode", orDefault(w.Gamemode, "survival"))
		p.Set("difficulty", orDefault(w.Difficulty, "easy"))
		p.Set("hardcore", strconv.FormatBool(w.Hardcore))
		if w.Hardcore {
			p.Set("difficulty", "hard")
		}
		if w.Type == "void" {
			if err := voidWorld(p, s); err != nil {
				return err
			}
		}
	}
	if err := p.Write(filepath.Join(s.Dir, "server.properties")); err != nil {
		return err
	}
	if err := mc.AcceptEULA(s.Dir); err != nil {
		return err
	}
	job.OK("config", "")

	return m.installAndBoot(ctx, job, s, java, true)
}

// installAndBoot escribe las unidades, marca el servidor como listo y, si se pide, lo enciende y espera a que termine de cargar.
func (m *Manager) installAndBoot(ctx context.Context, job *Job, s *Server, java string, boot bool) error {
	job.Begin("units", "")
	if err := m.Units.WriteUnits(ctx, s, java); err != nil {
		return err
	}
	s.Status, s.Error = "ready", ""
	if err := m.Reg.Save(ctx, s); err != nil {
		return err
	}
	if s.Autostart {
		job.OK("units", "Se enciende al iniciar la máquina")
	} else {
		job.OK("units", "")
	}
	if !boot {
		job.Skip("boot", "Queda apagado")
		return nil
	}
	return m.bootAndWait(ctx, job, "boot", s)
}

// bootAndWait enciende el servidor y espera a que diga que terminó de cargar (el primer arranque genera el mundo).
func (m *Manager) bootAndWait(ctx context.Context, job *Job, key string, s *Server) error {
	job.Begin(key, "")
	logPath := ConsoleLog(s.Dir)
	start := fileSize(logPath)
	if err := m.Units.Start(ctx, s.ID); err != nil {
		return err
	}
	began := time.Now()
	deadline := began.Add(20 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		lines := readFrom(logPath, start)
		job.SetLog(lines)
		text := strings.Join(lines, "\n")
		if strings.Contains(text, "Done (") || strings.Contains(text, "Listening on /") {
			job.OK(key, fmt.Sprintf("En línea en %.0f s", time.Since(began).Seconds()))
			job.SetLog(nil)
			return nil
		}
		st := m.Units.States(ctx, []string{s.ID})[s.ID]
		if st.Active == "failed" || (st.Active == "inactive" && time.Since(began) > 5*time.Second) {
			return fmt.Errorf("el servidor se cerró al arrancar. Últimas líneas:\n%s", lastN(lines, 8))
		}
		if st.Active == "activating" && st.Sub == "auto-restart" {
			return fmt.Errorf("el servidor se cayó al arrancar y systemd lo está reintentando. Últimas líneas:\n%s", lastN(lines, 8))
		}
		job.Detail(key, fmt.Sprintf("%.0f s", time.Since(began).Seconds()), 0)
	}
	return errors.New("el servidor no terminó de arrancar en 20 minutos: revisa su consola")
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

func readFrom(p string, off int64) []string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	f.Seek(off, io.SeekStart)
	var out []string
	sc := bufio.NewScanner(io.LimitReader(f, 4<<20))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
		if len(out) > 400 {
			out = out[200:]
		}
	}
	return out
}

func lastN(l []string, n int) string {
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

func (m *Manager) stageJava(ctx context.Context, job *Job, key string, major int) (string, error) {
	label := job.labelOf(key)
	job.Begin(key, "")
	if m.Java.Has(major) {
		job.OK(key, "Ya estaba instalado")
		return m.Java.Bin(major), nil
	}
	job.Rename(key, fmt.Sprintf("Descargando Java %d (Eclipse Temurin)", major))
	bin, err := m.Java.Ensure(ctx, major, func(d, t int64) { job.Detail(key, MB(d, t), frac(d, t)) })
	if err != nil {
		return "", err
	}
	job.Rename(key, label)
	job.OK(key, "Instalado para UltraConsole")
	return bin, nil
}

func (m *Manager) installPlugins(ctx context.Context, job *Job, dir string, plugins []mc.Plugin) error {
	for _, p := range plugins {
		key := "via-" + p.ID
		job.Begin(key, "")
		os.MkdirAll(filepath.Join(dir, "plugins"), 0o750)
		// Si ya había otra versión del mismo plugin, se reemplaza ("ViaRewind-4.2.0.jar", no "ViaRewind-Legacy-…").
		ents, _ := os.ReadDir(filepath.Join(dir, "plugins"))
		prefix := strings.ToLower(strings.ReplaceAll(p.Name, " ", "-")) + "-"
		for _, e := range ents {
			n := strings.ToLower(e.Name())
			if strings.HasPrefix(n, prefix) && len(n) > len(prefix) && n[len(prefix)] >= '0' && n[len(prefix)] <= '9' && strings.HasSuffix(n, ".jar") && e.Name() != p.File {
				os.Remove(filepath.Join(dir, "plugins", e.Name()))
			}
		}
		dest := filepath.Join(dir, "plugins", p.File)
		if err := mc.Download(ctx, p.URL, dest, p.Sum, func(d, t int64) { job.Detail(key, MB(d, t), frac(d, t)) }); err != nil {
			return err
		}
		// Sin suma publicada (compilaciones para Java 8): al menos tiene que ser un plugin.
		if p.Sum.Algo == "" && !isPluginJar(dest) {
			os.Remove(dest)
			return fmt.Errorf("%s: lo descargado no es un plugin", p.Name)
		}
		job.OK(key, p.Why)
	}
	return nil
}

// isPluginJar: un jar con plugin.yml (o paper-plugin.yml) dentro.
func isPluginJar(path string) bool {
	z, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name == "plugin.yml" || f.Name == "paper-plugin.yml" {
			return true
		}
	}
	return false
}

func sumNote(s mc.Sum) string {
	if s.Algo == "" {
		return "La fuente no publica suma de verificación"
	}
	return strings.ToUpper(s.Algo) + " verificado"
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func levelType(t, version string) string {
	modern := mc.CompareVersions(version, "1.19") >= 0
	switch t {
	case "flat", "void":
		if modern {
			return "minecraft:flat"
		}
		return "flat"
	case "large_biomes":
		if modern {
			return "minecraft:large_biomes"
		}
		return "largeBiomes"
	case "amplified":
		if modern {
			return "minecraft:amplified"
		}
		return "amplified"
	}
	if modern {
		return "minecraft:normal"
	}
	return "default"
}

/* ---------- Spigot con BuildTools ---------- */

var buildMu sync.Mutex

// buildSpigot compila Spigot con BuildTools en una carpeta de trabajo compartida (las siguientes compilaciones
// reaprovechan lo descargado) y deja el jar en dir. Necesita git y el Java de esa versión.
func (m *Manager) buildSpigot(ctx context.Context, job *Job, art *mc.Artifact, java, dir string) (string, error) {
	// Una versión ya compilada para otro servidor de esta máquina se copia tal cual.
	name := "spigot-" + art.Version + ".jar"
	built := filepath.Join(m.Cfg.DataDir, "cache", "spigot", name)
	if st, err := os.Stat(built); err == nil && st.Size() > 0 {
		job.Skip("git", "")
		job.Skip("bt", "")
		job.Begin("compile", "")
		if err := mc.CopyFile(built, filepath.Join(dir, name)); err != nil {
			return "", err
		}
		job.OK("compile", "Ya estaba compilado en esta máquina")
		return name, nil
	}
	job.Begin("git", "")
	if _, err := exec.LookPath("git"); err != nil {
		job.Rename("git", "Instalando git (lo necesita BuildTools)")
		if err := m.Helper.Call(ctx, helper.Request{Op: "git"}, nil); err != nil {
			if errors.Is(err, helper.ErrUnavailable) {
				return "", errors.New("BuildTools necesita git y no está instalado. Instálalo (sudo apt install git) o elige descargar el jar desde getbukkit.org")
			}
			return "", err
		}
		job.OK("git", "Instalado")
	} else {
		job.OK("git", "Ya estaba instalado")
	}

	work := m.Cfg.BuildDir()
	os.MkdirAll(work, 0o750)
	job.Begin("bt", "")
	btJar := filepath.Join(work, "BuildTools.jar")
	if err := mc.Download(ctx, art.URL, btJar, art.Sum, func(d, t int64) { job.Detail("bt", MB(d, t), frac(d, t)) }); err != nil {
		return "", err
	}
	job.OK("bt", sumNote(art.Sum))

	job.Begin("compile", "")
	if !buildMu.TryLock() {
		job.Detail("compile", "Esperando a que termine otra compilación", 0)
		buildMu.Lock()
	}
	defer buildMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	out := filepath.Join(work, "out")
	os.RemoveAll(out)
	cmd := exec.CommandContext(ctx, java, "-Xmx1536M", "-jar", btJar, "--rev", art.Version, "--compile", "SPIGOT", "--output-dir", out, "--disable-java-check")
	cmd.Dir = work
	home, _ := os.UserHomeDir()
	cmd.Env = append(os.Environ(), "HOME="+home, "MAVEN_OPTS=-Xmx1024M")
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return "", err
	}
	began := time.Now()
	go func() {
		var tail []string
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		last := time.Time{}
		for sc.Scan() {
			tail = append(tail, sc.Text())
			if len(tail) > 40 {
				tail = tail[20:]
			}
			if time.Since(last) > 500*time.Millisecond {
				job.SetLog(tail)
				job.Detail("compile", fmt.Sprintf("%d:%02d", int(time.Since(began).Minutes()), int(time.Since(began).Seconds())%60), 0)
				last = time.Now()
			}
		}
		job.SetLog(tail)
	}()
	err := cmd.Wait()
	pw.Close()
	if err != nil {
		if ctx.Err() != nil {
			return "", errors.New("BuildTools tardó más de 45 minutos y se canceló")
		}
		return "", fmt.Errorf("BuildTools falló compilando Spigot %s. Revisa las últimas líneas", art.Version)
	}
	ents, _ := os.ReadDir(out)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "spigot-") && strings.HasSuffix(e.Name(), ".jar") {
			if err := moveFile(filepath.Join(out, e.Name()), filepath.Join(dir, e.Name())); err != nil {
				return "", err
			}
			// Se guarda una copia para los próximos servidores con la misma versión.
			mc.CopyFile(filepath.Join(dir, e.Name()), built)
			job.SetLog(nil)
			job.OK("compile", fmt.Sprintf("%s en %d min", e.Name(), int(time.Since(began).Minutes())+1))
			return e.Name(), nil
		}
	}
	return "", errors.New("BuildTools terminó pero no dejó el jar de Spigot")
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

/* ---------- Subidas ---------- */

// uploadPath da la ruta de un archivo subido (los ids los genera el panel: hex).
func (m *Manager) uploadPath(id, ext string) (string, error) {
	if id == "" || strings.ContainsAny(id, "/\\.") {
		return "", errors.New("subida no válida")
	}
	p := filepath.Join(m.Cfg.UploadDir(), id+ext)
	if _, err := os.Stat(p); err != nil {
		return "", err
	}
	return p, nil
}

// SaveUpload guarda un archivo subido y devuelve su id.
func (m *Manager) SaveUpload(r io.Reader, ext string, limit int64) (string, int64, error) {
	if ext != ".zip" && ext != ".jar" {
		return "", 0, bad("file", "Solo se aceptan .zip o .jar.")
	}
	os.MkdirAll(m.Cfg.UploadDir(), 0o750)
	// Lo subido hace más de un día se descarta.
	ents, _ := os.ReadDir(m.Cfg.UploadDir())
	for _, e := range ents {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(m.Cfg.UploadDir(), e.Name()))
		}
	}
	id := newID()
	p := filepath.Join(m.Cfg.UploadDir(), id+ext)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	f.Close()
	if err != nil {
		os.Remove(p)
		return "", 0, err
	}
	if n > limit {
		os.Remove(p)
		return "", 0, bad("file", "El archivo pasa del máximo de %d MB.", limit>>20)
	}
	if err := checkArchive(p, ext); err != nil {
		os.Remove(p)
		return "", 0, err
	}
	return id, n, nil
}

func checkArchive(p, ext string) error {
	// La firma va primero: un zip pegado al final de otro archivo (un script, un ejecutable) no pasa aunque se abra como zip.
	if !isZipFile(p) {
		if ext == ".jar" {
			return bad("file", "Ese archivo no es un .jar válido.")
		}
		return bad("file", "Ese archivo no es un .zip válido.")
	}
	z, err := zip.OpenReader(p)
	if err != nil {
		if ext == ".jar" {
			return bad("file", "Ese archivo no es un .jar válido.")
		}
		return bad("file", "Ese archivo no es un .zip válido.")
	}
	defer z.Close()
	if ext == ".zip" {
		for _, f := range z.File {
			if filepath.Base(f.Name) == "level.dat" {
				return nil
			}
		}
		return bad("file", "El .zip no trae un mundo: falta level.dat.")
	}
	return nil
}

// extractWorld descomprime el mundo en dest. Si el zip trae una carpeta envolviendo al mundo, se quita.
func extractWorld(src, dest string) (int, error) {
	z, err := zip.OpenReader(src)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	prefix := ""
	best := 1 << 30
	for _, f := range z.File {
		if filepath.Base(f.Name) == "level.dat" {
			if d := strings.Count(f.Name, "/"); d < best {
				best, prefix = d, strings.TrimSuffix(f.Name, "level.dat")
			}
		}
	}
	n := 0
	for _, f := range z.File {
		if !strings.HasPrefix(f.Name, prefix) {
			continue
		}
		rel := strings.TrimPrefix(f.Name, prefix)
		if rel == "" {
			continue
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			return n, fmt.Errorf("el .zip trae rutas no permitidas")
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0o750)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0o750)
		r, err := f.Open()
		if err != nil {
			return n, err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
		if err != nil {
			r.Close()
			return n, err
		}
		_, err = io.Copy(out, r)
		r.Close()
		out.Close()
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func identify(jar string) (sw, version, build string) { return mc.IdentifyJar(jar) }

func newID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return fmt.Sprintf("%x", b)
}

// IdentifyUpload dice qué software y versión trae un jar subido.
func (m *Manager) IdentifyUpload(id string) (sw, version string) {
	p, err := m.uploadPath(id, ".jar")
	if err != nil {
		return "", ""
	}
	sw, version, _ = mc.IdentifyJar(p)
	return
}

// voidWorld deja el mundo sin un solo bloque: superplano con una única capa de aire, sin estructuras, sin
// decoración (árboles, lagos, la plataforma de piedra que trae el bioma "the_void") y sin Nether ni End,
// que generarían terreno al cruzar un portal. Los chunks se siguen creando, pero vacíos.
// El formato de generator-settings cambia con la versión:
//   - antes de 1.13: "versión;capas;bioma;opciones". Las opciones van vacías a propósito: si se omiten, el
//     juego agrega aldeas por defecto. El bioma the_void (127) existe desde 1.9; en 1.8 se usa llanura (1),
//     que sin la opción "decoration" tampoco genera nada.
//   - 1.13 a 1.15: JSON con "structures" como mapa de opciones (vacío = sin estructuras ni decoración).
//   - 1.16 en adelante: JSON con "features" y "lakes" en false; "structures" hasta 1.18.1 y
//     "structure_overrides" desde 1.18.2. Cada versión ignora el campo que no conoce.
func voidWorld(p *mc.Props, s *Server) error {
	v := s.Version
	var gen string
	switch {
	case mc.CompareVersions(v, "1.9") < 0:
		gen = "3;minecraft:air;1;"
	case mc.CompareVersions(v, "1.13") < 0:
		gen = "3;minecraft:air;127;"
	case mc.CompareVersions(v, "1.16") < 0:
		gen = `{"layers":[{"block":"minecraft:air","height":1}],"biome":"minecraft:the_void","structures":{}}`
	default:
		gen = `{"layers":[{"block":"minecraft:air","height":1}],"biome":"minecraft:the_void","structures":{"structures":{}},"structure_overrides":[],"features":false,"lakes":false}`
	}
	p.Set("generator-settings", gen)
	p.Set("generate-structures", "false")
	p.Set("allow-nether", "false")
	// El End se apaga en bukkit.yml (Paper, Spigot y derivados completan el resto de claves al arrancar).
	path := filepath.Join(s.Dir, "bukkit.yml")
	if exists(path) {
		return nil
	}
	return mc.WriteFile(path, []byte("settings:\n  allow-end: false\n"))
}
