package servers

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Historial de archivos con git. El repositorio vive fuera de la carpeta del servidor, en
// data_dir/history/<servidor>.git, y se usa con --work-tree: en la carpeta del servidor no aparece ningún
// .git que se pueda descargar o leer desde afuera (por ejemplo, si un plugin publica la carpeta por web).
// Solo se guardan los archivos que se abren o editan en el panel; nunca se recorre la carpeta entera.
// Cada versión dice de dónde salió: el panel (con el nombre de quien la guardó), un cambio hecho fuera del
// panel, o la primera vez que se abrió.
//
// Espacio en disco: solo entran archivos de texto de hasta historyMaxFile (los .jar, .zip, mundos y respaldos
// nunca pasan por aquí). git guarda cada versión comprimida y, al empaquetar, como diferencia de la anterior,
// así que editar una config muchas veces ocupa poco. Aun así hay tope: cada historyGCEvery versiones nuevas se
// empaqueta el repositorio, y si pasa de historyMaxRepo se recorta: queda solo la última versión de cada
// archivo y lo anterior se borra del disco.

type FileVersion struct {
	ID     string `json:"id"`
	Who    string `json:"who"` // panel, external, auto
	Author string `json:"author"`
	Msg    string `json:"msg"`
	At     int64  `json:"at"`
	Text   string `json:"text"`
}

var (
	gitLocks   sync.Map // servidor → *sync.Mutex
	gitMissing bool
	gitOnce    sync.Once
)

const (
	historyMaxFile = 1 << 20  // archivos más grandes no se guardan en el historial
	historyMaxRepo = 64 << 20 // tope del repositorio de un servidor
	historyGCEvery = 50       // versiones nuevas entre cada revisión de tamaño
)

var historyCommits sync.Map // servidor → *int (versiones desde la última revisión)

func gitAvailable() bool {
	gitOnce.Do(func() {
		_, err := exec.LookPath("git")
		gitMissing = err != nil
	})
	return !gitMissing
}

func (m *Manager) historyRepo(id string) string {
	return filepath.Join(m.Cfg.DataDir, "history", id+".git")
}

func gitLock(id string) *sync.Mutex {
	l, _ := gitLocks.LoadOrStore(id, &sync.Mutex{})
	return l.(*sync.Mutex)
}

// git corre un comando sin shell (los argumentos van tal cual) y con la configuración del sistema apagada.
func (m *Manager) git(s *Server, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	base := []string{
		"--git-dir=" + m.historyRepo(s.ID), "--work-tree=" + s.Dir,
		"-c", "core.quotepath=false", "-c", "safe.directory=*", "-c", "commit.gpgsign=false",
		"-c", "core.hooksPath=/dev/null", "-c", "gc.auto=0",
	}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = []string{
		"HOME=" + m.Cfg.DataDir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C", "PATH=" + os.Getenv("PATH"),
		// Sin esto git se niega a hacer commits: el usuario del servicio no tiene nombre ni correo configurados.
		"GIT_COMMITTER_NAME=UltraConsole", "GIT_COMMITTER_EMAIL=panel@ultraconsole.invalid",
		"GIT_AUTHOR_NAME=UltraConsole", "GIT_AUTHOR_EMAIL=auto@ultraconsole.invalid",
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), &gitErr{err: err, msg: strings.TrimSpace(errb.String())}
	}
	return out.Bytes(), nil
}

type gitErr struct {
	err error
	msg string
}

func (e *gitErr) Error() string { return "git: " + e.msg }

func (m *Manager) ensureRepo(s *Server) bool {
	if !gitAvailable() {
		return false
	}
	repo := m.historyRepo(s.ID)
	if exists(filepath.Join(repo, "HEAD")) {
		return true
	}
	os.MkdirAll(filepath.Dir(repo), 0o750)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "init", "--bare", "-q", repo)
	cmd.Env = []string{"HOME=" + m.Cfg.DataDir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "PATH=" + os.Getenv("PATH")}
	if err := cmd.Run(); err != nil {
		m.Log.Warn("historial: git init", "servidor", s.Name, "error", err)
		return false
	}
	// Repositorio sin carpeta de trabajo propia: se usa siempre con --work-tree apuntando al servidor.
	m.git(s, nil, "config", "core.bare", "false")
	return true
}

func cleanAuthor(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '<' || r == '>' || r == '\n' || r == '\r' || r < 0x20 {
			return -1
		}
		return r
	}, s)
	if strings.TrimSpace(s) == "" {
		return "Panel"
	}
	return strings.TrimSpace(s)
}

