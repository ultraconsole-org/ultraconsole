package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Lado del panel (sin privilegios): buscar, descargar y verificar. Instalar es un comando que ejecuta una persona.

const (
	checkEvery  = 6 * time.Hour
	maxManifest = 1 << 20
	maxBinary   = 300 << 20
)

type CheckResult struct {
	Checked   int64     `json:"checked"`
	Manifest  *Manifest `json:"manifest,omitempty"`
	Available bool      `json:"available"`
	Error     string    `json:"error,omitempty"`
}

// Staged es una versión descargada y verificada, lista para instalar con Command.
type Staged struct {
	Info    Info   `json:"info"`
	Dir     string `json:"dir"`
	Asset   string `json:"asset"`
	SHA256  string `json:"sha256"`
	Command string `json:"command"`
	At      int64  `json:"at"`
}

type Service struct {
	DataDir string
	Log     *slog.Logger
	// Auto dice si las actualizaciones automáticas están activas.
	Auto     func(ctx context.Context) bool
	Notify   func(ctx context.Context, title, body, key string)
	UA       string
	client   *http.Client
	mu       sync.Mutex
	last     *CheckResult
	running  bool
	progress *Status // descarga y verificación
}

func stagedPath(dataDir string) string { return filepath.Join(Dir(dataDir), "staged.json") }

// Command es lo que se ejecuta en la máquina del panel para instalar lo descargado en dir: el binario instalado
// lo copia a una carpeta de root y lo verifica; después el binario nuevo se instala como actualización.
func Command(dir, asset string) string {
	return fmt.Sprintf("sudo ultraconsole verify-update %s && sudo sh -c 'cd %s && chmod 700 %s && ./%s install'", dir, incomingDir(), asset, asset)
}

// Staged devuelve la versión descargada, si sigue ahí y es más nueva que la instalada.
func (s *Service) Staged() *Staged {
	b, err := os.ReadFile(stagedPath(s.DataDir))
	if err != nil {
		return nil
	}
	var st Staged
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(st.Dir, st.Asset)); err != nil || !Newer(st.Info, Current) {
		// Ya se instaló (o se borró): fuera.
		os.Remove(stagedPath(s.DataDir))
		os.RemoveAll(StagedDir(s.DataDir))
		return nil
	}
	return &st
}

func (s *Service) http() *http.Client {
	if s.client == nil {
		s.client = &http.Client{Timeout: 30 * time.Minute}
	}
	return s.client
}

func (s *Service) statePath() string { return filepath.Join(Dir(s.DataDir), "state.json") }

// Last es la última comprobación (guardada en disco para que sobreviva a los reinicios).
func (s *Service) Last() *CheckResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		if b, err := os.ReadFile(s.statePath()); err == nil {
			var c CheckResult
			if json.Unmarshal(b, &c) == nil {
				s.last = &c
			}
		}
	}
	if s.last != nil && s.last.Manifest != nil {
		// Si ya se instaló, deja de estar disponible.
		s.last.Available = Newer(s.last.Manifest.Info(), Current)
	}
	return s.last
}

func (s *Service) get(ctx context.Context, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UA)
	resp, err := s.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errors.New("todavía no hay versiones publicadas")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub respondió %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("respuesta demasiado grande")
	}
	return b, nil
}

func (s *Service) fetchManifest(ctx context.Context) ([]byte, string, *Manifest, error) {
	raw, err := s.get(ctx, ManifestURL, maxManifest)
	if err != nil {
		return nil, "", nil, err
	}
	sig, err := s.get(ctx, SignatureURL, 4096)
	if err != nil {
		return nil, "", nil, fmt.Errorf("firma: %w", err)
	}
	m, err := Verify(raw, string(sig))
	return raw, string(sig), m, err
}

// Check busca la última versión estable.
func (s *Service) Check(ctx context.Context) *CheckResult {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res := &CheckResult{Checked: time.Now().UnixMilli()}
	_, _, m, err := s.fetchManifest(ctx)
	if err != nil {
		res.Error = err.Error()
		if prev := s.Last(); prev != nil {
			res.Manifest = prev.Manifest
		}
	} else {
		res.Manifest = m
		res.Available = Newer(m.Info(), Current)
	}
	s.mu.Lock()
	s.last = res
	s.mu.Unlock()
	os.MkdirAll(Dir(s.DataDir), 0o755)
	writeJSON(s.statePath(), res, 0o644)
	return res
}

// Progress: lo que está pasando ahora (descarga y verificación aquí; después, lo que escribe el ayudante).
func (s *Service) Progress() (*Status, bool) {
	s.mu.Lock()
	p, running := s.progress, s.running
	s.mu.Unlock()
	if disk := ReadStatus(s.DataDir); disk != nil && (p == nil || disk.Started >= p.Started) {
		return disk, running || !disk.Done
	}
	return p, running
}

func (s *Service) setProgress(p *Status) {
	s.mu.Lock()
	s.progress = p
	s.mu.Unlock()
	WriteStatus(s.DataDir, p)
}

// Start descarga la última versión y la verifica. Vuelve enseguida; el progreso se lee con Progress.
func (s *Service) Start(ctx context.Context, by string) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errors.New("ya hay una descarga en curso")
	}
	s.running = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}()
		if _, err := s.stage(context.WithoutCancel(ctx), by); err != nil && s.Log != nil {
			s.Log.Warn("descarga de actualización", "err", err)
		}
	}()
	return nil
}

