package web

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"ultraconsole/internal/account"
	"ultraconsole/internal/auth"
	"ultraconsole/internal/config"
	"ultraconsole/internal/store"
)

const (
	ownerEmail = "dueno@prueba.local"
	ownerPass  = "Prueba-Segura-2026"
)

// clock es un reloj que las pruebas adelantan a mano.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// panel levanta un panel completo con una base temporal y su propietario.
func panel(t *testing.T) *httptest.Server {
	return panelWithClock(t, &clock{t: time.Now()})
}

func panelWithClock(t *testing.T, clk *clock) *httptest.Server {
	return panelWith(t, clk, config.HTTPSNone)
}

// panelWith permite elegir el modo HTTPS: con "proxy" el panel cree a X-Forwarded-For y las pruebas pueden cambiar de IP.
func panelWith(t *testing.T, clk *clock, https string) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := auth.CreateOwner(st, ownerEmail, "Dueño", ownerPass); err != nil {
		t.Fatal(err)
	}
	sealer, _ := auth.NewSealer(bytes.Repeat([]byte{1}, 32))
	cfg := config.Default()
	cfg.HTTPS = https
	srv := &Server{Cfg: &cfg, Store: st, Accounts: account.NewService(st, sealer, "UltraConsole", account.WithClock(clk.now)), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	return ts
}

type browser struct {
	t    *testing.T
	base string
	c    *http.Client
	// Agent e IP simulan el navegador y la red; vacíos, se usan los de Go y la conexión real.
	agent, ip string
}

func newBrowser(t *testing.T, ts *httptest.Server) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, base: ts.URL, c: &http.Client{Jar: jar}}
}

