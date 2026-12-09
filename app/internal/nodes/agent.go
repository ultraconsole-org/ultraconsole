package nodes

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http2"
)

// Lado del agente: se vincula una vez con un código y después mantiene el túnel hacia el panel.

// ParseInvite separa el código y la huella del panel que lleva dentro.
func ParseInvite(tok string) (fingerprint string, err error) {
	tok = strings.TrimSpace(tok)
	if !strings.HasPrefix(tok, "ucm_") {
		return "", errors.New("ese no es un código de UltraConsole: empieza con ucm_")
	}
	i := strings.LastIndexByte(tok, '.')
	if i < 0 || i == len(tok)-1 {
		return "", errors.New("el código está incompleto: cópialo entero desde el panel")
	}
	return tok[i+1:], nil
}

func panelBase(raw string) (*url.URL, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("la dirección del panel no es válida, por ejemplo https://panel.midominio.com")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

// outer es el cliente HTTP para hablar con el panel antes del túnel. Si el panel usa HTTPS con un
// certificado autofirmado o una IP, se acepta: lo que protege es la clave fijada (huella del código y TLS interno).
func outer() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
}

// Join vincula esta máquina con el panel. Devuelve el id, el nombre y la clave del panel ya comprobada.
func Join(ctx context.Context, panel, token string, key ed25519.PrivateKey, info Info) (*JoinRes, error) {
	fp, err := ParseInvite(token)
	if err != nil {
		return nil, err
	}
	u, err := panelBase(panel)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(JoinReq{Token: strings.TrimSpace(token), Key: EncodeKey(key.Public().(ed25519.PublicKey)), Info: info})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u.String()+JoinPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := outer().Do(req)
	if err != nil {
		return nil, fmt.Errorf("no se pudo llegar al panel en %s: %v", u.String(), err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 {
		var e struct {
			Message string `json:"message"`
		}
		json.Unmarshal(b, &e)
		if e.Message == "" {
			e.Message = fmt.Sprintf("el panel respondió %d", resp.StatusCode)
		}
		return nil, errors.New(e.Message)
	}
	var out JoinRes
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, errors.New("el panel respondió algo que no se entiende: ¿es la dirección correcta?")
	}
	pk, err := DecodeKey(out.PanelKey)
	if err != nil || Fingerprint(pk) != fp {
		// Alguien en el medio respondió en lugar del panel: no se guarda nada.
		return nil, errors.New("la clave del panel no coincide con la del código. No se vinculó: revisa que la dirección sea la del panel")
	}
	return &out, nil
}

// ErrGone: el panel ya no reconoce a esta máquina (la desvincularon).
var ErrGone = errors.New("esta máquina ya no está vinculada al panel")

// Run mantiene el túnel abierto y vuelve a conectar si se corta.
// onConn (opcional) se llama al conectar y al perder la conexión.
func Run(ctx context.Context, panel, nodeID string, panelKey ed25519.PublicKey, key ed25519.PrivateKey, h http.Handler, log *slog.Logger, onConn func(bool)) error {
	if onConn == nil {
		onConn = func(bool) {}
	}
	cert, err := selfCert(key)
	if err != nil {
		return err
	}
	u, err := panelBase(panel)
	if err != nil {
		return err
	}
	wait := 2 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := serveOnce(ctx, u, nodeID, cert, panelKey, h, log, onConn)
		onConn(false)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(start) > time.Minute {
			wait = 2 * time.Second
		}
		next := wait
		if errors.Is(err, ErrGone) {
			next = 5 * time.Minute
		}
		log.Warn("túnel con el panel cerrado; se reintenta", "err", err, "en", next)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(next):
		}
		if wait *= 2; wait > time.Minute {
			wait = time.Minute
		}
	}
	return nil
}

func serveOnce(ctx context.Context, u *url.URL, nodeID string, cert tls.Certificate, panelKey ed25519.PublicKey, h http.Handler, log *slog.Logger, onConn func(bool)) error {
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "https" {
			host = net.JoinHostPort(u.Hostname(), "443")
		} else {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return err
	}
	if u.Scheme == "https" {
		tc := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
		tc.SetDeadline(time.Now().Add(15 * time.Second))
		if err := tc.Handshake(); err != nil {
			conn.Close()
			return err
		}
		tc.SetDeadline(time.Time{})
		conn = tc
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	defer conn.Close()

	conn.SetDeadline(time.Now().Add(15 * time.Second))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: UltraConsole-agent\r\nConnection: Upgrade\r\nUpgrade: %s\r\nX-UC-Node: %s\r\n\r\n", u.Path+ConnectPath, u.Host, upgradeProto, nodeID)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		if resp.StatusCode == http.StatusGone {
			return ErrGone
		}
		return fmt.Errorf("el panel respondió %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	inner := tls.Client(&bufConn{Conn: conn, r: br}, clientTLS(cert, panelKey))
	if err := inner.Handshake(); err != nil {
		return fmt.Errorf("el panel no demostró su clave: %w", err)
	}
	conn.SetDeadline(time.Time{})
	log.Info("conectado al panel", "panel", u.String())
	onConn(true)
	srv := &http2.Server{ReadIdleTimeout: 40 * time.Second, PingTimeout: 15 * time.Second, MaxConcurrentStreams: 250}
	srv.ServeConn(inner, &http2.ServeConnOpts{Context: ctx, Handler: h, BaseConfig: &http.Server{}})
	return errors.New("el panel cerró la conexión")
}
