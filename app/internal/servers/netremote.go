package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"ultraconsole/internal/mc"
)

// Redes con servidores en otra máquina, y servidores en más de una red.
//
// Un servidor puede estar detrás de varios proxies (meta "nets"); "behind" es el primero, el que la interfaz
// muestra como su red. Si el proxy está en otra máquina, el servidor escucha en todas sus interfaces (no solo
// en 127.0.0.1) y su agente lo configura por orden del panel.

type NetJoinReq struct {
	Proxy      string `json:"proxy"`
	ProxyName  string `json:"proxyName"`
	Port       int    `json:"port"`
	Forwarding string `json:"forwarding"`
	Secret     string `json:"secret"`
}

type NetLeaveReq struct {
	Proxy     string `json:"proxy"`
	ProxyName string `json:"proxyName"`
	Port      int    `json:"port"`
}

// NetPeer configura un servidor que está en otra máquina (lo implementa el panel con los agentes).
type NetPeer interface {
	NetJoin(ctx context.Context, serverID string, req NetJoinReq, by string) error
	NetLeave(ctx context.Context, serverID string, req NetLeaveReq, by string) error
	// Players: la lista de jugadores de un servidor de otra máquina (para sumarla a la de su red).
	Players(ctx context.Context, serverID string) (*PlayersView, error)
}

func metaStrings(meta json.RawMessage, key string) []string {
	var m map[string]json.RawMessage
	json.Unmarshal(meta, &m)
	var out []string
	json.Unmarshal(m[key], &out)
	return out
}

func addNet(nets []string, id string) []string {
	if !slices.Contains(nets, id) {
		nets = append(nets, id)
	}
	return nets
}

// netsOf: las redes del servidor (las guardadas antes de "nets" solo tenían "behind").
func netsOf(x *Server) []string {
	nets := metaStrings(x.Meta, "nets")
	if b := metaString(x.Meta, "behind"); b != "" {
		nets = addNet(nets, b)
	}
	return nets
}

// leaveNet saca al servidor de una red. Si sigue en otra, sigue detrás de esa: no vuelve a ser independiente.
func (m *Manager) leaveNet(ctx context.Context, x *Server, proxyID, proxyName string, port int, by string) error {
	rest := slices.DeleteFunc(netsOf(x), func(n string) bool { return n == proxyID })
	if len(rest) > 0 {
		behind := metaString(x.Meta, "behind")
		if behind == proxyID {
			behind = rest[0]
		}
		x.Meta = MergeMeta(x.Meta, map[string]any{"behind": behind, "nets": rest})
		if err := m.Reg.Save(ctx, x); err != nil {
			return err
		}
		m.Audit(by, "proxy.leave", x.Name, proxyName)
		return nil
	}
	if err := mc.LeaveProxy(x.Dir, port, x.Version); err != nil {
		return fmt.Errorf("%s: %w", x.Name, err)
	}
	x.Meta = MergeMeta(x.Meta, map[string]any{"behind": nil, "bind": "public", "nets": nil})
	if err := m.Reg.Save(ctx, x); err != nil {
		return err
	}
	m.Audit(by, "proxy.leave", x.Name, proxyName)
	m.restartIfOn(ctx, x.ID)
	return nil
}

// JoinNet: el agente pone un servidor suyo detrás de un proxy de otra máquina.
func (m *Manager) JoinNet(ctx context.Context, id string, req NetJoinReq, by string) error {
	x, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if x.Kind != "server" || x.Control != "manage" {
		return bad("server", "%s no se puede poner detrás de un proxy.", x.Name)
	}
	switch req.Forwarding {
	case "modern", "bungeeguard", "legacy", "none":
	default:
		return bad("forwarding", "Reenvío no válido.")
	}
	if req.Port == 0 {
		req.Port = x.Port
	}
	if req.Port < 1024 || req.Port > 65535 || req.Proxy == "" {
		return bad("port", "Puerto no válido.")
	}
	var bg *mc.Plugin
	if req.Forwarding == "bungeeguard" {
		if bg, err = m.Catalog.BungeeGuard(ctx); err != nil {
			return err
		}
	}
	return m.joinQuiet(ctx, req.Proxy, req.ProxyName, x, req.Port, req.Forwarding, req.Secret, bg, true, by)
}

// LeaveNet: el agente saca un servidor suyo de la red de un proxy de otra máquina.
func (m *Manager) LeaveNet(ctx context.Context, id string, req NetLeaveReq, by string) error {
	x, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if x.Control != "manage" {
		return nil
	}
	if req.Port == 0 {
		req.Port = x.Port
	}
	return m.leaveNet(ctx, x, req.Proxy, req.ProxyName, req.Port, by)
}
