// Package updater busca, verifica e instala versiones nuevas de UltraConsole.
//
// Cada versión se publica en GitHub con un manifiesto (manifest.json) firmado con Ed25519. La clave pública va
// dentro del binario, así que el panel no confía en que algo venga de GitHub: solo instala un binario si la
// firma del manifiesto es válida y el SHA-256 del archivo coincide con el que el manifiesto declara.
//
// El panel corre sin privilegios y nunca instala: descarga y verifica la versión nueva en <data_dir>/updates y
// muestra el comando para instalarla. Ese comando lo ejecuta una persona con sudo: el binario instalado vuelve a
// verificar todo en una carpeta de root (verify-update) y después el binario nuevo se instala como una
// actualización (install), que respalda binario, configuración y base de datos, reemplaza el binario, reinicia
// el panel y, si no arranca, vuelve solo a la versión anterior.
package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Repo es el repositorio público de donde salen las versiones.
const Repo = "ultraconsole-org/ultraconsole"

// PublicKey verifica la firma de los manifiestos (Ed25519, base64). La privada solo existe como secreto de
// GitHub Actions.
const PublicKey = "uSlqXGL5WsTNzfVsPbbS+XpHfPT39RKdox/A7t69Guk="

var (
	ManifestURL  = "https://github.com/" + Repo + "/releases/latest/download/manifest.json"
	SignatureURL = ManifestURL + ".sig"
)

// Info describe un binario: se fija al compilar (-ldflags -X main.version=… main.build=… …).
type Info struct {
	Version string `json:"version"`
	Build   int    `json:"build"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
}

// Current es este binario.
var Current Info

func SetCurrent(version, build, commit, date string) {
	b, _ := strconv.Atoi(build)
	Current = Info{Version: version, Build: b, Commit: commit, Date: date}
}

// Dev: compilado a mano, sin número de compilación. No se actualiza solo.
func (i Info) Dev() bool { return i.Build == 0 }

func (i Info) String() string {
	if i.Build == 0 {
		return i.Version
	}
	return fmt.Sprintf("%s (compilación %d)", i.Version, i.Build)
}

// Newer dice si a es posterior a b: primero la versión (x.y.z), y con la misma versión, la compilación.
func Newer(a, b Info) bool {
	if c := compare(a.Version, b.Version); c != 0 {
		return c > 0
	}
	return a.Build > b.Build
}

func compare(a, b string) int {
	pa, pb := nums(a), nums(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func nums(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

/* ---------- Manifiesto ---------- */

type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Change struct {
	Type string `json:"type"` // security, feature, fix, perf, breaking, other
	Text string `json:"text"`
	PR   int    `json:"pr,omitempty"`
}

// Check es el resultado de una revisión hecha en el build (govulncheck, Trivy, atestación…).
type Check struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // ok, warn, fail, skipped
	Summary string `json:"summary"`
	URL     string `json:"url,omitempty"`
	Report  string `json:"report,omitempty"` // archivo del release con el informe completo
}

type Manifest struct {
	Schema      int              `json:"schema"`
	Version     string           `json:"version"`
	Build       int              `json:"build"`
	Commit      string           `json:"commit"`
	Date        string           `json:"date"`
	Channel     string           `json:"channel"`
	ReleaseURL  string           `json:"releaseUrl"`
	RunURL      string           `json:"runUrl,omitempty"`
	Attestation string           `json:"attestation,omitempty"`
	Breaking    []string         `json:"breaking,omitempty"`
	Changes     []Change         `json:"changes"`
	Notes       string           `json:"notes,omitempty"`
	Assets      map[string]Asset `json:"assets"` // linux-amd64, linux-arm64
	Checks      []Check          `json:"checks,omitempty"`
}

func (m *Manifest) Info() Info {
	return Info{Version: m.Version, Build: m.Build, Commit: m.Commit, Date: m.Date}
}

// Verify comprueba la firma del manifiesto y lo lee.
func Verify(raw []byte, sigB64 string) (*Manifest, error) {
	pub, err := base64.StdEncoding.DecodeString(PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("clave pública inválida en este binario")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, errors.New("la firma del manifiesto está dañada")
	}
	if !ed25519.Verify(pub, raw, sig) {
		return nil, errors.New("la firma del manifiesto no es válida: no se instala")
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("manifiesto ilegible: %w", err)
	}
	if m.Schema != 1 || m.Version == "" || m.Build <= 0 || len(m.Assets) == 0 {
		return nil, errors.New("manifiesto incompleto")
	}
	for k, a := range m.Assets {
		if len(a.SHA256) != 64 || a.Size <= 0 || !validName(a.Name) {
			return nil, fmt.Errorf("manifiesto: el archivo %s no trae un SHA-256 válido", k)
		}
	}
	return &m, nil
}

// Sign firma un manifiesto (lo usa la herramienta de publicación).
func Sign(raw []byte, seedB64 string) (string, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(seedB64))
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", errors.New("clave privada inválida")
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), raw)), nil
}

func validName(n string) bool {
	if n == "" || len(n) > 100 || strings.HasPrefix(n, ".") {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// FileSHA256 calcula el SHA-256 de un archivo.
func FileSHA256(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

/* ---------- Archivos compartidos entre el panel y el instalador ---------- */

// Dir: <data_dir>/updates. El panel descarga en staged; el instalador (root) escribe estado e historial, que el
// panel lee. Los respaldos quedan solo para root.
func Dir(dataDir string) string       { return filepath.Join(dataDir, "updates") }
func StagedDir(dataDir string) string { return filepath.Join(Dir(dataDir), "staged") }

// BackupsDir es de root (0700), fuera de la carpeta del panel: un panel comprometido no puede cambiar un
// respaldo para que la vuelta atrás instale otra cosa.
func BackupsDir(string) string         { return "/var/backups/ultraconsole" }
func incomingDir() string              { return "/var/backups/ultraconsole/incoming" }
func statusPath(dataDir string) string { return filepath.Join(Dir(dataDir), "status.json") }
func historyPath(dataDir string) string {
	return filepath.Join(Dir(dataDir), "history.json")
}

type Step struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	State  string  `json:"state"` // pending, running, ok, failed, skipped
	Detail string  `json:"detail,omitempty"`
	Frac   float64 `json:"frac,omitempty"`
}

// Status es el progreso de la última actualización o vuelta atrás.
type Status struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // update, rollback
	From     Info   `json:"from"`
	To       Info   `json:"to"`
	Steps    []Step `json:"steps"`
	Done     bool   `json:"done"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	By       string `json:"by,omitempty"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished,omitempty"`
}

