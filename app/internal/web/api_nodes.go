package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ultraconsole/internal/account"
	"ultraconsole/internal/config"
	"ultraconsole/internal/nodes"
	"ultraconsole/internal/servers"
	"ultraconsole/internal/updater"
)

// Máquinas con agente: el panel autoriza, reenvía por el túnel y une las transferencias entre máquinas.

func agentIdentity(r *http.Request) *account.Identity {
	name, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-UC-User-Name"))
	return &account.Identity{User: &account.User{
		ID:    r.Header.Get("X-UC-User-ID"),
		Email: r.Header.Get("X-UC-User-Email"),
		Name:  string(name),
	}}
}

func hubUser(id *account.Identity) nodes.User {
	return nodes.User{ID: id.User.ID, Email: id.User.Email, Name: id.User.Name}
}

// remoteNode dice a qué máquina va la petición: la del servidor de la ruta o la de ?node=. "" es este panel.
func (a *serversAPI) remoteNode(r *http.Request) string {
	if a.hub == nil {
		return ""
	}
	if sid := r.PathValue("id"); sid != "" {
		return a.whereIs(r.Context(), sid)
	}
	return r.URL.Query().Get("node")
}

func (a *serversAPI) whereIs(ctx context.Context, sid string) string {
	if a.hub == nil {
		return ""
	}
	if _, err := a.m.Reg.Get(ctx, sid); err == nil {
		return ""
	}
	return a.hub.Find(ctx, sid)
}

// remoteViews: los servidores de las máquinas vinculadas que la cuenta puede ver, con la máquina anotada.
// Si una máquina está desconectada se muestran igual (con su última información) para que no "desaparezcan".
func (a *serversAPI) remoteViews(r *http.Request, acc *account.Access) []any {
	a.hub.RefreshStale(r.Context(), 2*time.Second)
	list, err := a.hub.Nodes(r.Context())
	if err != nil {
		return nil
	}
	lists := a.hub.Lists()
	out := []any{}
	for _, n := range list {
		for _, raw := range lists[n.ID] {
			var v map[string]any
			if json.Unmarshal(raw, &v) != nil {
				continue
			}
			sid, _ := v["id"].(string)
			if sid == "" || !acc.AnyOn(sid) {
				continue
			}
			a.tagNodeInfo(v, n)
			out = append(out, v)
		}
	}
	return out
}

func (a *serversAPI) tagNodeInfo(v map[string]any, n nodes.Node) {
	v["node"] = map[string]any{"id": n.ID, "name": n.Name, "online": n.Online, "ip": n.Info.IP}
	if !n.Online {
		v["state"] = "offline"
		v["players"] = 0
		v["cpu"] = 0
		v["memMB"] = 0
		delete(v, "job")
	}
}

func (a *serversAPI) tagNode(v map[string]any, node string) {
	if n, err := a.hub.Node(context.Background(), node); err == nil {
		a.tagNodeInfo(v, *n)
	}
}

// remoteError es la respuesta de error de un agente, para mostrarla tal cual.
type remoteError struct {
	Status int
	Code   string `json:"error"`
	Field  string `json:"field"`
	Msg    string `json:"message"`
}

func (e *remoteError) Error() string { return e.Msg }

