package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ultraconsole/internal/account"
	"ultraconsole/internal/helper"
	"ultraconsole/internal/install"
)

func (a *serversAPI) settings(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Settings(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) settingsSave(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Values map[string]any `json:"values"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	res, err := a.m.SaveSettings(r.Context(), r.PathValue("id"), req.Values, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) panelSettings(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	writeJSON(w, 200, a.m.PanelSettings(r.Context()))
}

func (a *serversAPI) panelSettingsSave(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if !id.User.Owner {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Solo el propietario cambia los ajustes del panel."})
		return
	}
	var req struct {
		ConfHistory bool `json:"confHistory"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.SavePanelSettings(r.Context(), req.ConfHistory, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, a.m.PanelSettings(r.Context()))
}

/* ---------- HTTPS del panel ---------- */

type httpsView struct {
	Mode   string `json:"mode"`
	Domain string `json:"domain"`
	URL    string `json:"url"`
	Listen string `json:"listen"`
	Helper bool   `json:"helper"`
	// IP pública: la de una interfaz de la máquina (lo normal en una VPS) o, si solo tiene IP de red local,
	// la que ve Internet al salir. IPSource: interface, internet o "" si no se pudo saber.
	PublicIP  string               `json:"publicIP"`
	IPSource  string               `json:"ipSource"`
	LocalIP   string               `json:"localIP"`
	LastCheck *install.HTTPSStatus `json:"last,omitempty"`
}

func (a *serversAPI) panelHTTPS(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	c := a.m.Cfg
	v := httpsView{Mode: c.HTTPS, Domain: c.Domain, URL: c.PublicURL, Listen: c.Listen, Helper: a.m.Helper.Available(r.Context())}
	v.PublicIP, v.IPSource, v.LocalIP = publicIP(r.Context())
	if b, err := os.ReadFile(filepath.Join(c.DataDir, install.HTTPSStatusFile)); err == nil {
		var st install.HTTPSStatus
		if json.Unmarshal(b, &st) == nil {
			v.LastCheck = &st
		}
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) panelHTTPSSave(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if !id.User.Owner {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Solo el propietario cambia el acceso al panel."})
		return
	}
	var req struct {
		Mode     string `json:"mode"`
		Domain   string `json:"domain"`
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	// Cambia cómo se entra al panel: se confirma que es el dueño de la cuenta, como en las acciones delicadas.
	if err := a.acc.svc.StepUp(r.Context(), id, req.Code, req.Password, a.acc.client(r)); err != nil {
		writeError(w, a.log, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	var out struct {
		URL string `json:"url"`
	}
	if err := a.m.Helper.Call(ctx, helper.Request{Op: "https", Mode: req.Mode, Domain: req.Domain, By: id.User.Email}, &out); err != nil {
		a.fail(w, err)
		return
	}
	a.m.Audit(id.User.Email, "panel.https", "", req.Mode+" · "+req.Domain)
	writeJSON(w, 200, map[string]string{"url": out.URL})
}

var (
	ipMu    sync.Mutex
	ipCache struct {
		ip, src, local string
		at             time.Time
	}
	cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
)

func publicV4(ip net.IP) bool {
	ip = ip.To4()
	return ip != nil && ip.IsGlobalUnicast() && !ip.IsPrivate() && !cgnat.Contains(ip)
}

// publicIP busca la IP pública de la máquina: primero en sus interfaces (sin salir a Internet); si solo
// tiene IPs de red local, pregunta a un servicio que devuelve la IP de origen. Se guarda 10 minutos.
func publicIP(ctx context.Context) (ip, src, local string) {
	ipMu.Lock()
	defer ipMu.Unlock()
	if time.Since(ipCache.at) < 10*time.Minute && ipCache.at.After(time.Time{}) {
		return ipCache.ip, ipCache.src, ipCache.local
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		if publicV4(n.IP) {
			ip, src = n.IP.String(), "interface"
			break
		}
		if local == "" {
			local = n.IP.String()
		}
	}
	if ip == "" {
		client := &http.Client{Timeout: 3 * time.Second}
		for _, u := range []string{"https://api.ipify.org", "https://icanhazip.com"} {
			req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
			res, err := client.Do(req)
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(res.Body, 64))
			res.Body.Close()
			if got := net.ParseIP(strings.TrimSpace(string(b))); got != nil && publicV4(got) {
				ip, src = got.String(), "internet"
				break
			}
		}
	}
	ipCache.ip, ipCache.src, ipCache.local, ipCache.at = ip, src, local, time.Now()
	return ip, src, local
}

// panelReset: restablecer de fábrica. Solo el propietario, con contraseña y código de 2FA a la vez, y escribiendo
// la frase de confirmación. Quedan la cuenta del propietario y la configuración de instalación (puerto, HTTPS).
func (a *serversAPI) panelReset(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if !id.User.Owner {
		forbidden(w)
		return
	}
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
		Confirm  string `json:"confirm"`
		Wipe     bool   `json:"wipe"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if strings.TrimSpace(req.Confirm) != "restablecer" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "field": "confirm", "message": "Escribe restablecer para confirmar."})
		return
	}
	if err := a.acc.svc.StepUpStrict(r.Context(), id, req.Code, req.Password, a.acc.client(r)); err != nil {
		writeError(w, a.log, err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	by := id.User.Email
	var errs []error
	if err := a.m.FactoryReset(ctx, req.Wipe, by); err != nil {
		errs = append(errs, err)
	}
	if a.hub != nil {
		if list, err := a.hub.Nodes(ctx); err == nil {
			for _, n := range list {
				a.hub.Remove(ctx, n.ID, by)
			}
		}
		if inv, err := a.hub.Invites(ctx); err == nil {
			for _, i := range inv {
				a.hub.CancelInvite(ctx, i.ID, by)
			}
		}
	}
	if err := a.acc.svc.FactoryReset(ctx, id.User.ID); err != nil {
		errs = append(errs, err)
	}
	a.acc.clearCookie(w, sessionCookie)
	if err := errors.Join(errs...); err != nil {
		a.log.Warn("restablecer de fábrica", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warn": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
