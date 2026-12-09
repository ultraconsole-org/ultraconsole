package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"ultraconsole/internal/mc"
)

func readNet(meta json.RawMessage) (netMeta, bool) {
	var m struct {
		Net *netMeta `json:"net"`
	}
	json.Unmarshal(meta, &m)
	if m.Net == nil {
		return netMeta{}, false
	}
	return *m.Net, true
}

// syncNetwork lleva a los archivos lo que cambió en la red de un proxy desde la página de Red:
// los servidores del panel que entran o salen y la configuración del propio proxy.
// El proxy lee la lista de servidores al arrancar, por eso la interfaz pide reiniciarlo.
func (m *Manager) syncNetwork(ctx context.Context, proxy *Server, old, cur netMeta, by string) error {
	had := map[string]netBackend{}
	for _, b := range old.Backends {
		if b.ServerID != "" {
			had[b.ServerID] = b
		}
	}
	now := map[string]netBackend{}
	for _, b := range cur.Backends {
		if b.ServerID != "" {
			now[b.ServerID] = b
		}
	}

	var bg *mc.Plugin
	moved := false
	for id, b := range now {
		if o, ok := had[id]; ok && o.Port == b.Port && old.Forwarding == cur.Forwarding && old.Secret == cur.Secret {
			continue
		}
		x, err := m.Reg.Get(ctx, id)
		if err != nil && m.Peers != nil {
			// Está en otra máquina: su agente lo configura. Conserva su puerto: el de la red puede ser otro
			// (un NAT o un puerto publicado por Docker entre el proxy y la máquina).
			if err := m.Peers.NetJoin(ctx, id, NetJoinReq{Proxy: proxy.ID, ProxyName: proxy.Name, Forwarding: cur.Forwarding, Secret: cur.Secret}, by); err != nil {
				return fmt.Errorf("%s: %w", b.Name, err)
			}
			moved = true
			continue
		}
		if err != nil || x.Kind != "server" || x.Control != "manage" {
			continue
		}
		if cur.Forwarding == "bungeeguard" && bg == nil {
			if bg, err = m.Catalog.BungeeGuard(ctx); err != nil {
				return err
			}
		}
		if err := m.joinQuiet(ctx, proxy.ID, proxy.Name, x, b.Port, cur.Forwarding, cur.Secret, bg, false, by); err != nil {
			return err
		}
		moved = true
	}
	for id, b := range had {
		if _, ok := now[id]; ok {
			continue
		}
		x, err := m.Reg.Get(ctx, id)
		if err != nil && m.Peers != nil {
			if err := m.Peers.NetLeave(ctx, id, NetLeaveReq{Proxy: proxy.ID, ProxyName: proxy.Name}, by); err != nil {
				return fmt.Errorf("%s: %w", b.Name, err)
			}
			moved = true
			continue
		}
		if err != nil || x.Control != "manage" {
			continue
		}
		if err := m.leaveNet(ctx, x, proxy.ID, proxy.Name, b.Port, by); err != nil {
			return err
		}
		moved = true
	}

	if proxy.Control != "manage" {
		return nil
	}
	// BungeeGuard solo se busca al pasar a ese reenvío (o si falta el archivo), no en cada cambio de la red.
	if cur.Forwarding == "bungeeguard" && proxy.Software == mc.BungeeCord && (old.Forwarding != "bungeeguard" || !hasBungeeGuard(proxy.Dir)) {
		if bg == nil {
			var err error
			if bg, err = m.Catalog.BungeeGuard(ctx); err != nil {
				return err
			}
		}
		if err := mc.Download(ctx, bg.URL, filepath.Join(proxy.Dir, "plugins", bg.File), bg.Sum, nil); err != nil {
			return err
		}
	}
	n := mc.Network{Port: proxy.Port, Online: cur.OnlineMode, Forwarding: cur.Forwarding, Secret: cur.Secret, Motd: cur.Motd, ShowMax: cur.ShowMax, Try: cur.Try}
	for _, b := range cur.Backends {
		n.Servers = append(n.Servers, mc.ProxyServer{Name: b.Name, Host: b.Host, Port: b.Port})
	}
	for _, h := range cur.Hosts {
		d, _ := h["domain"].(string)
		to, _ := h["to"].(string)
		if d != "" && to != "" {
			n.Hosts = append(n.Hosts, mc.ProxyForcedHost{Domain: d, To: to})
		}
	}
	if proxy.Software != mc.Velocity {
		// BungeeCord no recarga la lista de servidores de forma fiable: la interfaz pide reiniciarlo.
		return mc.WriteBungee(proxy.Dir, n)
	}
	if err := mc.WriteVelocity(proxy.Dir, n); err != nil {
		return err
	}
	// Velocity relee velocity.toml con `velocity reload`, sin desconectar a nadie.
	_ = moved
	if v, _ := m.View(ctx, proxy.ID); v != nil && v.State == "online" {
		Send(proxy.Dir, "velocity reload")
	}
	return nil
}