func readRemote(resp *http.Response, out any) error {
	if resp.StatusCode >= 300 {
		e := &remoteError{Status: resp.StatusCode}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(e)
		if e.Msg == "" {
			e.Msg = fmt.Sprintf("La máquina respondió %d.", resp.StatusCode)
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// call hace una petición JSON a un agente en nombre de la cuenta.
func (a *serversAPI) call(ctx context.Context, node, method, path string, id *account.Identity, in, out any) error {
	var body io.Reader
	hdr := nodes.UserHeader(hubUser(id))
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
		hdr.Set("Content-Type", "application/json")
	}
	resp, err := a.hub.Do(ctx, node, method, path, body, hdr)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return readRemote(resp, out)
}

// remoteJSON pide lo mismo a la máquina y deja retocar la respuesta antes de devolverla.
func (a *serversAPI) remoteJSON(w http.ResponseWriter, r *http.Request, node string, id *account.Identity, patch func(map[string]any)) {
	var v map[string]any
	if err := a.call(r.Context(), node, r.Method, r.URL.RequestURI(), id, nil, &v); err != nil {
		a.fail(w, err)
		return
	}
	patch(v)
	writeJSON(w, http.StatusOK, v)
}

// remoteJob: los trabajos de un agente llevan "máquina~" delante. Se pregunta allá y se aplica el mismo
// filtro que a los locales.
func (a *serversAPI) remoteJob(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	jid := r.PathValue("id")
	node := jid[:strings.IndexByte(jid, '~')]
	var j struct {
		ServerID string `json:"serverId"`
	}
	var raw json.RawMessage
	err := a.call(r.Context(), node, http.MethodGet, "/api/jobs/"+url.PathEscape(jid), id, nil, &raw)
	if err == nil {
		json.Unmarshal(raw, &j)
		acc, aerr := a.acc.svc.Access(r.Context(), id.User)
		if aerr != nil {
			writeError(w, a.log, aerr)
			return
		}
		if j.ServerID == "" || acc.AnyOn(j.ServerID) || acc.Has(account.PermServersCreate) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(raw)
			return
		}
	}
	var re *remoteError
	if err != nil && !errors.As(err, &re) {
		a.fail(w, err)
		return
	}
	writeJSON(w, 404, map[string]string{"error": "not_found", "message": "Ese trabajo ya no está disponible."})
}

/* ---------- Transferencias entre máquinas ---------- */

type transferEnds struct {
	src, dst         string // ids
	srcNode, dstNode string // "" = este panel
}

func (a *serversAPI) ends(ctx context.Context, src, dst string) transferEnds {
	return transferEnds{src: src, dst: dst, srcNode: a.whereIs(ctx, src), dstNode: a.whereIs(ctx, dst)}
}

// forwardBody reenvía la petición (cuyo cuerpo ya se leyó) a la máquina que tiene los dos servidores.
func (a *serversAPI) forwardBody(w http.ResponseWriter, r *http.Request, node string, id *account.Identity, req any) {
	b, _ := json.Marshal(req)
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	a.hub.Forward(w, r, node, hubUser(id))
}

func (a *serversAPI) packCheck(ctx context.Context, node, sid string, req servers.PackReq, id *account.Identity) (*servers.PackCheck, error) {
	if node == "" {
		return a.m.CheckPack(ctx, sid, req)
	}
	var out servers.PackCheck
	return &out, a.call(ctx, node, http.MethodPost, "/api/servers/"+url.PathEscape(sid)+"/files/pack/check", id, req, &out)
}

func (a *serversAPI) receiveCheck(ctx context.Context, node, sid string, req servers.ReceiveReq, id *account.Identity) (*servers.ReceiveCheck, error) {
	if node == "" {
		return a.m.CheckReceive(ctx, sid, req)
	}
	var out servers.ReceiveCheck
	return &out, a.call(ctx, node, http.MethodPost, "/api/servers/"+url.PathEscape(sid)+"/files/receive/check", id, req, &out)
}

// planAcross revisa los dos extremos antes de empezar.
func (a *serversAPI) planAcross(ctx context.Context, e transferEnds, req servers.TransferReq, id *account.Identity) (*servers.PackCheck, *servers.ReceiveCheck, error) {
	if req.To == "" || req.To == e.src {
		return nil, nil, &remoteError{Status: 400, Code: "invalid", Field: "to", Msg: "Elige otro servidor."}
	}
	pc, err := a.packCheck(ctx, e.srcNode, e.src, servers.PackReq{Paths: req.Paths, Move: req.Move}, id)
	if err != nil {
		return nil, nil, err
	}
	rc, err := a.receiveCheck(ctx, e.dstNode, e.dst, servers.ReceiveReq{Dest: req.Dest, Names: pc.Names, Bytes: pc.Bytes}, id)
	if err != nil {
		return nil, nil, err
	}
	if rc.Free > 0 && pc.Bytes+(512<<20) > rc.Free {
		return nil, nil, &remoteError{Status: 400, Code: "invalid", Field: "dest", Msg: fmt.Sprintf("No hay espacio en %s: lo elegido ocupa %s y quedan %s libres.", rc.Server, servers.MB(pc.Bytes, 0), servers.MB(rc.Free, 0))}
	}
	return pc, rc, nil
}

func (a *serversAPI) transferCheckAcross(w http.ResponseWriter, r *http.Request, id *account.Identity, req servers.TransferReq) bool {
	e := a.ends(r.Context(), r.PathValue("id"), req.To)
	if e.srcNode == e.dstNode {
		if e.srcNode == "" {
			return false
		}
		a.forwardBody(w, r, e.srcNode, id, req)
		return true
	}
	pc, rc, err := a.planAcross(r.Context(), e, req, id)
	if err != nil {
		a.fail(w, err)
		return true
	}
	writeJSON(w, http.StatusOK, servers.TransferCheck{Conflicts: rc.Conflicts, Bytes: pc.Bytes, Files: pc.Files})
	return true
}

func (a *serversAPI) transferAcross(w http.ResponseWriter, r *http.Request, id *account.Identity, req servers.TransferReq) bool {
	e := a.ends(r.Context(), r.PathValue("id"), req.To)
	if e.srcNode == e.dstNode {
		if e.srcNode == "" {
			return false
		}
		a.forwardBody(w, r, e.srcNode, id, req)
		return true
	}
	switch req.Conflict {
	case "", "replace", "keep", "skip":
	default:
		a.fail(w, &remoteError{Status: 400, Code: "invalid", Field: "conflict", Msg: "Opción no válida."})
		return true
	}
	pc, rc, err := a.planAcross(r.Context(), e, req, id)
	if err != nil {
		a.fail(w, err)
		return true
	}
	if req.Conflict == "" && len(rc.Conflicts) > 0 {
		a.fail(w, &remoteError{Status: 409, Code: "exists", Msg: "Ya hay elementos con el mismo nombre en " + rc.Server + "."})
		return true
	}
	title := "Transfiriendo a " + rc.Server
	job := a.m.Jobs.New("files-transfer", e.src, title)
	job.Plan(servers.Stage{Key: "transfer", Label: title})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		res, err := a.runAcross(ctx, job, e, req, pc, rc, id)
		if err != nil {
			job.Fail(err)
			return
		}
		job.Finish(res)
	}()
	started(w, job)
	return true
}

