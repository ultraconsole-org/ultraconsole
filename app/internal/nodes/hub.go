package nodes

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
)

// Lado del panel: máquinas vinculadas, códigos para vincular y los túneles abiertos.

type Info struct {
	Hostname string  `json:"hostname"`
	OS       string  `json:"os"`
	Arch     string  `json:"arch"`
	Version  string  `json:"version"`
	Build    int     `json:"build,omitempty"`
	IP       string  `json:"ip"`
	Cores    int     `json:"cores"`
	RAMGB    float64 `json:"ramGB"`
	DiskGB   float64 `json:"diskGB"`
	FreeGB   float64 `json:"freeDiskGB"`
}

type Node struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	Since    int64  `json:"since,omitempty"` // conectada desde
	LastSeen int64  `json:"lastSeen,omitempty"`
	Created  int64  `json:"createdAt"`
	By       string `json:"by"`
	Servers  int    `json:"servers"`
	Info     Info   `json:"info"`
	Key      string `json:"fingerprint"`
}

type Invite struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Expires int64  `json:"expires"`
	By      string `json:"by"`
}

// UserError es un error que se puede mostrar tal cual.
type UserError struct {
	Status int
	Code   string
	Msg    string
}

func (e *UserError) Error() string { return e.Msg }

var (
	errToken   = &UserError{400, "bad_token", "Ese código no sirve: ya se usó, venció o está mal copiado. Genera otro desde el panel."}
	errGone    = &UserError{410, "node_gone", "Esta máquina ya no está vinculada al panel."}
	errOffline = &UserError{502, "node_offline", "La máquina no está conectada en este momento."}
)

const tokenTTL = time.Hour

type link struct {
	cc    *http2.ClientConn
	raw   net.Conn
	since time.Time
}

type Hub struct {
	DB      *sql.DB
	Log     *slog.Logger
	Version string
	Audit   func(actor, action, target, detail string)

	key  ed25519.PrivateKey
	cert tls.Certificate

	mu      sync.Mutex
	links   map[string]*link
	owner   map[string]string            // servidor → máquina
	lists   map[string][]json.RawMessage // máquina → servidores (última lista conocida)
	fresh   map[string]time.Time         // cuándo llegó esa lista
	limiter map[string][]time.Time
}

func NewHub(db *sql.DB, secret []byte, log *slog.Logger, version string) (*Hub, error) {
	k := PanelKey(secret)
	cert, err := selfCert(k)
	if err != nil {
		return nil, err
	}
	h := &Hub{DB: db, Log: log, Version: version, key: k, cert: cert, links: map[string]*link{}, owner: map[string]string{}, lists: map[string][]json.RawMessage{}, fresh: map[string]time.Time{}, limiter: map[string][]time.Time{}}
	h.loadLists()
	return h, nil
}

func (h *Hub) PublicKey() ed25519.PublicKey { return h.key.Public().(ed25519.PublicKey) }

func (h *Hub) audit(by, action, target, detail string) {
	if h.Audit != nil {
		h.Audit(by, action, target, detail)
	}
}

func hashToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

func randID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Allow limita los intentos por IP de los endpoints sin sesión.
func (h *Hub) Allow(ip string, max int, per time.Duration) bool { return h.allow(ip, max, per) }

func (h *Hub) allow(ip string, max int, per time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	keep := h.limiter[ip][:0]
	for _, t := range h.limiter[ip] {
		if now.Sub(t) < per {
			keep = append(keep, t)
		}
	}
	if len(keep) >= max {
		h.limiter[ip] = keep
		return false
	}
	h.limiter[ip] = append(keep, now)
	return true
}

/* ---------- Códigos para vincular ---------- */

