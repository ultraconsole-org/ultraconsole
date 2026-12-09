package servers

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Velocity y BungeeCord no mandan los nombres en el ping (solo cuántos hay), así que los jugadores del proxy se
// leen de su consola desde el último arranque: quién entra, a qué servidor pasa y quién se va.

var (
	velJoinRe   = regexp.MustCompile(`\[connected player\] (\w{1,16}) \([^)]*\) has connected`)
	velQuitRe   = regexp.MustCompile(`\[connected player\] (\w{1,16}) \([^)]*\) has disconnected`)
	velServerRe = regexp.MustCompile(`\[server connection\] (\w{1,16}) -> (\S+) has connected`)
	velLeftRe   = regexp.MustCompile(`\[server connection\] (\w{1,16}) -> (\S+) has disconnected`)
	bunServerRe = regexp.MustCompile(`\[(\w{1,16})(?:\|[^\]]*)?\] <-> ServerConnector \[([^\]]+)\] has connected`)
	bunQuitRe   = regexp.MustCompile(`\[(\w{1,16})(?:\|[^\]]*)?\] -> UpstreamBridge has disconnected`)
)

type proxyRoster struct {
	size  int64
	mod   time.Time
	names []string
	where map[string]string
}

var rosters sync.Map // servidor → proxyRoster

// proxyPlayers devuelve los conectados al proxy y en qué servidor de la red está cada uno.
func proxyPlayers(s *Server) ([]string, map[string]string) {
	path := ConsoleLog(s.Dir)
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil
	}
	if r, ok := rosters.Load(s.ID); ok {
		if c := r.(proxyRoster); c.size == st.Size() && c.mod.Equal(st.ModTime()) {
			return c.names, c.where
		}
	}
	tail := tailText(path, 2<<20)
	if i := strings.LastIndex(tail, "[UltraConsole] Arrancando"); i >= 0 {
		tail = tail[i:]
	}
	online := map[string]string{} // nombre → servidor ("" mientras cambia)
	var order []string
	join := func(n string) {
		if _, ok := online[n]; !ok {
			order = append(order, n)
		}
		if _, ok := online[n]; !ok {
			online[n] = ""
		}
	}
	for _, ln := range strings.Split(tail, "\n") {
		if !strings.Contains(ln, "connect") {
			continue
		}
		ln = plainLine(ln)
		switch {
		case velJoinRe.MatchString(ln):
			join(velJoinRe.FindStringSubmatch(ln)[1])
		case velQuitRe.MatchString(ln):
			delete(online, velQuitRe.FindStringSubmatch(ln)[1])
		case velServerRe.MatchString(ln):
			m := velServerRe.FindStringSubmatch(ln)
			join(m[1])
			online[m[1]] = m[2]
		case velLeftRe.MatchString(ln):
			m := velLeftRe.FindStringSubmatch(ln)
			if online[m[1]] == m[2] {
				online[m[1]] = ""
			}
		case bunServerRe.MatchString(ln):
			m := bunServerRe.FindStringSubmatch(ln)
			join(m[1])
			online[m[1]] = m[2]
		case bunQuitRe.MatchString(ln):
			delete(online, bunQuitRe.FindStringSubmatch(ln)[1])
		}
	}
	names := []string{}
	where := map[string]string{}
	seen := map[string]bool{}
	for _, n := range order {
		if w, ok := online[n]; ok && !seen[n] {
			seen[n] = true
			names = append(names, n)
			if w != "" {
				where[n] = w
			}
		}
	}
	sort.Strings(names)
	rosters.Store(s.ID, proxyRoster{st.Size(), st.ModTime(), names, where})
	return names, where
}