type countReader struct {
	r  io.Reader
	n  int64
	fn func(int64)
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	c.fn(c.n)
	return n, err
}

func (a *serversAPI) runAcross(ctx context.Context, job *servers.Job, e transferEnds, req servers.TransferReq, pc *servers.PackCheck, rc *servers.ReceiveCheck, id *account.Identity) (map[string]any, error) {
	job.Begin("transfer", job.Title)
	preq := servers.PackReq{Paths: req.Paths, Move: req.Move}
	rreq := servers.ReceiveReq{Dest: req.Dest, Names: pc.Names, Conflict: req.Conflict, Bytes: pc.Bytes}
	by := id.User.Email

	// Origen: un tar que se va leyendo mientras se envía. Nada queda guardado en el panel.
	var src io.ReadCloser
	if e.srcNode == "" {
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(a.m.WritePack(ctx, e.src, preq, pw)) }()
		src = pr
	} else {
		b, _ := json.Marshal(preq)
		hdr := nodes.UserHeader(hubUser(id))
		hdr.Set("Content-Type", "application/json")
		resp, err := a.hub.Do(ctx, e.srcNode, http.MethodPost, "/api/servers/"+url.PathEscape(e.src)+"/files/pack", bytes.NewReader(b), hdr)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			defer resp.Body.Close()
			return nil, readRemote(resp, nil)
		}
		src = resp.Body
	}
	defer src.Close()

	last := time.Now()
	total := pc.Bytes
	body := &countReader{r: src, fn: func(n int64) {
		if time.Since(last) > 300*time.Millisecond {
			last = time.Now()
			p := 0.0
			if total > 0 {
				p = min(0.99, float64(n)/float64(total))
			}
			job.Detail("transfer", servers.MB(min(n, total), total), p)
		}
	}}

	var res servers.ReceiveResult
	if e.dstNode == "" {
		out, err := a.m.Receive(ctx, e.dst, rreq, body, by)
		if err != nil {
			return nil, err
		}
		res = *out
	} else {
		q, _ := json.Marshal(rreq)
		hdr := nodes.UserHeader(hubUser(id))
		hdr.Set("Content-Type", "application/x-tar")
		resp, err := a.hub.Do(ctx, e.dstNode, http.MethodPost, "/api/servers/"+url.PathEscape(e.dst)+"/files/receive?req="+url.QueryEscape(string(q)), body, hdr)
		if err != nil {
			return nil, err
		}
		err = readRemote(resp, &res)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	job.Detail("transfer", servers.MB(total, total), 1)

	// Mover: el original se borra solo cuando todo llegó entero.
	if req.Move && len(res.Names) > 0 {
		var err error
		if e.srcNode == "" {
			err = a.m.RemovePaths(ctx, e.src, req.Paths, by)
		} else {
			err = a.call(ctx, e.srcNode, http.MethodPost, "/api/servers/"+url.PathEscape(e.src)+"/files/remove", id, map[string]any{"paths": req.Paths}, nil)
		}
		if err != nil {
			res.Effects = append(res.Effects, servers.Effect{Level: "warn", Text: "Se copió, pero el original sigue en " + pc.Server + ": " + err.Error()})
		}
	}
	if res.Effects == nil {
		res.Effects = []servers.Effect{}
	}
	if res.Skipped == nil {
		res.Skipped = []string{}
	}
	verb := "file.transfer"
	if req.Move {
		verb = "file.transfer.move"
	}
	if a.m.Audit != nil {
		a.m.Audit(by, verb, pc.Server, fmt.Sprintf("%d elementos (%d archivos) → %s:/%s", len(res.Names), pc.Files, rc.Server, req.Dest))
	}
	return map[string]any{"names": res.Names, "skipped": res.Skipped, "effects": res.Effects, "to": e.dst}, nil
}

