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

// Lado del panel (sin privilegios): buscar, descargar y verificar. La instalación la hace el ayudante root.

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

type Service struct {
	DataDir string
	Log     *slog.Logger
	// Auto dice si las actualizaciones automáticas están activas.
	Auto func(ctx context.Context) bool
	// Install le pide al ayudante root que instale lo preparado en dir (o que vuelva a un respaldo).
	Install  func(ctx context.Context, op, arg, by string) error
	Notify   func(ctx context.Context, title, body, key string)
	UA       string
	client   *http.Client
	mu       sync.Mutex
	last     *CheckResult
	running  bool
	progress *Status // descarga y verificación, antes de pasarle la posta al ayudante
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

// Start descarga la última versión, la verifica y se la pasa al ayudante. Vuelve enseguida; el progreso se
// lee con Progress.
func (s *Service) Start(ctx context.Context, by string) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errors.New("ya hay una actualización en curso")
	}
	s.running = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}()
		if err := s.stage(context.WithoutCancel(ctx), by); err != nil && s.Log != nil {
			s.Log.Warn("actualización", "err", err)
		}
	}()
	return nil
}

func (s *Service) stage(ctx context.Context, by string) error {
	p := &Status{ID: fmt.Sprint(now()), Kind: "update", From: Current, Steps: UpdateSteps(), By: by, Started: now()}
	fail := func(err error) error {
		p.Done, p.Error, p.Finished = true, err.Error(), now()
		for i := range p.Steps {
			if p.Steps[i].State == "running" {
				p.Steps[i].State = "failed"
			}
		}
		s.setProgress(p)
		return err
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
	dir := filepath.Join(StagedDir(s.DataDir), fmt.Sprintf("%s-b%d", m.Version, m.Build))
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
	keys := []string{"linux-" + runtime.GOARCH}
	for k := range m.Assets {
		if k != keys[0] {
			keys = append(keys, k)
		}
	}
	var total, done int64
	for _, k := range keys {
		total += m.Assets[k].Size
	}
	for _, k := range keys {
		a, ok := m.Assets[k]
		if !ok {
			return fail(fmt.Errorf("esta versión no trae binario para %s", runtime.GOARCH))
		}
		if a.Size > maxBinary {
			return fail(errors.New("binario demasiado grande"))
		}
		if err := s.download(ctx, a, filepath.Join(dir, a.Name), func(n int64) {
			p.Progress("download", float64(done+n)/float64(max(total, 1)), fmt.Sprintf("%s · %.1f de %.1f MB", a.Name, float64(done+n)/1e6, float64(total)/1e6))
			s.setProgress(p)
		}); err != nil {
			if k != keys[0] {
				os.Remove(filepath.Join(dir, a.Name))
				continue // sin el de la otra arquitectura, igual se actualiza esta máquina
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
	p.Set("backup", "running", "Esperando al ayudante root")
	s.setProgress(p)
	if err := s.Install(ctx, "update", dir, by); err != nil {
		return fail(err)
	}
	return nil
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

// Rollback le pide al ayudante volver al respaldo id.
func (s *Service) Rollback(ctx context.Context, id, by string) error {
	if _, err := BackupInfoPublic(s.DataDir, id); err != nil {
		return err
	}
	return s.Install(ctx, "rollback", id, by)
}

// BackupInfoPublic: el panel no puede leer los respaldos (son de root); valida el id contra el historial.
func BackupInfoPublic(dataDir, id string) (Info, error) {
	if !backupID.MatchString(id) {
		return Info{}, errors.New("respaldo no válido")
	}
	for _, e := range ReadHistory(dataDir) {
		if e.OK && e.Backup == id {
			return e.From, nil
		}
	}
	return Info{}, errors.New("ese respaldo no está en el historial")
}

// Loop revisa cada 6 horas. Avisa una vez por versión nueva y, con las automáticas activas, la instala.
func (s *Service) Loop(ctx context.Context) {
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
			auto := s.Auto != nil && s.Auto(ctx) && !Current.Dev()
			if s.Notify != nil {
				body := "Se instala sola en los próximos minutos."
				if !auto {
					body = "Instálala desde Ajustes del panel → Actualizaciones."
				}
				if len(m.Breaking) > 0 {
					body += " Trae cambios que requieren atención."
				}
				s.Notify(ctx, fmt.Sprintf("UltraConsole %s disponible", m.Info()), body, fmt.Sprintf("update:%s:%d", m.Version, m.Build))
			}
			// Con cambios que rompen compatibilidad no se instala sola: la decide alguien.
			if auto && len(m.Breaking) == 0 {
				s.Start(ctx, "actualización automática")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