// joinQuiet es joinMember sin pantalla de progreso: se usa al agregar desde la página de Red.
// public: el proxy está en otra máquina y el servidor tiene que escuchar hacia afuera.
func (m *Manager) joinQuiet(ctx context.Context, proxyID, proxyName string, x *Server, port int, forwarding, secret string, bg *mc.Plugin, public bool, by string) (err error) {
	// Encendido (o arrancando por otro cambio) se detiene antes de escribir: si no, puede leer la
	// configuración vieja mientras arranca (y BungeeGuard lo apaga). Al terminar vuelve a encenderse.
	wasOn := false
	if v, _ := m.View(ctx, x.ID); v != nil && (v.State == "online" || v.State == "starting") {
		wasOn = true
		m.Units.StopWait(ctx, x.ID)
		defer func() {
			if err != nil {
				m.Units.Start(context.WithoutCancel(ctx), x.ID)
			}
		}()
	}
	if err := mc.JoinProxy(x.Dir, mc.Backend{Port: port, Forwarding: forwarding, Secret: secret, Version: x.Version, Software: x.Software, Public: public}); err != nil {
		return fmt.Errorf("%s: %w", x.Name, err)
	}
	if forwarding == "bungeeguard" && bg != nil {
		if err := installGuard(ctx, x, bg); err != nil {
			return err
		}
	}
	x.Port = port
	// En varias redes: la primera sigue siendo "su" red, y si alguna está en otra máquina escucha hacia afuera.
	nets := addNet(netsOf(x), proxyID)
	behind := metaString(x.Meta, "behind")
	if behind == "" {
		behind = proxyID
	}
	bind := "local"
	if public || (len(nets) > 1 && metaString(x.Meta, "bind") == "public") {
		bind = "public"
	}
	x.Meta = MergeMeta(x.Meta, map[string]any{"behind": behind, "bind": bind, "nets": nets})
	if err := m.Reg.Save(ctx, x); err != nil {
		return err
	}
	m.Audit(by, "proxy.join", x.Name, proxyName)
	if wasOn {
		m.Units.Start(ctx, x.ID)
	} else {
		m.restartIfOn(ctx, x.ID)
	}
	return nil
}

func (m *Manager) restartIfOn(ctx context.Context, id string) {
	if v, _ := m.View(ctx, id); v != nil && (v.State == "online" || v.State == "starting") {
		m.Units.Restart(ctx, id)
	}
}

// hasBungeeGuard dice si el proxy ya tiene el plugin de BungeeGuard.
func hasBungeeGuard(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, "plugins", "BungeeGuard*.jar"))
	return len(m) > 0
}

// installGuard pone BungeeGuard en un servidor de atrás y, si le hace falta para leer el saludo, ProtocolLib.
func installGuard(ctx context.Context, x *Server, bg *mc.Plugin) error {
	dir := filepath.Join(x.Dir, "plugins")
	if err := mc.Download(ctx, bg.URL, filepath.Join(dir, bg.File), bg.Sum, nil); err != nil {
		return err
	}
	if !mc.GuardNeedsProtocolLib(x.Software, x.Version) {
		return nil
	}
	if have, _ := filepath.Glob(filepath.Join(dir, "ProtocolLib*.jar")); len(have) > 0 {
		return nil
	}
	pl := mc.ProtocolLibFor(x.Java)
	if err := mc.Download(ctx, pl.URL, filepath.Join(dir, pl.File), pl.Sum, nil); err != nil {
		return fmt.Errorf("ProtocolLib: %w", err)
	}
	return nil
}