/* ---------- Rutas propias del agente ---------- */

func (a *serversAPI) registerAgent(mux *http.ServeMux) {
	l := a.local
	mux.HandleFunc("GET /api/agent/info", l(anyone, a.agentInfo))
	mux.HandleFunc("POST /api/servers/{id}/files/pack/check", l(anyone, a.agentPackCheck))
	mux.HandleFunc("POST /api/servers/{id}/files/pack", l(anyone, a.agentPack))
	mux.HandleFunc("POST /api/servers/{id}/files/receive/check", l(anyone, a.agentReceiveCheck))
	mux.HandleFunc("POST /api/servers/{id}/files/receive", l(anyone, a.agentReceive))
	mux.HandleFunc("POST /api/servers/{id}/files/remove", l(anyone, a.agentRemove))
	mux.HandleFunc("POST /api/servers/{id}/net/join", l(anyone, a.agentNetJoin))
	mux.HandleFunc("POST /api/servers/{id}/net/leave", l(anyone, a.agentNetLeave))
}

func (a *serversAPI) agentNetJoin(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.NetJoinReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.JoinNet(r.Context(), r.PathValue("id"), req, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *serversAPI) agentNetLeave(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.NetLeaveReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.LeaveNet(r.Context(), r.PathValue("id"), req, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// netPeers deja que las redes del panel incluyan servidores de otras máquinas: el panel le pide a cada
// agente que configure el suyo.
type netPeers struct{ a *serversAPI }

func (p netPeers) node(ctx context.Context, sid string) (string, error) {
	if n := p.a.hub.Find(ctx, sid); n != "" {
		return n, nil
	}
	return "", servers.ErrNotFound
}

func (p netPeers) NetJoin(ctx context.Context, sid string, req servers.NetJoinReq, by string) error {
	node, err := p.node(ctx, sid)
	if err != nil {
		return err
	}
	id := &account.Identity{User: &account.User{Email: by}}
	err = p.a.call(ctx, node, http.MethodPost, "/api/servers/"+url.PathEscape(sid)+"/net/join", id, req, nil)
	p.a.hub.Refresh(ctx, node)
	return err
}

func (p netPeers) Players(ctx context.Context, sid string) (*servers.PlayersView, error) {
	node, err := p.node(ctx, sid)
	if err != nil {
		return nil, err
	}
	var out servers.PlayersView
	id := &account.Identity{User: &account.User{Email: "panel"}}
	if err := p.a.call(ctx, node, http.MethodGet, "/api/servers/"+url.PathEscape(sid)+"/players", id, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (p netPeers) NetLeave(ctx context.Context, sid string, req servers.NetLeaveReq, by string) error {
	node, err := p.node(ctx, sid)
	if err != nil {
		return err
	}
	id := &account.Identity{User: &account.User{Email: by}}
	err = p.a.call(ctx, node, http.MethodPost, "/api/servers/"+url.PathEscape(sid)+"/net/leave", id, req, nil)
	p.a.hub.Refresh(ctx, node)
	return err
}

func (a *serversAPI) agentInfo(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	mm := a.m.Machine(r.Context())
	writeJSON(w, http.StatusOK, nodes.Info{
		Hostname: mm.Host, OS: mm.OS, Arch: runtime.GOARCH, Version: a.version, Build: updater.Current.Build, IP: mm.IP, Cores: mm.Cores,
		RAMGB: float64(mm.RAMMB) / 1024, DiskGB: float64(mm.DiskMB) / 1024, FreeGB: float64(mm.FreeDiskMB) / 1024,
	})
}

func (a *serversAPI) agentPackCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.PackReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	out, err := a.m.CheckPack(r.Context(), r.PathValue("id"), req)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// lazyWriter manda la cabecera 200 recién con el primer byte: si falla antes, se responde un error normal.
type lazyWriter struct {
	w       http.ResponseWriter
	started bool
}

func (l *lazyWriter) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		l.w.Header().Set("Content-Type", "application/x-tar")
		l.w.WriteHeader(http.StatusOK)
	}
	return l.w.Write(p)
}

func (a *serversAPI) agentPack(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.PackReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	lw := &lazyWriter{w: w}
	if err := a.m.WritePack(r.Context(), r.PathValue("id"), req, lw); err != nil {
		if lw.started {
			// Ya se mandó parte: se corta el flujo para que el otro lado no lo tome por completo.
			panic(http.ErrAbortHandler)
		}
		a.fail(w, err)
	}
}

func (a *serversAPI) agentReceiveCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.ReceiveReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	out, err := a.m.CheckReceive(r.Context(), r.PathValue("id"), req)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *serversAPI) agentReceive(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.ReceiveReq
	if err := json.Unmarshal([]byte(r.URL.Query().Get("req")), &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": "Petición no válida."})
		return
	}
	out, err := a.m.Receive(r.Context(), r.PathValue("id"), req, r.Body, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *serversAPI) agentRemove(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.RemovePaths(r.Context(), r.PathValue("id"), req.Paths, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

/* ---------- API de máquinas (panel) ---------- */

func (a *serversAPI) registerNodes(mux *http.ServeMux) {
	l := a.local
	mux.HandleFunc("GET /api/nodes", l(global(account.PermServersCreate), a.nodesList))
	mux.HandleFunc("POST /api/nodes/invites", l(global(account.PermServersCreate), a.nodeInvite))
	mux.HandleFunc("DELETE /api/nodes/invites/{iid}", l(global(account.PermServersCreate), a.nodeInviteCancel))
	mux.HandleFunc("PATCH /api/nodes/{nid}", l(global(account.PermServersCreate), a.nodeRename))
	mux.HandleFunc("DELETE /api/nodes/{nid}", l(global(account.PermServersRemove), a.nodeRemove))
	// Sin sesión: los usa el agente. La prueba es el código (de un solo uso) o la clave de la máquina.
	mux.HandleFunc("POST "+nodes.JoinPath, a.nodeJoin)
	mux.HandleFunc("GET "+nodes.ConnectPath, a.nodeConnect)
	mux.HandleFunc("GET /api/nodes/binary", a.nodeBinary)
}

func (a *serversAPI) nodeFail(w http.ResponseWriter, err error) {
	var ue *nodes.UserError
	if errors.As(err, &ue) {
		writeJSON(w, ue.Status, map[string]string{"error": ue.Code, "message": ue.Msg})
		return
	}
	a.fail(w, err)
}

func (a *serversAPI) nodesList(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	list, err := a.hub.Nodes(r.Context())
	if err != nil {
		a.nodeFail(w, err)
		return
	}
	inv, err := a.hub.Invites(r.Context())
	if err != nil {
		a.nodeFail(w, err)
		return
	}
	// La última versión publicada y sus comandos por arquitectura: cada máquina se actualiza con los de la suya.
	var upd any
	if last := a.upd.Fresh(r.Context()); last != nil && last.Manifest != nil {
		m := last.Manifest
		upd = map[string]any{"info": m.Info(), "commands": map[string]*updater.Commands{
			"amd64": updater.CommandsFor(m, "amd64"), "arm64": updater.CommandsFor(m, "arm64"),
		}}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": list, "invites": inv, "arch": runtime.GOARCH, "update": upd})
}

func (a *serversAPI) nodeInvite(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	tok, inv, err := a.hub.CreateInvite(r.Context(), req.Name, id.User.Email)
	if err != nil {
		a.nodeFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "invite": inv})
}

func (a *serversAPI) nodeInviteCancel(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.hub.CancelInvite(r.Context(), r.PathValue("iid"), id.User.Email); err != nil {
		a.nodeFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *serversAPI) nodeRename(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.hub.Rename(r.Context(), r.PathValue("nid"), req.Name, id.User.Email); err != nil {
		a.nodeFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *serversAPI) nodeRemove(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.hub.Remove(r.Context(), r.PathValue("nid"), id.User.Email); err != nil {
		a.nodeFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *serversAPI) nodeJoin(w http.ResponseWriter, r *http.Request) {
	var req nodes.JoinReq
	if err := decodeN(r, &req, 64<<10); err != nil {
		writeError(w, a.log, err)
		return
	}
	res, err := a.hub.Join(r.Context(), req, a.acc.client(r).IP)
	if err != nil {
		a.nodeFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *serversAPI) nodeConnect(w http.ResponseWriter, r *http.Request) {
	a.hub.ServeConnect(w, r, a.acc.client(r).IP)
}

// nodeBinary entrega este mismo programa a quien tiene un código vigente, para instalar el agente.
func (a *serversAPI) nodeBinary(w http.ResponseWriter, r *http.Request) {
	if !a.hub.Allow("bin:"+a.acc.client(r).IP, 20, 10*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited", "message": "Demasiados intentos. Espera unos minutos."})
		return
	}
	if !a.hub.ValidInvite(r.Context(), r.URL.Query().Get("t")) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bad_token", "message": "Ese código ya no sirve. Genera otro desde el panel."})
		return
	}
	// La máquina dice su arquitectura (uname -m). Si es la del panel va el binario instalado (o, en desarrollo,
	// el que corre); si no, el de esa arquitectura que vino con la instalación.
	arch := map[string]string{"": runtime.GOARCH, "x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[strings.ToLower(r.URL.Query().Get("arch"))]
	if arch == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "arch", "message": "UltraConsole funciona en máquinas x86_64 (amd64) y arm64."})
		return
	}
	exe := config.BinPath
	if arch != runtime.GOARCH {
		exe = filepath.Join(config.ArchDir, "ultraconsole-linux-"+arch)
		if _, err := os.Stat(exe); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "arch", "message": "Este panel no tiene el binario para " + arch + ". Reinstala el panel con el paquete que trae las dos arquitecturas."})
			return
		}
	} else if _, err := os.Stat(exe); err != nil {
		if exe, err = os.Executable(); err != nil {
			a.fail(w, err)
			return
		}
	}
	f, err := os.Open(exe)
	if err != nil {
		a.fail(w, err)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="ultraconsole"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "ultraconsole", st.ModTime(), f)
}