func (s *Service) stage(ctx context.Context, by string) (*Staged, error) {
	p := &Status{ID: fmt.Sprint(now()), Kind: "download", From: Current, Steps: DownloadSteps(), By: by, Started: now()}
	fail := func(err error) (*Staged, error) {
		p.Done, p.Error, p.Finished = true, err.Error(), now()
		for i := range p.Steps {
			if p.Steps[i].State == "running" {
				p.Steps[i].State = "failed"
			}
		}
		s.setProgress(p)
		return nil, err
	}
	p.Set("download", "running", "Leyendo el manifiesto")
	s.setProgress(p)
	raw, sig, m, err := s.fetchManifest(ctx)
	if err != nil {
		return fail(err)
	}
	p.To = m.Info()
	if !Newer(p.To, Current) {
		return fail(fmt.Errorf("ya tienes la última versión (%s)", Current))
	}
	if st := s.Staged(); st != nil && st.Info == p.To {
		p.Set("download", "ok", "ya estaba descargada")
		p.Set("verify", "ok", "Firma Ed25519 válida · SHA-256 coincide")
		p.Done, p.OK, p.Finished = true, true, now()
		s.setProgress(p)
		return st, nil
	}
	dir := filepath.Join(StagedDir(s.DataDir), fmt.Sprintf("%s-b%d", m.Version, m.Build))
	os.Remove(stagedPath(s.DataDir))
	os.RemoveAll(StagedDir(s.DataDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json.sig"), []byte(sig), 0o644); err != nil {
		return fail(err)
	}
	// Primero el binario de esta máquina; el de la otra arquitectura es para los agentes.
	mine := ArchAsset()
	keys := []string{mine}
	for k := range m.Assets {
		if k != mine {
			keys = append(keys, k)
		}
	}
	if _, ok := m.Assets[mine]; !ok {
		return fail(fmt.Errorf("esta versión no trae binario para %s", runtime.GOARCH))
	}
	var total, done int64
	for _, k := range keys {
		total += m.Assets[k].Size
	}
	for _, k := range keys {
		a := m.Assets[k]
		if a.Size > maxBinary {
			return fail(errors.New("binario demasiado grande"))
		}
		if err := s.download(ctx, a, filepath.Join(dir, a.Name), func(n int64) {
			p.Progress("download", float64(done+n)/float64(max(total, 1)), fmt.Sprintf("%s · %.1f de %.1f MB", a.Name, float64(done+n)/1e6, float64(total)/1e6))
			s.setProgress(p)
		}); err != nil {
			if k != mine {
				os.Remove(filepath.Join(dir, a.Name))
				continue // sin el de la otra arquitectura igual se actualiza esta máquina
			}
			return fail(err)
		}
		done += a.Size
	}
	p.Set("download", "ok", fmt.Sprintf("%.1f MB", float64(done)/1e6))
	p.Set("verify", "running", "")
	s.setProgress(p)
	if _, _, err := VerifyStaged(dir); err != nil {
		os.RemoveAll(dir)
		return fail(err)
	}
	p.Set("verify", "ok", "Firma Ed25519 válida · SHA-256 coincide")
	a := m.Assets[mine]
	st := &Staged{Info: m.Info(), Dir: dir, Asset: a.Name, SHA256: a.SHA256, Command: Command(dir, a.Name), At: now()}
	if err := writeJSON(stagedPath(s.DataDir), st, 0o644); err != nil {
		return fail(err)
	}
	p.Done, p.OK, p.Finished = true, true, now()
	s.setProgress(p)
	return st, nil
}

func (s *Service) download(ctx context.Context, a Asset, dst string, tick func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", s.UA)
	resp, err := s.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("descarga de %s: GitHub respondió %d", a.Name, resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	var n int64
	last := time.Now()
	buf := make([]byte, 256<<10)
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			if n+int64(k) > a.Size {
				f.Close()
				return errors.New("llegó más de lo que dice el manifiesto")
			}
			if _, err := f.Write(buf[:k]); err != nil {
				f.Close()
				return err
			}
			n += int64(k)
			if time.Since(last) > 400*time.Millisecond {
				last = time.Now()
				tick(n)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	return f.Close()
}

// Loop revisa cada 6 horas. Con las descargas automáticas activas, descarga y verifica la versión nueva; en
// los dos casos avisa una vez por versión.
func (s *Service) Loop(ctx context.Context) {
	s.Staged() // limpia lo que ya se instaló
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		res := s.Check(ctx)
		if res.Available && res.Manifest != nil {
			m := res.Manifest
			key := fmt.Sprintf("update:%s:%d", m.Version, m.Build)
			body := "Está en Ajustes del panel → Actualizaciones."
			ready := false
			if s.Auto != nil && s.Auto(ctx) && !s.isRunning() {
				s.mu.Lock()
				s.running = true
				s.mu.Unlock()
				_, err := s.stage(ctx, "descarga automática")
				s.mu.Lock()
				s.running = false
				s.mu.Unlock()
				ready = err == nil
			}
			if ready {
				body = "Ya está descargada y verificada. El comando para instalarla está en Ajustes del panel → Actualizaciones."
			}
			if len(m.Breaking) > 0 {
				body += " Trae cambios que requieren atención."
			}
			if s.Notify != nil {
				s.Notify(ctx, fmt.Sprintf("UltraConsole %s disponible", m.Info()), body, key)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}
