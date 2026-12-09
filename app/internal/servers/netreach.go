package servers

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"ultraconsole/internal/mc"
)

// Reach es el resultado de abrir una conexión desde esta máquina hasta un servidor de la red.
type Reach struct {
	OK    bool   `json:"ok"`
	MS    int    `json:"ms"`
	At    int64  `json:"at"`
	Error string `json:"error,omitempty"`
}

var hostRe = regexp.MustCompile(`^[a-zA-Z0-9.-]{1,253}$`)

// dialReach abre una conexión TCP y la cierra: no se envía ni se lee nada.
func dialReach(ctx context.Context, host string, port int) Reach {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	start := time.Now()
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	r := Reach{At: time.Now().UnixMilli(), MS: int(time.Since(start).Milliseconds())}
	if err != nil {
		r.Error = "No responde en " + host + ":" + strconv.Itoa(port)
		if ctx.Err() != nil {
			r.Error = "No respondió en 4 segundos"
		}
		return r
	}
	c.Close()
	r.OK = true
	if r.MS < 1 {
		r.MS = 1
	}
	return r
}

// Reach prueba un servidor de la red del proxy. Con name, uno que ya está en la red (y el resultado queda
// guardado); con host y port, uno que todavía no se agrega.
func (m *Manager) Reach(ctx context.Context, proxyID, name, host string, port int) (*Reach, error) {
	s, err := m.Reg.Get(ctx, proxyID)
	if err != nil {
		return nil, err
	}
	if s.Kind != "proxy" {
		return nil, &UserError{Field: "id", Msg: "Solo los proxies tienen red."}
	}
	if name == "" {
		if !hostRe.MatchString(host) || port < 1 || port > 65535 {
			return nil, &UserError{Field: "host", Msg: "Dirección o puerto no válidos."}
		}
		r := dialReach(ctx, host, port)
		return &r, nil
	}

	raw := map[string]any{}
	json.Unmarshal(s.Meta, &raw)
	nm, _ := raw["net"].(map[string]any)
	list, _ := nm["backends"].([]any)
	for _, it := range list {
		b, _ := it.(map[string]any)
		if b == nil || b["name"] != name {
			continue
		}
		h, _ := b["host"].(string)
		p, _ := b["port"].(float64)
		if !hostRe.MatchString(h) || p < 1 || p > 65535 {
			return nil, &UserError{Field: "host", Msg: "Ese servidor tiene una dirección no válida."}
		}
		r := dialReach(ctx, h, int(p))
		b["reach"] = r
		if out, err := json.Marshal(raw); err == nil {
			s.Meta = out
			if err := m.Reg.Save(ctx, s); err != nil {
				return nil, err
			}
		}
		return &r, nil
	}
	return nil, &UserError{Field: "name", Msg: "Ese servidor ya no está en la red."}
}

// bindLocal deja un servidor de la red escuchando solo en 127.0.0.1: a él se entra por el proxy.
func (m *Manager) bindLocal(ctx context.Context, s *Server, by string) error {
	if s.Control != "manage" {
		return &UserError{Field: "bind", Msg: "Este servidor solo se observa: cambia server-ip a mano."}
	}
	// Si alguna de sus redes tiene el proxy en otra máquina, con 127.0.0.1 ese proxy deja de alcanzarlo.
	for _, pid := range append(netsOf(s), metaString(s.Meta, "behind")) {
		if pid == "" {
			continue
		}
		if _, err := m.Reg.Get(ctx, pid); err != nil {
			return &UserError{Field: "bind", Msg: s.Name + " está en la red de un proxy de otra máquina: si escucha solo en 127.0.0.1, ese proxy no puede llegar a él."}
		}
	}
	path := filepath.Join(s.Dir, "server.properties")
	p, err := mc.ReadProps(path)
	if err != nil {
		return err
	}
	p.Set("server-ip", "127.0.0.1")
	if err := p.Write(path); err != nil {
		return err
	}
	s.Meta = MergeMeta(s.Meta, map[string]any{"bind": "local"})
	if err := m.Reg.Save(ctx, s); err != nil {
		return err
	}
	m.Audit(by, "server.bind_local", s.Name, "")
	m.restartIfOn(ctx, s.ID)
	return nil
}