func (b *browser) do(method, path string, body any) (int, map[string]any) {
	b.t.Helper()
	var rd io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		rd = bytes.NewReader(buf)
	}
	req, _ := http.NewRequest(method, b.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.agent != "" {
		req.Header.Set("User-Agent", b.agent)
	}
	if b.ip != "" {
		req.Header.Set("X-Forwarded-For", b.ip)
	}
	res, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (b *browser) expect(want int, method, path string, body any) map[string]any {
	b.t.Helper()
	got, out := b.do(method, path, body)
	if got != want {
		b.t.Fatalf("%s %s: esperaba %d y llegó %d %v", method, path, want, got, out)
	}
	return out
}

func TestLoginWithoutTwofa(t *testing.T) {
	b := newBrowser(t, panel(t))
	b.expect(401, "GET", "/api/auth/me", nil)
	out := b.expect(401, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": "equivocada-123"})
	if out["error"] != "bad_credentials" {
		t.Errorf("error inesperado: %v", out)
	}
	b.expect(401, "POST", "/api/auth/login", map[string]string{"email": "nadie@prueba.local", "password": ownerPass})

	out = b.expect(200, "POST", "/api/auth/login", map[string]string{"email": "DUENO@prueba.local", "password": ownerPass})
	if out["next"] != "done" || out["twofa"] != false {
		t.Fatalf("debía entrar sin 2FA: %v", out)
	}
	me := b.expect(200, "GET", "/api/auth/me", nil)
	if me["email"] != ownerEmail || me["role"] != "Propietario" {
		t.Errorf("perfil inesperado: %v", me)
	}
	b.expect(204, "POST", "/api/auth/logout", nil)
	b.expect(401, "GET", "/api/auth/me", nil)
}

func TestTwofaFullFlow(t *testing.T) {
	clk := &clock{t: time.Now()}
	ts := panelWithClock(t, clk)
	b := newBrowser(t, ts)
	b.expect(200, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": ownerPass})

	// Activar: escanear, un código incorrecto, el correcto y recibir los códigos de recuperación.
	setup := b.expect(200, "POST", "/api/account/2fa/setup", nil)
	totp, err := auth.TOTPFromBase32(setup["secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	b.expect(401, "POST", "/api/account/2fa/confirm", map[string]string{"code": "000000"})
	out := b.expect(200, "POST", "/api/account/2fa/confirm", map[string]string{"code": totp.CodeAt(clk.now())})
	codes := out["codes"].([]any)
	if len(codes) != auth.RecoveryCodeCount {
		t.Fatalf("esperaba %d códigos, llegaron %d", auth.RecoveryCodeCount, len(codes))
	}
	me := b.expect(200, "GET", "/api/auth/me", nil)
	if me["twofaSince"].(float64) == 0 || me["codesLeft"].(float64) != 10 {
		t.Errorf("el perfil no refleja el 2FA: %v", me)
	}
	b.expect(204, "POST", "/api/auth/logout", nil)

	// Entrar: la contraseña ya no basta; el código usado al activar no sirve otra vez.
	out = b.expect(200, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": ownerPass})
	if out["next"] != "code" {
		t.Fatalf("debía pedir el código: %v", out)
	}
	ticket := out["ticket"]
	b.expect(401, "GET", "/api/auth/me", nil)
	b.expect(401, "POST", "/api/auth/login/verify", map[string]any{"ticket": ticket, "code": totp.CodeAt(clk.now())})
	clk.advance(30 * time.Second)
	b.expect(200, "POST", "/api/auth/login/verify", map[string]any{"ticket": ticket, "code": totp.CodeAt(clk.now())})
	b.expect(200, "GET", "/api/auth/me", nil)
	b.expect(204, "POST", "/api/auth/logout", nil)

	// Código de recuperación, recordando el dispositivo. El mismo código no sirve dos veces.
	out = b.expect(200, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": ownerPass})
	b.expect(200, "POST", "/api/auth/login/verify", map[string]any{"ticket": out["ticket"], "recovery": codes[0], "trust": true})
	me = b.expect(200, "GET", "/api/auth/me", nil)
	if me["codesLeft"].(float64) != 9 {
		t.Errorf("debía quedar 9 códigos: %v", me["codesLeft"])
	}
	b.expect(204, "POST", "/api/auth/logout", nil)

	// Dispositivo de confianza: entra sin código.
	out = b.expect(200, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": ownerPass})
	if out["next"] != "done" {
		t.Fatalf("el dispositivo de confianza debía saltar el código: %v", out)
	}

	// Otro navegador sin esa cookie sí debe pedir el código, y el código de recuperación ya usado falla.
	other := newBrowser(t, ts)
	out = other.expect(200, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": ownerPass})
	other.expect(401, "POST", "/api/auth/login/verify", map[string]any{"ticket": out["ticket"], "recovery": codes[0]})

	// Sesiones: el primer navegador ve las dos y puede cerrar la del otro.
	var list []account.SessionView
	req, _ := http.NewRequest("GET", ts.URL+"/api/account/sessions", nil)
	res, _ := b.c.Do(req)
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list) != 1 {
		t.Errorf("el otro navegador no completó el código: esperaba 1 sesión, hay %d", len(list))
	}

	// Desactivar exige un código válido.
	b.expect(401, "POST", "/api/account/2fa/disable", map[string]string{"code": "123456"})
	clk.advance(30 * time.Second)
	b.expect(204, "POST", "/api/account/2fa/disable", map[string]string{"code": totp.CodeAt(clk.now())})
	me = b.expect(200, "GET", "/api/auth/me", nil)
	if me["twofaSince"].(float64) != 0 {
		t.Error("el 2FA debía quedar desactivado")
	}
}

func TestBruteForceIsLimited(t *testing.T) {
	b := newBrowser(t, panel(t))
	for i := 0; i < 5; i++ {
		b.expect(401, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": "equivocada-123"})
	}
	// Ni la contraseña correcta pasa mientras dure el bloqueo.
	out := b.expect(429, "POST", "/api/auth/login", map[string]string{"email": ownerEmail, "password": ownerPass})
	if out["error"] != "rate_limited" {
		t.Errorf("error inesperado: %v", out)
	}
}

func TestCrossSiteRequestsAreRejected(t *testing.T) {
	ts := panel(t)
	req, _ := http.NewRequest("POST", ts.URL+"/api/auth/login", bytes.NewReader([]byte(`{"email":"a","password":"b"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://sitio-malicioso.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("una petición de otro origen debía rechazarse, llegó %d", res.StatusCode)
	}
	req, _ = http.NewRequest("POST", ts.URL+"/api/auth/login", bytes.NewReader([]byte("email=a&password=b")))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ = http.DefaultClient.Do(req)
	res.Body.Close()
	if res.StatusCode != 415 {
		t.Errorf("un formulario debía rechazarse, llegó %d", res.StatusCode)
	}
}

const (
	chromeWindows  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
	firefoxWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0"
)

// Un equipo recordado solo evita el código desde el mismo navegador y la misma red.
func TestRememberedDeviceNeedsSameBrowserAndNetwork(t *testing.T) {
	clk := &clock{t: time.Now()}
	ts := panelWith(t, clk, config.HTTPSProxy)
	b := newBrowser(t, ts)
	b.agent, b.ip = chromeWindows, "187.190.111.20"
	login := map[string]string{"email": ownerEmail, "password": ownerPass}

	b.expect(200, "POST", "/api/auth/login", login)
	setup := b.expect(200, "POST", "/api/account/2fa/setup", nil)
	totp, _ := auth.TOTPFromBase32(setup["secret"].(string))
	b.expect(200, "POST", "/api/account/2fa/confirm", map[string]string{"code": totp.CodeAt(clk.now())})
	b.expect(204, "POST", "/api/auth/logout", nil)

	// Se recuerda el equipo al poner el código.
	clk.advance(30 * time.Second)
	out := b.expect(200, "POST", "/api/auth/login", login)
	b.expect(200, "POST", "/api/auth/login/verify", map[string]any{"ticket": out["ticket"], "code": totp.CodeAt(clk.now()), "trust": true})
	b.expect(204, "POST", "/api/auth/logout", nil)

	next := func() any { return b.expect(200, "POST", "/api/auth/login", login)["next"] }
	if n := next(); n != "done" {
		t.Fatalf("mismo navegador y red: debía entrar sin código, pidió %v", n)
	}
	b.expect(204, "POST", "/api/auth/logout", nil)

	// La misma cookie en otro navegador no basta.
	b.agent = firefoxWindows
	if n := next(); n != "code" {
		t.Fatalf("otro navegador con la cookie copiada: debía pedir código, dio %v", n)
	}

	// Ni el mismo navegador desde otra red.
	b.agent, b.ip = chromeWindows, "45.155.205.31"
	if n := next(); n != "code" {
		t.Fatalf("otra red: debía pedir código, dio %v", n)
	}

	// Al recordarlo desde la red nueva, la anterior deja de valer.
	clk.advance(30 * time.Second)
	out = b.expect(200, "POST", "/api/auth/login", login)
	b.expect(200, "POST", "/api/auth/login/verify", map[string]any{"ticket": out["ticket"], "code": totp.CodeAt(clk.now()), "trust": true})
	b.expect(204, "POST", "/api/auth/logout", nil)
	if n := next(); n != "done" {
		t.Fatalf("red nueva recordada: debía entrar sin código, dio %v", n)
	}
	b.expect(204, "POST", "/api/auth/logout", nil)
	b.ip = "187.190.111.20"
	if n := next(); n != "code" {
		t.Fatalf("la red anterior ya no debía recordarse, dio %v", n)
	}
}