func (s *Status) step(key string) *Step {
	for i := range s.Steps {
		if s.Steps[i].Key == key {
			return &s.Steps[i]
		}
	}
	return nil
}

func (s *Status) Set(key, state, detail string) {
	if st := s.step(key); st != nil {
		st.State, st.Detail = state, detail
		if state == "ok" {
			st.Frac = 1
		}
	}
}

func (s *Status) Progress(key string, frac float64, detail string) {
	if st := s.step(key); st != nil {
		st.State, st.Frac, st.Detail = "running", frac, detail
	}
}

// DownloadSteps: lo que hace el panel. InstallSteps: lo que hace el instalador cuando el usuario lo ejecuta.
func DownloadSteps() []Step {
	return []Step{
		{Key: "download", Label: "Descarga", State: "pending"},
		{Key: "verify", Label: "Firma y SHA-256", State: "pending"},
	}
}

func InstallSteps() []Step {
	return []Step{
		{Key: "backup", Label: "Respaldo de binario, configuración y base de datos", State: "pending"},
		{Key: "install", Label: "Instalación del binario", State: "pending"},
		{Key: "restart", Label: "Reinicio del panel", State: "pending"},
	}
}

func RollbackSteps() []Step {
	return []Step{
		{Key: "backup", Label: "Respaldo del estado actual", State: "pending"},
		{Key: "install", Label: "Restauración de la versión anterior", State: "pending"},
		{Key: "restart", Label: "Reinicio del panel", State: "pending"},
	}
}

// writeJSON escribe con un archivo temporal y lo renombra: nunca queda un archivo a medias.
func writeJSON(p string, v any, mode os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func WriteStatus(dataDir string, s *Status) error {
	os.MkdirAll(Dir(dataDir), 0o755)
	return writeJSON(statusPath(dataDir), s, 0o644)
}

func ReadStatus(dataDir string) *Status {
	b, err := os.ReadFile(statusPath(dataDir))
	if err != nil {
		return nil
	}
	var s Status
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	return &s
}

// Entry es una línea del historial. Backup es el respaldo al que se puede volver.
type Entry struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	From     Info      `json:"from"`
	To       Info      `json:"to"`
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	By       string    `json:"by,omitempty"`
	At       int64     `json:"at"`
	Backup   string    `json:"backup,omitempty"`
	Manifest *Manifest `json:"manifest,omitempty"`
}

func ReadHistory(dataDir string) []Entry {
	b, err := os.ReadFile(historyPath(dataDir))
	if err != nil {
		return []Entry{}
	}
	var out []Entry
	if json.Unmarshal(b, &out) != nil {
		return []Entry{}
	}
	return out
}

func appendHistory(dataDir string, e Entry) error {
	list := append([]Entry{e}, ReadHistory(dataDir)...)
	if len(list) > 50 {
		list = list[:50]
	}
	return writeJSON(historyPath(dataDir), list, 0o644)
}

func now() int64 { return time.Now().UnixMilli() }
