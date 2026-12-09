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
	"sync"
	"time"
)

// Lado del panel (sin privilegios): solo busca versiones nuevas y avisa. Descargar e instalar lo hace una persona
// con los dos comandos que muestra el panel.

const (
	checkEvery  = 6 * time.Hour
	maxManifest = 1 << 20
)

type CheckResult struct {
	Checked   int64     `json:"checked"`
	Manifest  *Manifest `json:"manifest,omitempty"`
	Available bool      `json:"available"`
	Error     string    `json:"error,omitempty"`
}

// Commands son los dos pasos para instalar una versión en una máquina de arquitectura arch (amd64, arm64).
type Commands struct {
	Arch     string `json:"arch"`
	Asset    string `json:"asset"`
	SHA256   string `json:"sha256"`
	Download string `json:"download"`
	Install  string `json:"install"`
}

// CommandsFor arma los comandos con la URL del binario que declara el manifiesto firmado. Sin binario para esa
// arquitectura devuelve nil.
func CommandsFor(m *Manifest, arch string) *Commands {
	if m == nil {
		return nil
	}
	a, ok := m.Assets["linux-"+arch]
	if !ok || a.URL == "" {
		return nil
	}
	return &Commands{
		Arch:     arch,
		Asset:    a.Name,
		SHA256:   a.SHA256,
		Download: "curl -fLo uc " + a.URL,
		Install:  "chmod +x uc && sudo ./uc install",
	}
}

type Service struct {
	DataDir string
	Log     *slog.Logger
	Notify  func(ctx context.Context, title, body, key string)
	UA      string
	mu      sync.Mutex
	last    *CheckResult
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

func get(ctx context.Context, ua, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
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

// FetchManifest baja el manifiesto de la última versión estable y verifica su firma.
func FetchManifest(ctx context.Context, ua string) (*Manifest, error) {
	raw, err := get(ctx, ua, ManifestURL, maxManifest)
	if err != nil {
		return nil, err
	}
	sig, err := get(ctx, ua, SignatureURL, 4096)
	if err != nil {
		return nil, fmt.Errorf("firma: %w", err)
	}
	return Verify(raw, string(sig))
}

// Check busca la última versión estable.
func (s *Service) Check(ctx context.Context) *CheckResult {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res := &CheckResult{Checked: time.Now().UnixMilli()}
	m, err := FetchManifest(ctx, s.UA)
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

// Fresh devuelve la última comprobación y, si tiene más de 10 minutos, busca de nuevo: lo que se muestra
// apunta siempre a la versión publicada más reciente, aunque se hayan publicado varias desde la anterior.
func (s *Service) Fresh(ctx context.Context) *CheckResult {
	if l := s.Last(); l != nil && l.Error == "" && time.Since(time.UnixMilli(l.Checked)) < 10*time.Minute {
		return l
	}
	return s.Check(ctx)
}

// Progress es lo último que escribió el instalador (actualización o vuelta atrás).
func (s *Service) Progress() *Status { return ReadStatus(s.DataDir) }

// Loop revisa cada 6 horas y avisa una vez por versión.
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
		if res.Available && res.Manifest != nil && s.Notify != nil {
			m := res.Manifest
			body := "Los pasos para instalarla están en Ajustes del panel → Actualizaciones."
			if len(m.Breaking) > 0 {
				body += " Trae cambios que requieren atención."
			}
			s.Notify(ctx, fmt.Sprintf("UltraConsole %s disponible", m.Info()), body, fmt.Sprintf("update:%s:%d", m.Version, m.Build))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