// CreateInvite genera el código que se pega en la otra máquina. Lleva la huella de la clave del panel.
func (h *Hub) CreateInvite(ctx context.Context, name, by string) (string, *Invite, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 40 {
		return "", nil, &UserError{400, "name", "Ponle un nombre de hasta 40 caracteres."}
	}
	raw := make([]byte, 24)
	rand.Read(raw)
	tok := "ucm_" + base64.RawURLEncoding.EncodeToString(raw) + "." + Fingerprint(h.PublicKey())
	exp := time.Now().Add(tokenTTL).UnixMilli()
	hash := hashToken(tok)
	if _, err := h.DB.ExecContext(ctx, `INSERT INTO node_tokens (hash, name, expires_at, created_by, created_at) VALUES (?, ?, ?, ?, ?)`, hash, name, exp, by, time.Now().UnixMilli()); err != nil {
		return "", nil, err
	}
	h.audit(by, "node.invite", name, "")
	return tok, &Invite{ID: hash[:16], Name: name, Expires: exp, By: by}, nil
}

func (h *Hub) Invites(ctx context.Context) ([]Invite, error) {
	h.DB.ExecContext(ctx, `DELETE FROM node_tokens WHERE expires_at < ?`, time.Now().UnixMilli())
	rows, err := h.DB.QueryContext(ctx, `SELECT hash, name, expires_at, created_by FROM node_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var i Invite
		var hash string
		if err := rows.Scan(&hash, &i.Name, &i.Expires, &i.By); err != nil {
			return nil, err
		}
		i.ID = hash[:16]
		out = append(out, i)
	}
	return out, rows.Err()
}

func (h *Hub) CancelInvite(ctx context.Context, id, by string) error {
	if len(id) != 16 {
		return &UserError{404, "not_found", "Ese código ya no existe."}
	}
	res, err := h.DB.ExecContext(ctx, `DELETE FROM node_tokens WHERE substr(hash, 1, 16) = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &UserError{404, "not_found", "Ese código ya no existe."}
	}
	h.audit(by, "node.invite.cancel", id, "")
	return nil
}

// ValidInvite dice si el código sirve (para descargar el binario antes de vincular).
func (h *Hub) ValidInvite(ctx context.Context, tok string) bool {
	var n int
	h.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_tokens WHERE hash = ? AND expires_at > ?`, hashToken(tok), time.Now().UnixMilli()).Scan(&n)
	return n > 0
}

type JoinReq struct {
	Token string `json:"token"`
	Key   string `json:"key"`
	Info  Info   `json:"info"`
}

type JoinRes struct {
	NodeID   string `json:"nodeId"`
	Name     string `json:"name"`
	PanelKey string `json:"panelKey"`
}

// Join vincula una máquina: gasta el código y guarda la clave pública del agente.
func (h *Hub) Join(ctx context.Context, req JoinReq, ip string) (*JoinRes, error) {
	if !h.allow("join:"+ip, 10, 10*time.Minute) {
		return nil, &UserError{429, "rate_limited", "Demasiados intentos. Espera unos minutos."}
	}
	pub, err := DecodeKey(req.Key)
	if err != nil {
		return nil, &UserError{400, "key", "La clave del agente no es válida."}
	}
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var name, by string
	err = tx.QueryRowContext(ctx, `SELECT name, created_by FROM node_tokens WHERE hash = ? AND expires_at > ?`, hashToken(strings.TrimSpace(req.Token)), time.Now().UnixMilli()).Scan(&name, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errToken
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_tokens WHERE hash = ?`, hashToken(strings.TrimSpace(req.Token))); err != nil {
		return nil, err
	}
	var dup int
	tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM nodes WHERE pubkey = ?`, EncodeKey(pub)).Scan(&dup)
	if dup > 0 {
		return nil, &UserError{409, "exists", "Esta máquina ya está vinculada."}
	}
	id := randID(4)
	info, _ := json.Marshal(req.Info)
	now := time.Now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `INSERT INTO nodes (id, name, pubkey, info, servers, created_at, created_by, last_seen) VALUES (?, ?, ?, ?, '[]', ?, ?, ?)`,
		id, name, EncodeKey(pub), string(info), now, by, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	h.audit(by, "node.join", name, req.Info.Hostname+" "+ip)
	return &JoinRes{NodeID: id, Name: name, PanelKey: EncodeKey(h.PublicKey())}, nil
}

/* ---------- Máquinas ---------- */

func (h *Hub) Nodes(ctx context.Context) ([]Node, error) {
	rows, err := h.DB.QueryContext(ctx, `SELECT id, name, pubkey, info, created_at, created_by, last_seen FROM nodes ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		var n Node
		var key, info string
		if err := rows.Scan(&n.ID, &n.Name, &key, &info, &n.Created, &n.By, &n.LastSeen); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(info), &n.Info)
		if pk, err := DecodeKey(key); err == nil {
			n.Key = Fingerprint(pk)
		}
		h.mu.Lock()
		if l := h.links[n.ID]; l != nil {
			n.Online, n.Since = true, l.since.UnixMilli()
		}
		n.Servers = len(h.lists[n.ID])
		h.mu.Unlock()
		out = append(out, n)
	}
	return out, rows.Err()
}

