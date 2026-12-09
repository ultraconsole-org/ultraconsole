package servers

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Registros del servidor: logs/*.log(.gz) y crash-reports/*.txt, tal como los deja el propio servidor.
// Solo se leen archivos de esas dos carpetas, con nombres simples y sin enlaces: no hay forma de pedir otro.

type LogFile struct {
	Name   string `json:"name"`
	Group  string `json:"group"` // logs, crash
	Size   int64  `json:"size"`
	At     int64  `json:"at"` // ms
	Errors int    `json:"errors"`
	Warns  int    `json:"warns"`
}

type LogText struct {
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated"`
}

const (
	logMaxFiles = 80
	logMaxRead  = 32 << 20 // lo que se descomprime como mucho de un .gz
	logMaxLines = 20000
)

var (
	logNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,120}$`)
	logLevel  = regexp.MustCompile(`^\[[0-9:]{8}(?:\s+(WARN|WARNING|ERROR|SEVERE|FATAL)\])?(?:\]?\s*\[[^\]]*/(WARN|ERROR|FATAL)\])?`)
	logCounts sync.Map // ruta|tamaño|fecha → [2]int
)

func logDirs(s *Server) map[string]string {
	return map[string]string{"logs": filepath.Join(s.Dir, "logs"), "crash": filepath.Join(s.Dir, "crash-reports")}
}

func logAllowed(group, name string) bool {
	if !logNameRe.MatchString(name) || strings.Contains(name, "..") {
		return false
	}
	if group == "crash" {
		return strings.HasSuffix(name, ".txt")
	}
	return group == "logs" && (strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".log.gz"))
}

// openLog abre un registro sin seguir enlaces y, si está comprimido, ya descomprimido.
func openLog(s *Server, group, name string, raw bool) (io.ReadCloser, os.FileInfo, error) {
	if !logAllowed(group, name) {
		return nil, nil, bad("name", "Ese registro no existe.")
	}
	path := filepath.Join(logDirs(s)[group], name)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, nil, bad("name", "Ese registro no existe.")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	if raw || !strings.HasSuffix(name, ".gz") {
		return f, fi, nil
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, nil, bad("name", "El archivo comprimido está dañado.")
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(z, logMaxRead), f}, fi, nil
}

func lineLevel(line string) string {
	m := logLevel.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	l := m[1] + m[2]
	switch {
	case strings.HasPrefix(l, "WARN"):
		return "warn"
	case l != "":
		return "error"
	}
	return "info"
}

func countLog(s *Server, group, name string, fi os.FileInfo) (int, int) {
	key := fmt.Sprintf("%s|%s|%d|%d", s.ID, filepath.Join(group, name), fi.Size(), fi.ModTime().UnixNano())
	if v, ok := logCounts.Load(key); ok {
		c := v.([2]int)
		return c[0], c[1]
	}
	r, _, err := openLog(s, group, name, false)
	if err != nil {
		return 0, 0
	}
	defer r.Close()
	errs, warns := 0, 0
	if group == "crash" {
		errs = 1
	} else {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			switch lineLevel(sc.Text()) {
			case "error":
				errs++
			case "warn":
				warns++
			}
		}
	}
	logCounts.Store(key, [2]int{errs, warns})
	return errs, warns
}

// Logs lista los registros, el más reciente primero.
func (m *Manager) Logs(ctx context.Context, id string) ([]LogFile, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []LogFile{}
	for group, dir := range logDirs(s) {
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if !e.Type().IsRegular() || !logAllowed(group, e.Name()) {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, LogFile{Name: e.Name(), Group: group, Size: fi.Size(), At: fi.ModTime().UnixMilli()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	if len(out) > logMaxFiles {
		out = out[:logMaxFiles]
	}
	for i := range out {
		f := &out[i]
		if fi, err := os.Lstat(filepath.Join(logDirs(s)[f.Group], f.Name)); err == nil {
			f.Errors, f.Warns = countLog(s, f.Group, f.Name, fi)
		}
	}
	return out, nil
}

// LogRead devuelve las líneas de un registro (las últimas logMaxLines si es muy largo).
func (m *Manager) LogRead(ctx context.Context, id, group, name string) (*LogText, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	r, _, err := openLog(s, group, name, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out := &LogText{Lines: []string{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out.Lines = append(out.Lines, sc.Text())
		if len(out.Lines) > logMaxLines*2 {
			out.Lines = append([]string(nil), out.Lines[len(out.Lines)-logMaxLines:]...)
			out.Truncated = true
		}
	}
	if len(out.Lines) > logMaxLines {
		out.Lines = out.Lines[len(out.Lines)-logMaxLines:]
		out.Truncated = true
	}
	return out, nil
}

// LogOpen abre el archivo tal cual, para descargarlo.
func (m *Manager) LogOpen(ctx context.Context, id, group, name string) (io.ReadCloser, os.FileInfo, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return openLog(s, group, name, true)
}
