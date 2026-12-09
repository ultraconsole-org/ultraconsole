package servers

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Registro del recolector de memoria (GC) de Java: con él Salud muestra el heap real, las pausas y si la
// memoria sube sin bajar. Java lo escribe solo al recolectar (una línea cada vez) en .ultraconsole/, con
// rotación: como mucho 3 archivos de 5 MB. Los flags cambian con la versión de Java y un flag que la versión
// no conoce impide arrancar, así que solo se ponen cuando se sabe qué Java usa el servidor.

const gcLogName = "gc.log"

func gcLogPath(s *Server) string { return filepath.Join(s.Dir, metaDir, gcLogName) }

func gcLogFlags(s *Server) []string {
	p := gcLogPath(s)
	if s.Java <= 0 || strings.ContainsAny(p, "\":,=\n") {
		return nil
	}
	if s.Java < 9 {
		return []string{"-Xloggc:" + p, "-XX:+PrintGCDateStamps", "-XX:+UseGCLogFileRotation", "-XX:NumberOfGCLogFiles=3", "-XX:GCLogFileSize=5M"}
	}
	file := p
	if strings.Contains(p, " ") {
		file = `"` + p + `"`
	}
	out := []string{"-Xlog:gc:file=" + file + ":time,uptime:filecount=3,filesize=5242880"}
	if s.Java >= 17 {
		out = append(out, "-Xlog:async") // la línea se escribe en segundo plano, fuera de la pausa
	}
	return out
}

var (
	// Java 9+: [2026-12-07T10:00:00.123+0000][12.345s] GC(5) Pause Young (Normal) (G1 Evacuation Pause) 245M->80M(1024M) 4.123ms
	gcNewRe = regexp.MustCompile(`^\[([^\]]+)\]\[[\d.]+s\] GC\(\d+\) (Pause [^0-9]*?) (\d+)([KMG])->(\d+)([KMG])\((\d+)([KMG])\) ([\d.]+)ms`)
	// Java 8: 2026-12-07T10:00:00.123+0000: 12.345: [GC pause (G1 Evacuation Pause) (young) 245M->80M(1024M), 0.0041230 secs]
	gcOldRe = regexp.MustCompile(`^(\S+): [\d.]+: \[(Full GC|GC)[^\]]*? (\d+)([KMG])->(\d+)([KMG])\((\d+)([KMG])\), ([\d.]+) secs\]`)
)

const gcTimeLayout = "2006-01-02T15:04:05.000-0700"

type gcPoint struct {
	At     int64   `json:"at"`
	Before float64 `json:"before"` // MB
	After  float64 `json:"after"`  // MB
	Total  float64 `json:"total"`  // MB
	Pause  float64 `json:"pause"`  // ms
	Full   bool    `json:"full,omitempty"`
}

// GCStats es lo que Salud muestra. State: on (midiendo), restart (falta reiniciar para empezar), off
// (servidor apagado), unsupported (no se sabe qué Java usa).
type GCStats struct {
	State     string    `json:"state"`
	HeapMB    float64   `json:"heapMB"`    // ocupado después de la última recolección
	MaxMB     float64   `json:"maxMB"`     // heap reservado
	PeakMB    float64   `json:"peakMB"`    // ocupado antes de la última recolección
	Pauses    int       `json:"pauses"`    // en la última hora
	AvgPause  float64   `json:"avgPause"`  // ms, última hora
	MaxPause  float64   `json:"maxPause"`  // ms, última hora
	Full      int       `json:"full"`      // recolecciones completas en la última hora
	Hours     float64   `json:"hours"`     // horas con datos del proceso actual
	GrowthPct float64   `json:"growthPct"` // cuánto subió el mínimo tras recolectar (en % del heap) en el proceso actual
	Heap24    []float64 `json:"heap24"`    // mínimo tras recolectar por media hora, últimas 24 h (-1 = sin datos)
	Pause24   []float64 `json:"pause24"`   // pausa más larga por media hora, últimas 24 h (-1 = sin datos)
	Since     int64     `json:"since"`     // primera lectura del proceso actual
}

func sizeMB(n, unit string) float64 {
	v, _ := strconv.ParseFloat(n, 64)
	switch unit {
	case "K":
		return v / 1024
	case "G":
		return v * 1024
	}
	return v
}

func parseGCLine(ln string) (gcPoint, bool) {
	if m := gcNewRe.FindStringSubmatch(ln); m != nil {
		t, err := time.Parse(gcTimeLayout, m[1])
		if err != nil {
			return gcPoint{}, false
		}
		ms, _ := strconv.ParseFloat(m[9], 64)
		return gcPoint{At: t.UnixMilli(), Before: sizeMB(m[3], m[4]), After: sizeMB(m[5], m[6]), Total: sizeMB(m[7], m[8]), Pause: ms, Full: strings.Contains(m[2], "Full")}, true
	}
	if m := gcOldRe.FindStringSubmatch(ln); m != nil {
		t, err := time.Parse(gcTimeLayout, m[1])
		if err != nil {
			return gcPoint{}, false
		}
		secs, _ := strconv.ParseFloat(m[9], 64)
		return gcPoint{At: t.UnixMilli(), Before: sizeMB(m[3], m[4]), After: sizeMB(m[5], m[6]), Total: sizeMB(m[7], m[8]), Pause: secs * 1000, Full: m[2] == "Full GC"}, true
	}
	return gcPoint{}, false
}

