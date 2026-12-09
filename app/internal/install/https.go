package install

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ultraconsole/internal/config"
)

// Cambiar el HTTPS del panel después de instalar. Lo hace el ayudante root, porque hay que reescribir
// /etc/ultraconsole/config.toml y la unidad del panel. El orden protege el acceso:
//  1. Antes de tocar nada se comprueba lo que se pueda: que el dominio exista y llegue a esta máquina
//     (certificado automático) o que el proxy ya lleve hasta el panel (modo proxy).
//  2. Se guarda la configuración anterior, se escribe la nueva y se reinicia el panel.
//  3. Se espera a que https://dominio/api/health responda con un certificado válido. Si en 2 minutos no lo
//     hace, se vuelve a la configuración anterior y se reinicia otra vez: el panel queda como estaba.
// El resultado se deja en data_dir/https-switch.json para que el panel lo muestre al volver.

const HTTPSStatusFile = "https-switch.json"

type HTTPSStatus struct {
	State  string `json:"state"` // running, ok, failed
	Mode   string `json:"mode"`
	Domain string `json:"domain"`
	URL    string `json:"url,omitempty"`
	Error  string `json:"error,omitempty"`
	By     string `json:"by,omitempty"`
	At     int64  `json:"at"`
}

func writeHTTPSStatus(dataDir string, st HTTPSStatus) {
	st.At = time.Now().UnixMilli()
	b, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(dataDir, HTTPSStatusFile), b, 0o644)
}

type userError struct{ msg string }

func (e *userError) Error() string { return e.msg }

// IsUserError: el mensaje se puede mostrar tal cual.
func IsUserError(err error) bool {
	var ue *userError
	return errors.As(err, &ue)
}

func uerr(f string, a ...any) error { return &userError{fmt.Sprintf(f, a...)} }

// PrepareHTTPS comprueba el cambio y devuelve la configuración actual y la nueva, sin tocar nada.
func PrepareHTTPS(mode, domain string) (old, next *config.Config, err error) {
	old, err = config.Load(config.File)
	if err != nil {
		return nil, nil, err
	}
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://")
	domain = strings.TrimSuffix(domain, "/")
	if err := validDomain(domain); err != nil {
		return nil, nil, uerr("%s", err.Error())
	}
	n := *old
	n.Domain = domain
	n.PublicURL = "https://" + domain
	n.HTTPS = mode
	switch mode {
	case config.HTTPSAuto:
		n.Listen = "0.0.0.0:443"
		if old.HTTPS == config.HTTPSAuto {
			// El panel ya ocupa 80 y 443: solo se puede revisar el DNS. El resto lo cubre la vuelta atrás.
			if ips, err := net.LookupIP(domain); err != nil || len(ips) == 0 {
				return nil, nil, uerr("%s no existe o aún no apunta a ninguna IP. Crea un registro A hacia la IP pública de esta máquina.", domain)
			}
		} else if err := domainReachesHere(domain); err != nil {
			return nil, nil, uerr("%s", err.Error())
		}
	case config.HTTPSProxy:
		port := 8800
		if _, p, err := net.SplitHostPort(old.Listen); err == nil && old.HTTPS != config.HTTPSAuto {
			fmt.Sscan(p, &port)
		}
		n.Listen = fmt.Sprintf("127.0.0.1:%d", port)
		if old.HTTPS != config.HTTPSAuto {
			// El panel ya escucha en ese puerto (también desde la propia máquina): si el proxy está bien
			// configurado, el dominio ya responde con el panel antes de cambiar nada.
			if err := panelAnswers(context.Background(), "https://"+domain, 10*time.Second); err != nil {
				return nil, nil, uerr("https://%s todavía no lleva al panel (%v). Configura tu proxy para que envíe el tráfico a 127.0.0.1:%d y vuelve a intentarlo.", domain, err, port)
			}
		}
	default:
		return nil, nil, uerr("Elige certificado automático o proxy.")
	}
	return old, &n, nil
}

// panelAnswers comprueba que url/api/health responde como UltraConsole, con un certificado válido.
func panelAnswers(ctx context.Context, url string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}}
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/api/health", nil)
	r, err := client.Do(req)
	if err != nil {
		var ce *tls.CertificateVerificationError
		if errors.As(err, &ce) {
			return errors.New("el certificado no es válido")
		}
		return errors.New("no responde")
	}
	defer r.Body.Close()
	var body struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if r.StatusCode != 200 || json.Unmarshal(b, &body) != nil || !body.OK || body.Version == "" {
		return fmt.Errorf("responde otra cosa (HTTP %d)", r.StatusCode)
	}
	return nil
}

func applyConfig(c *config.Config) error {
	if err := config.Save(config.File, c); err != nil {
		return err
	}
	if err := WriteUnit(c); err != nil {
		return err
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	return run("systemctl", "restart", config.Unit)
}

// RunHTTPS aplica el cambio ya comprobado. Corre en el ayudante, en segundo plano: el panel se reinicia
// mientras tanto.
func RunHTTPS(old, next *config.Config, by string) {
	st := HTTPSStatus{State: "running", Mode: next.HTTPS, Domain: next.Domain, URL: next.PublicURL, By: by}
	writeHTTPSStatus(old.DataDir, st)
	fail := func(msg string) {
		st.State, st.Error = "failed", msg
		if err := applyConfig(old); err != nil {
			st.Error += " Además, no se pudo volver a la configuración anterior: " + err.Error() + ". Revisa " + config.File + ".bak."
		}
		writeHTTPSStatus(old.DataDir, st)
	}
	if err := config.Save(config.File+".bak", old); err != nil {
		fail("No se pudo guardar una copia de la configuración: " + err.Error())
		return
	}
	if next.HTTPS == config.HTTPSAuto && UFWActive() {
		UFWAllow("80", "443")
	}
	if err := applyConfig(next); err != nil {
		fail("No se pudo aplicar la configuración: " + err.Error())
		return
	}
	// El certificado se pide en la primera conexión: puede tardar unos segundos.
	deadline := time.Now().Add(2 * time.Minute)
	var last error
	for time.Now().Before(deadline) {
		if last = panelAnswers(context.Background(), next.PublicURL, 15*time.Second); last == nil {
			st.State = "ok"
			writeHTTPSStatus(old.DataDir, st)
			return
		}
		time.Sleep(3 * time.Second)
	}
	if next.HTTPS == config.HTTPSAuto {
		fail(fmt.Sprintf("%s no respondió con un certificado válido (%v). Let's Encrypt necesita llegar a esta máquina por los puertos 80 y 443.", next.PublicURL, last))
	} else {
		fail(fmt.Sprintf("%s no llegó al panel después del cambio (%v). Revisa que tu proxy envíe el tráfico a %s.", next.PublicURL, last, next.Listen))
	}
}