func (h *Hub) Node(ctx context.Context, id string) (*Node, error) {
	list, err := h.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range list {
		if n.ID == id {
			return &n, nil
		}
	}
	return nil, &UserError{404, "not_found", "Esa máquina no existe."}
}

func (h *Hub) Rename(ctx context.Context, id, name, by string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 40 {
		return &UserError{400, "name", "Ponle un nombre de hasta 40 caracteres."}
	}
	res, err := h.DB.ExecContext(ctx, `UPDATE nodes SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &UserError{404, "not_found", "Esa máquina no existe."}
	}
	h.audit(by, "node.rename", id, name)
	return nil
}

// Remove desvincula la máquina: se corta el túnel y su clave deja de valer. Sus servidores siguen
// funcionando allá; para volver a administrarlos hay que vincularla de nuevo.
func (h *Hub) Remove(ctx context.Context, id, by string) error {
	n, err := h.Node(ctx, id)
	if err != nil {
		return err
	}
	if _, err := h.DB.ExecContext(ctx, `DELETE FROM nodes WHERE id = ?`, id); err != nil {
		return err
	}
	h.mu.Lock()
	if l := h.links[id]; l != nil {
		l.raw.Close()
		delete(h.links, id)
	}
	for s, nd := range h.owner {
		if nd == id {
			delete(h.owner, s)
		}
	}
	delete(h.lists, id)
	h.mu.Unlock()
	h.audit(by, "node.remove", n.Name, "")
	return nil
}

func (h *Hub) Online(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.links[id] != nil
}

func (h *Hub) NodeName(ctx context.Context, id string) string {
	var name string
	h.DB.QueryRowContext(ctx, `SELECT name FROM nodes WHERE id = ?`, id).Scan(&name)
	return name
}

/* ---------- Servidores de cada máquina ---------- */

func (h *Hub) loadLists() {
	rows, err := h.DB.Query(`SELECT id, servers FROM nodes`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if rows.Scan(&id, &raw) != nil {
			continue
		}
		var list []json.RawMessage
		json.Unmarshal([]byte(raw), &list)
		h.setList(id, list, false)
	}
}

func (h *Hub) setList(node string, list []json.RawMessage, save bool) {
	h.mu.Lock()
	for s, nd := range h.owner {
		if nd == node {
			delete(h.owner, s)
		}
	}
	for _, raw := range list {
		var v struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &v) == nil && v.ID != "" {
			h.owner[v.ID] = node
		}
	}
	h.lists[node] = list
	if save {
		h.fresh[node] = time.Now()
	}
	h.mu.Unlock()
	if save {
		b, _ := json.Marshal(list)
		h.DB.Exec(`UPDATE nodes SET servers = ?, last_seen = ? WHERE id = ?`, string(b), time.Now().UnixMilli(), node)
	}
}

// NodeOf dice en qué máquina está un servidor ("" si no es de ninguna máquina vinculada).
func (h *Hub) NodeOf(serverID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.owner[serverID]
}

// Find busca un servidor que no se conoce todavía (recién creado en otra máquina).
func (h *Hub) Find(ctx context.Context, serverID string) string {
	if n := h.NodeOf(serverID); n != "" {
		return n
	}
	h.mu.Lock()
	ids := make([]string, 0, len(h.links))
	for id := range h.links {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	for _, id := range ids {
		h.Refresh(ctx, id)
	}
	return h.NodeOf(serverID)
}

// Refresh vuelve a pedir la lista de servidores a la máquina.
func (h *Hub) Refresh(ctx context.Context, node string) ([]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	resp, err := h.Do(ctx, node, http.MethodGet, "/api/servers", nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("la máquina respondió %d", resp.StatusCode)
	}
	var list []json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&list); err != nil {
		return nil, err
	}
	h.setList(node, list, true)
	return list, nil
}

// RefreshStale vuelve a pedir, en paralelo, la lista de las máquinas conectadas cuya lista tiene más de age.
// Así el estado de los servidores remotos (encendido, jugadores) está al día cuando se mira la lista.
func (h *Hub) RefreshStale(ctx context.Context, age time.Duration) {
	h.mu.Lock()
	var ids []string
	for id := range h.links {
		if time.Since(h.fresh[id]) > age {
			ids = append(ids, id)
		}
	}
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			h.Refresh(c, id)
		}()
	}
	wg.Wait()
}

// Lists devuelve la última lista conocida de cada máquina (también de las desconectadas).
func (h *Hub) Lists() map[string][]json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string][]json.RawMessage, len(h.lists))
	for k, v := range h.lists {
		out[k] = v
	}
	return out
}

/* ---------- Túnel ---------- */

// ServeConnect recibe el túnel de un agente. Sin sesión: la prueba es la clave del agente, dentro del TLS.
func (h *Hub) ServeConnect(w http.ResponseWriter, r *http.Request, ip string) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), upgradeProto) {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return
	}
	if !h.allow("connect:"+ip, 30, time.Minute) {
		http.Error(w, "demasiados intentos", http.StatusTooManyRequests)
		return
	}
	id := r.Header.Get("X-UC-Node")
	var key string
	if err := h.DB.QueryRowContext(r.Context(), `SELECT pubkey FROM nodes WHERE id = ?`, id).Scan(&key); err != nil {
		http.Error(w, errGone.Msg, http.StatusGone)
		return
	}
	peer, err := DecodeKey(key)
	if err != nil {
		http.Error(w, errGone.Msg, http.StatusGone)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "este servidor no permite túneles", http.StatusInternalServerError)
		return
	}
	raw, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	raw.SetDeadline(time.Time{})
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + upgradeProto + "\r\nConnection: Upgrade\r\n\r\n")
	if err := rw.Flush(); err != nil {
		raw.Close()
		return
	}
	conn := tls.Server(&bufConn{Conn: raw, r: rw.Reader}, serverTLS(h.cert, peer))
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	if err := conn.Handshake(); err != nil {
		h.Log.Warn("máquina: túnel rechazado", "node", id, "ip", ip, "err", err)
		raw.Close()
		return
	}
	raw.SetDeadline(time.Time{})
	t := &http2.Transport{ReadIdleTimeout: 30 * time.Second, PingTimeout: 15 * time.Second, AllowHTTP: true}
	cc, err := t.NewClientConn(conn)
	if err != nil {
		conn.Close()
		return
	}
	l := &link{cc: cc, raw: conn, since: time.Now()}
	h.mu.Lock()
	if old := h.links[id]; old != nil {
		old.raw.Close()
	}
	h.links[id] = l
	h.mu.Unlock()
	h.Log.Info("máquina conectada", "node", id, "ip", ip)
	go h.watch(id, l, ip)
}

func (h *Hub) watch(id string, l *link, ip string) {
	ctx := context.Background()
	// Lo primero: qué máquina es y qué servidores tiene.
	if resp, err := h.Do(ctx, id, http.MethodGet, "/api/agent/info", nil, nil); err == nil {
		var info Info
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info) == nil {
			if info.IP == "" {
				info.IP = ip
			}
			b, _ := json.Marshal(info)
			h.DB.Exec(`UPDATE nodes SET info = ?, last_seen = ? WHERE id = ?`, string(b), time.Now().UnixMilli(), id)
		}
		resp.Body.Close()
	}
	h.Refresh(ctx, id)
	tk := time.NewTicker(5 * time.Second)
	defer tk.Stop()
	n := 0
	for range tk.C {
		h.mu.Lock()
		cur := h.links[id]
		h.mu.Unlock()
		if cur != l {
			return
		}
		if st := l.cc.State(); st.Closed || st.Closing || !l.cc.CanTakeNewRequest() {
			h.mu.Lock()
			if h.links[id] == l {
				delete(h.links, id)
			}
			h.mu.Unlock()
			l.raw.Close()
			h.DB.Exec(`UPDATE nodes SET last_seen = ? WHERE id = ?`, time.Now().UnixMilli(), id)
			h.Log.Info("máquina desconectada", "node", id)
			return
		}
		if n++; n%12 == 0 {
			h.Refresh(ctx, id)
		}
	}
}

// Do hace una petición al agente por su túnel.
func (h *Hub) Do(ctx context.Context, node, method, path string, body io.Reader, hdr http.Header) (*http.Response, error) {
	h.mu.Lock()
	l := h.links[node]
	h.mu.Unlock()
	if l == nil {
		return nil, errOffline
	}
	if body == nil {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://agent"+path, body)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := l.cc.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", errOffline, err)
	}
	return resp, nil
}

// User es quien pide, para que el agente lo anote en su auditoría y en lo leído.
type User struct{ ID, Email, Name string }

// UserHeader: quién pide, en las cabeceras que lee el agente.
func UserHeader(u User) http.Header {
	hdr := http.Header{}
	hdr.Set("X-UC-User-ID", u.ID)
	hdr.Set("X-UC-User-Email", u.Email)
	hdr.Set("X-UC-User-Name", base64.StdEncoding.EncodeToString([]byte(u.Name)))
	return hdr
}

var passReq = []string{"Content-Type", "Accept", "Range", "If-None-Match", "If-Modified-Since"}
var passResp = []string{"Content-Type", "Content-Disposition", "Content-Length", "Cache-Control", "Content-Range", "Accept-Ranges", "Etag", "Last-Modified"}

// Forward reenvía la petición del navegador al agente y devuelve su respuesta tal cual, sin guardarla.
func (h *Hub) Forward(w http.ResponseWriter, r *http.Request, node string, u User) {
	hdr := UserHeader(u)
	for _, k := range passReq {
		if v := r.Header.Values(k); len(v) > 0 {
			hdr[k] = v
		}
	}
	var body io.Reader = r.Body
	if r.ContentLength == 0 && r.Method == http.MethodGet {
		body = nil
	}
	h.mu.Lock()
	l := h.links[node]
	h.mu.Unlock()
	if l == nil {
		h.WriteOffline(w, r.Context(), node)
		return
	}
	if body == nil {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, "https://agent"+r.URL.RequestURI(), body)
	if err != nil {
		h.WriteOffline(w, r.Context(), node)
		return
	}
	req.ContentLength = r.ContentLength
	req.Header = hdr
	resp, err := l.cc.RoundTrip(req)
	if err != nil {
		h.WriteOffline(w, r.Context(), node)
		return
	}
	defer resp.Body.Close()
	for _, k := range passResp {
		if v := resp.Header.Values(k); len(v) > 0 {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(resp.StatusCode)
	rc := http.NewResponseController(w)
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			rc.Flush()
		}
		if err != nil {
			return
		}
	}
}

func (h *Hub) WriteOffline(w http.ResponseWriter, ctx context.Context, node string) {
	name := h.NodeName(ctx, node)
	msg := errOffline.Msg
	if name != "" {
		msg = name + " no está conectada en este momento."
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	json.NewEncoder(w).Encode(map[string]string{"error": "node_offline", "message": msg})
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufConn) Read(p []byte) (int, error) { return c.r.Read(p) }