// readGCPoints lee el final de los archivos del registro (el actual y los rotados más nuevos).
func readGCPoints(s *Server, since time.Time) []gcPoint {
	dir := filepath.Join(s.Dir, metaDir)
	ents, _ := os.ReadDir(dir)
	type f struct {
		path string
		mod  time.Time
	}
	var files []f
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), gcLogName) {
			continue
		}
		if i, err := e.Info(); err == nil && i.ModTime().After(since) {
			files = append(files, f{filepath.Join(dir, e.Name()), i.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > 2 {
		files = files[:2]
	}
	var pts []gcPoint
	cut := since.UnixMilli()
	for _, fl := range files {
		fh, err := os.Open(fl.path)
		if err != nil {
			continue
		}
		st, _ := fh.Stat()
		const max = 2 << 20
		if st != nil && st.Size() > max {
			fh.Seek(st.Size()-max, io.SeekStart)
		}
		b, _ := io.ReadAll(io.LimitReader(fh, max))
		fh.Close()
		for _, ln := range bytes.Split(b, []byte("\n")) {
			if p, ok := parseGCLine(strings.TrimRight(string(ln), "\r")); ok && p.At >= cut {
				pts = append(pts, p)
			}
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].At < pts[j].At })
	return pts
}

// runningWithGCLog: el proceso que corre ahora arrancó con el registro.
func runningWithGCLog(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return err == nil && bytes.Contains(b, []byte(gcLogName))
}

func (m *Manager) GCStats(ctx context.Context, id string) (*GCStats, error) {
	v, err := m.View(ctx, id)
	if err != nil {
		return nil, err
	}
	s := v.Server
	out := &GCStats{Heap24: []float64{}, Pause24: []float64{}}
	switch {
	case s.Control != "manage" || len(gcLogFlags(s)) == 0:
		out.State = "unsupported"
		return out, nil
	case v.State == "offline":
		out.State = "off"
	case v.PID > 0 && !runningWithGCLog(v.PID):
		out.State = "restart"
		return out, nil
	default:
		out.State = "on"
	}
	now := time.Now()
	pts := readGCPoints(s, now.Add(-24*time.Hour))
	// Medias horas de las últimas 24 h.
	const slots = 48
	slot := int64(30 * time.Minute / time.Millisecond)
	start := now.UnixMilli() - slots*slot
	heap := make([]float64, slots)
	pause := make([]float64, slots)
	for i := range heap {
		heap[i], pause[i] = -1, -1
	}
	for _, p := range pts {
		i := int((p.At - start) / slot)
		if i < 0 || i >= slots {
			continue
		}
		if heap[i] < 0 || p.After < heap[i] {
			heap[i] = p.After
		}
		if p.Pause > pause[i] {
			pause[i] = p.Pause
		}
	}
	out.Heap24, out.Pause24 = heap, pause
	if len(pts) == 0 {
		return out, nil
	}
	last := pts[len(pts)-1]
	out.HeapMB, out.MaxMB, out.PeakMB = last.After, last.Total, last.Before
	hour := now.Add(-time.Hour).UnixMilli()
	var sum float64
	for _, p := range pts {
		if p.At < hour {
			continue
		}
		out.Pauses++
		sum += p.Pause
		if p.Pause > out.MaxPause {
			out.MaxPause = p.Pause
		}
		if p.Full {
			out.Full++
		}
	}
	if out.Pauses > 0 {
		out.AvgPause = sum / float64(out.Pauses)
	}
	// Del proceso actual: lo que queda tras recolectar al principio (pasada la primera media hora, que es
	// de carga) frente a la última hora. Si sube mucho y no baja, algo retiene memoria.
	var cur []gcPoint
	procStart := int64(0)
	if v.Since > 0 {
		procStart = v.Since
	}
	for _, p := range pts {
		if p.At >= procStart {
			cur = append(cur, p)
		}
	}
	if len(cur) > 0 {
		out.Since = cur[0].At
		out.Hours = float64(cur[len(cur)-1].At-cur[0].At) / 3.6e6
	}
	if out.Hours >= 3 && last.Total > 0 {
		minIn := func(from, to int64) float64 {
			v := -1.0
			for _, p := range cur {
				if p.At >= from && p.At < to && (v < 0 || p.After < v) {
					v = p.After
				}
			}
			return v
		}
		base := minIn(cur[0].At+slot, cur[0].At+3*slot)
		recent := minIn(now.Add(-time.Hour).UnixMilli(), now.UnixMilli()+1)
		if base >= 0 && recent >= 0 {
			out.GrowthPct = (recent - base) / last.Total * 100
		}
	}
	return out, nil
}
