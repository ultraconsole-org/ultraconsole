package servers

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ultraconsole/internal/mc"
)

// TPS y MSPT de los servidores que el panel soporta (Paper, Purpur, Folia y Spigot), sin plugins: cada
// tickEvery se escribe `tps` (y `mspt` en Paper y Purpur desde 1.15.2) en la consola y se lee la respuesta.
// Esas líneas quedan en latest.log, pero la consola del panel las oculta salvo que alguien haya escrito el
// comando a mano hace poco. Un jar propio no se consulta: su TPS se muestra como no disponible.

const tickEvery = 15 * time.Second

type tickStat struct {
	TPS  float64
	MSPT float64 // -1: el servidor no tiene el comando mspt
	At   time.Time
}

var (
	ticks     sync.Map // servidor → tickStat
	tickBusy  sync.Map // servidor → struct{}
	userTicks sync.Map // servidor → time.Time (última vez que alguien escribió tps o mspt)

	foliaTpsRe = regexp.MustCompile(`(?i)(?:lowest|median) region tps:\s*([\d.]+)`)
	msptHeadRe = regexp.MustCompile(`Server tick times`)
	msptValRe  = regexp.MustCompile(`([\d.]+)/[\d.]+/[\d.]+,\s*[\d.]+/[\d.]+/[\d.]+`)
	// Líneas que produce la consulta: se ocultan de la consola del panel.
	tickLineRe = regexp.MustCompile(`TPS from last|Server tick times|[\d.]+/[\d.]+/[\d.]+,\s*[\d.]+/[\d.]+/[\d.]+,|(?i)region tps:`)
)

// tickSupported: el software trae el comando tps.
func tickSupported(s *Server) bool {
	if s.Kind != "server" {
		return false
	}
	switch s.Software {
	case "paper", "purpur", "folia", "spigot":
		return true
	}
	return false
}

func hasMSPT(s *Server) bool {
	return (s.Software == "paper" || s.Software == "purpur") && mc.CompareVersions(s.Version, "1.15.2") >= 0
}

func plainLine(ln string) string {
	return codeRe.ReplaceAllString(ansiRe.ReplaceAllString(strings.TrimRight(ln, "\r"), ""), "")
}

func (m *Manager) tickLoop(ctx context.Context) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		views, err := m.Views(ctx)
		if err != nil {
			continue
		}
		for _, v := range views {
			s := v.Server
			if v.State != "online" || s.Control != "manage" || !tickSupported(s) {
				if v.State != "online" {
					ticks.Delete(s.ID)
				}
				continue
			}
			if _, busy := tickBusy.LoadOrStore(s.ID, struct{}{}); busy {
				continue
			}
			go func() {
				defer tickBusy.Delete(s.ID)
				m.pollTicks(s)
			}()
		}
	}
}

func (m *Manager) pollTicks(s *Server) {
	lines, ok := m.ask(s, "tps", regexp.MustCompile(tpsRe.String()+`|`+foliaTpsRe.String()+`|`+noCmdRe.String()), 6*time.Second)
	if !ok || len(lines) == 0 {
		return
	}
	ln := plainLine(lines[len(lines)-1])
	var tps float64
	if mm := tpsRe.FindStringSubmatch(ln); mm != nil {
		tps, _ = strconv.ParseFloat(strings.TrimSuffix(mm[1], "."), 64)
	} else if mm := foliaTpsRe.FindStringSubmatch(ln); mm != nil {
		tps, _ = strconv.ParseFloat(strings.TrimSuffix(mm[1], "."), 64)
	} else {
		return
	}
	if tps > 20 {
		tps = 20
	}
	mspt := -1.0
	if hasMSPT(s) {
		if out, ok := m.ask(s, "mspt", regexp.MustCompile(msptValRe.String()+`|`+noCmdRe.String()), 6*time.Second); ok && len(out) > 0 {
			if mm := msptValRe.FindStringSubmatch(plainLine(out[len(out)-1])); mm != nil {
				mspt, _ = strconv.ParseFloat(mm[1], 64)
			}
		}
	}
	ticks.Store(s.ID, tickStat{TPS: tps, MSPT: mspt, At: time.Now()})
}

// lastTicks devuelve la última lectura si es reciente.
func lastTicks(id string) (tickStat, bool) {
	v, ok := ticks.Load(id)
	if !ok {
		return tickStat{}, false
	}
	t := v.(tickStat)
	if time.Since(t.At) > 3*tickEvery {
		return tickStat{}, false
	}
	return t, true
}

// noteUserTicks recuerda que alguien escribió tps o mspt en la consola, para no ocultarle la respuesta.
func noteUserTicks(id, cmd string) {
	c := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	if i := strings.IndexByte(c, ':'); i >= 0 && !strings.Contains(c[:i], " ") {
		c = c[i+1:] // paper:tps, bukkit:tps…
	}
	if f := strings.Fields(c); len(f) > 0 && (f[0] == "tps" || f[0] == "mspt") {
		userTicks.Store(id, time.Now())
	}
}

// hideTickLines quita de la consola del panel las respuestas a las consultas automáticas.
func hideTickLines(id string, lines []string) []string {
	if v, ok := userTicks.Load(id); ok && time.Since(v.(time.Time)) < 20*time.Second {
		return lines
	}
	out := lines[:0]
	for _, l := range lines {
		// Las versiones viejas (1.8–1.12) dejan una línea vacía tras cada respuesta: tampoco se muestra.
		if p := plainLine(l); tickLineRe.MatchString(p) || strings.TrimSpace(p) == "" {
			continue
		}
		out = append(out, l)
	}
	return out
}