// headBlob es el blob de la última versión guardada de rel ("" si no hay).
func (m *Manager) headBlob(s *Server, rel string) string {
	out, err := m.git(s, nil, "rev-parse", "-q", "--verify", "HEAD:"+rel)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// commitContent guarda content como nueva versión de rel sin tocar el archivo del servidor.
func (m *Manager) commitContent(s *Server, rel string, content []byte, who, author, msg string) {
	if len(content) > historyMaxFile || !m.ensureRepo(s) {
		return
	}
	blob, err := m.git(s, content, "hash-object", "-w", "--stdin")
	if err != nil {
		m.Log.Warn("historial", "servidor", s.Name, "error", err)
		return
	}
	b := strings.TrimSpace(string(blob))
	if b == m.headBlob(s, rel) {
		return
	}
	if _, err := m.git(s, nil, "update-index", "--add", "--cacheinfo", "100644,"+b+","+rel); err != nil {
		m.Log.Warn("historial", "servidor", s.Name, "error", err)
		return
	}
	if _, err := m.git(s, nil, "commit", "-q", "--no-verify", "-m", msg, "--author", cleanAuthor(author)+" <"+who+"@ultraconsole.invalid>"); err != nil {
		m.Log.Warn("historial", "servidor", s.Name, "error", err)
		return
	}
	m.historyMaybeCompact(s)
}

// historyMaybeCompact empaqueta el repositorio cada tanto y lo recorta si pasa del tope.
// Se llama con gitLock tomado.
func (m *Manager) historyMaybeCompact(s *Server) {
	v, _ := historyCommits.LoadOrStore(s.ID, new(int))
	n := v.(*int)
	if *n++; *n < historyGCEvery {
		return
	}
	*n = 0
	m.git(s, nil, "gc", "-q", "--prune=now")
	repo := m.historyRepo(s.ID)
	if dirSize(repo) <= historyMaxRepo {
		return
	}
	tree, err := m.git(s, nil, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return
	}
	c, err := m.git(s, nil, "commit-tree", strings.TrimSpace(string(tree)), "-m", "Historial anterior recortado por espacio")
	if err != nil {
		m.Log.Warn("historial: recortar", "servidor", s.Name, "error", err)
		return
	}
	m.git(s, nil, "update-ref", "HEAD", strings.TrimSpace(string(c)))
	m.git(s, nil, "reflog", "expire", "--expire=now", "--all")
	m.git(s, nil, "gc", "-q", "--prune=now")
	m.Log.Info("historial recortado", "servidor", s.Name, "tamaño", dirSize(repo))
}

func dirSize(dir string) int64 {
	var total int64
	filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if i, e := d.Info(); e == nil {
				total += i.Size()
			}
		}
		return nil
	})
	return total
}

// historyTrack anota lo que hay en el disco si no coincide con la última versión: la primera vez que se
// abre un archivo, o cuando algo fuera del panel (el servidor, un plugin, SFTP) lo cambió.
func (m *Manager) historyTrack(s *Server, rel string, content []byte) {
	if confHistoryOff.Load() || !gitAvailable() {
		return
	}
	l := gitLock(s.ID)
	l.Lock()
	defer l.Unlock()
	if !m.ensureRepo(s) {
		return
	}
	if m.headBlob(s, rel) == "" {
		m.commitContent(s, rel, content, "auto", "Primera vez que se abrió", "Versión inicial")
		return
	}
	m.commitContent(s, rel, content, "external", "Fuera del panel", "Cambios hechos fuera del panel")
}

func (m *Manager) historyCommit(s *Server, rel string, content []byte, author, msg string) {
	if confHistoryOff.Load() || !gitAvailable() {
		return
	}
	l := gitLock(s.ID)
	l.Lock()
	defer l.Unlock()
	m.commitContent(s, rel, content, "panel", author, msg)
}

// historyRename mueve el historial de un archivo a su nombre nuevo.
func (m *Manager) historyRename(s *Server, from, to string) {
	if !gitAvailable() || !exists(filepath.Join(m.historyRepo(s.ID), "HEAD")) {
		return
	}
	l := gitLock(s.ID)
	l.Lock()
	defer l.Unlock()
	b := m.headBlob(s, from)
	if b == "" {
		return
	}
	if _, err := m.git(s, nil, "update-index", "--add", "--cacheinfo", "100644,"+b+","+to); err != nil {
		return
	}
	m.git(s, nil, "update-index", "--force-remove", "--", from)
	m.git(s, nil, "commit", "-q", "--no-verify", "-m", "Renombrado desde "+from, "--author", "Panel <panel@ultraconsole.invalid>")
}

// FileHistory devuelve las versiones guardadas de un archivo, la más nueva primero.
func (m *Manager) FileHistory(ctx context.Context, id, p string) ([]FileVersion, bool, error) {
	rel, err := cleanFilePath(p)
	if err != nil {
		return nil, false, err
	}
	if rel == "" {
		return nil, false, bad("path", "Elige un archivo.")
	}
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, false, err
	}
	out := []FileVersion{}
	if !gitAvailable() {
		return out, false, nil
	}
	if !exists(filepath.Join(m.historyRepo(s.ID), "HEAD")) {
		return out, true, nil
	}
	l := gitLock(s.ID)
	l.Lock()
	defer l.Unlock()
	raw, err := m.git(s, nil, "log", "-n", "40", "--format=%H%x1f%an%x1f%ae%x1f%at%x1f%s", "--", rel)
	if err != nil {
		return out, true, nil
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		f := strings.Split(line, "\x1f")
		if len(f) < 5 {
			continue
		}
		who := strings.SplitN(f[2], "@", 2)[0]
		at, _ := strconv.ParseInt(f[3], 10, 64)
		txt, err := m.git(s, nil, "show", f[0]+":"+rel)
		if err != nil {
			continue // en esa versión el archivo tenía otro nombre o no existía
		}
		out = append(out, FileVersion{ID: f[0][:12], Who: who, Author: f[1], Msg: f[4], At: at * 1000, Text: string(txt)})
	}
	return out, true, nil
}
