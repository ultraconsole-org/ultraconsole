package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ultraconsole/internal/account"
	"ultraconsole/internal/nodes"
	"ultraconsole/internal/servers"
)

// Migrar un servidor a otra máquina. El panel revisa los dos extremos, une el paquete del origen con la
// llegada en el destino (nada queda guardado en el camino) y al final cierra el original.

type migrateReq struct {
	Node      string `json:"node"` // "" = este panel
	Name      string `json:"name"`
	Port      int    `json:"port"`
	Workflows bool   `json:"workflows"`
	Backups   bool   `json:"backups"`
	History   bool   `json:"history"`
	Remove    bool   `json:"remove"`
	// Delete: además de quitarlo del panel, borrar la carpeta del original cuando la copia ya arrancó.
	// Es irreversible: pide el permiso de quitar servidores y el código o la contraseña.
	Delete   bool   `json:"delete"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

func (q migrateReq) opts() servers.MigrateOpts {
	return servers.MigrateOpts{Workflows: q.Workflows, Backups: q.Backups, History: q.History}
}

type migratePlan struct {
	sid, srcNode, dstNode string
	srcName, dstName      string // nombres de las máquinas
	src                   *servers.MigrateSource
	dst                   *servers.MigrateDest
}

func invalidField(field, msg string) error {
	return &remoteError{Status: 400, Code: "invalid", Field: field, Msg: msg}
}

func (a *serversAPI) machineName(ctx context.Context, node string) string {
	if node == "" {
		return "Este panel"
	}
	return a.hub.NodeName(ctx, node)
}

func (a *serversAPI) planMigration(ctx context.Context, sid string, q migrateReq, id *account.Identity) (*migratePlan, error) {
	if q.Delete {
		q.Remove = true
	}
	if a.hub == nil {
		return nil, invalidField("node", "No hay otras máquinas conectadas.")
	}
	p := &migratePlan{sid: sid, srcNode: a.whereIs(ctx, sid), dstNode: q.Node}
	if p.dstNode == p.srcNode {
		return nil, invalidField("node", "El servidor ya está en esa máquina: elige otra.")
	}
	if p.dstNode != "" {
		if _, err := a.hub.Node(ctx, p.dstNode); err != nil {
			return nil, invalidField("node", "Esa máquina ya no está vinculada.")
		}
		if !a.hub.Online(p.dstNode) {
			return nil, invalidField("node", a.machineName(ctx, p.dstNode)+" está desconectada.")
		}
	}
	if p.srcNode != "" && !a.hub.Online(p.srcNode) {
		return nil, invalidField("node", a.machineName(ctx, p.srcNode)+", donde está el servidor, está desconectada.")
	}
	p.srcName, p.dstName = a.machineName(ctx, p.srcNode), a.machineName(ctx, p.dstNode)

	var err error
	if p.srcNode == "" {
		p.src, err = a.m.MigrateInfo(ctx, sid)
	} else {
		p.src = &servers.MigrateSource{}
		err = a.call(ctx, p.srcNode, http.MethodPost, "/api/servers/"+url.PathEscape(sid)+"/migrate/info", id, nil, p.src)
	}
	if err != nil {
		return nil, err
	}

	// El nombre no puede chocar con otro servidor del panel, de ninguna máquina. Puede ser el mismo del
	// original solo si el original se quita del panel al terminar.
	name := strings.TrimSpace(q.Name)
	nid := servers.Slug(name)
	if nid == sid || strings.EqualFold(name, p.src.Record.Name) {
		if !q.Remove {
			return nil, invalidField("name", "Con el original en el panel, la copia necesita otro nombre.")
		}
	} else if _, err := a.m.Reg.Get(ctx, nid); err == nil || a.hub.Find(ctx, nid) != "" {
		return nil, invalidField("name", "Ya hay un servidor llamado así en el panel.")
	}

	body := map[string]any{"name": name, "port": q.Port}
	if p.dstNode == "" {
		p.dst, err = a.m.MigrateDestCheck(ctx, name, q.Port)
	} else {
		p.dst = &servers.MigrateDest{}
		err = a.call(ctx, p.dstNode, http.MethodPost, "/api/agent/migrate/check", id, body, p.dst)
	}
	if err != nil {
		return nil, err
	}
	if need := p.src.Total(q.opts()); p.dst.Free > 0 && need+(512<<20) > p.dst.Free {
		return nil, invalidField("node", fmt.Sprintf("No hay espacio en %s: hacen falta %s y quedan %s libres.", p.dstName, servers.MB(need, 0), servers.MB(p.dst.Free, 0)))
	}
	return p, nil
}

func (a *serversAPI) migrateCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var q migrateReq
	if err := decode(r, &q); err != nil {
		writeError(w, a.log, err)
		return
	}
	p, err := a.planMigration(r.Context(), r.PathValue("id"), q, id)
	if err != nil {
		a.fail(w, err)
		return
	}
	s := p.src
	writeJSON(w, http.StatusOK, map[string]any{
		"machine": p.dstName, "dir": p.dst.Dir, "port": p.dst.Port, "portNote": p.dst.PortNote, "free": p.dst.Free,
		"bytes": s.Bytes, "online": s.Online, "workflows": s.Workflows, "backups": s.Backups, "backupBytes": s.BackupBytes,
		"history": s.History, "historyBytes": s.HistoryBytes, "total": s.Total(q.opts()),
	})
}

func (a *serversAPI) migrate(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var q migrateReq
	if err := decode(r, &q); err != nil {
		writeError(w, a.log, err)
		return
	}
	if q.Delete {
		q.Remove = true
		acc, err := a.acc.svc.Access(r.Context(), id.User)
		if err != nil {
			writeError(w, a.log, err)
			return
		}
		if !acc.Has(account.PermServersRemove) && !acc.Can(r.PathValue("id"), "ajustes.remove") {
			a.fail(w, invalidField("delete", "No tienes permiso para borrar servidores."))
			return
		}
		if err := a.acc.svc.StepUp(r.Context(), id, q.Code, q.Password, a.acc.client(r)); err != nil {
			writeError(w, a.log, err)
			return
		}
	}
	p, err := a.planMigration(r.Context(), r.PathValue("id"), q, id)
	if err != nil {
		a.fail(w, err)
		return
	}
	if p.dst.PortNote != "" {
		a.fail(w, invalidField("port", p.dst.PortNote))
		return
	}
	name := strings.TrimSpace(q.Name)
	job := a.m.Jobs.New("migrate", p.sid, "Migrando "+p.src.Record.Name+" a "+p.dstName)
	job.Plan(
		servers.Stage{Key: "copy", Label: "Apagando y copiando a " + p.dstName},
		servers.Stage{Key: "boot", Label: "Encendiendo en " + p.dstName},
		servers.Stage{Key: "source", Label: "Original en " + p.srcName},
	)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
		defer cancel()
		res, err := a.runMigration(ctx, job, p, q, name, id)
		if err != nil {
			job.Fail(err)
			a.notifyOn(ctx, p.srcNode, p.sid, "error", "No se pudo migrar "+p.src.Record.Name, err.Error(), "/ajustes", id)
			return
		}
		job.Finish(res)
	}()
	started(w, job)
}

func (a *serversAPI) runMigration(ctx context.Context, job *servers.Job, p *migratePlan, q migrateReq, name string, id *account.Identity) (map[string]any, error) {
	by := id.User.Email
	o := q.opts()
	total := p.src.Total(o)
	restore := func() {
		if p.src.Online {
			a.finishSource(context.WithoutCancel(ctx), p, servers.MigrateDone{Restart: true}, id)
		}
	}

	// 1. El origen se apaga y empaqueta; el destino lo recibe mientras llega.
	job.Begin("copy", "")
	var src io.ReadCloser
	if p.srcNode == "" {
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(a.m.WriteMigration(ctx, p.sid, o, pw)) }()
		src = pr
	} else {
		b, _ := json.Marshal(o)
		hdr := nodes.UserHeader(hubUser(id))
		hdr.Set("Content-Type", "application/json")
		resp, err := a.hub.Do(ctx, p.srcNode, http.MethodPost, "/api/servers/"+url.PathEscape(p.sid)+"/migrate/pack", bytes.NewReader(b), hdr)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			defer resp.Body.Close()
			restore()
			return nil, readRemote(resp, nil)
		}
		src = resp.Body
	}
	defer src.Close()
	last := time.Now()
	body := &countReader{r: src, fn: func(n int64) {
		if time.Since(last) > 300*time.Millisecond {
			last = time.Now()
			job.Detail("copy", servers.MB(min(n, total), total), min(0.99, float64(n)/float64(max(total, 1))))
		}
	}}
	recv := servers.MigrateRecv{Name: name, Port: q.Port, Bytes: total, From: p.src.Record.Name + " · " + p.srcName, Record: p.src.Record}
	var dst servers.Server
	if p.dstNode == "" {
		s, err := a.m.ReceiveMigration(ctx, recv, body, by)
		if err != nil {
			restore()
			return nil, err
		}
		dst = *s
	} else {
		rq, _ := json.Marshal(recv)
		hdr := nodes.UserHeader(hubUser(id))
		hdr.Set("Content-Type", "application/x-tar")
		resp, err := a.hub.Do(ctx, p.dstNode, http.MethodPost, "/api/agent/migrate/receive?req="+url.QueryEscape(string(rq)), body, hdr)
		if err == nil {
			err = readRemote(resp, &dst)
			resp.Body.Close()
		}
		if err != nil {
			restore()
			return nil, err
		}
	}
	job.OK("copy", servers.MB(total, 0))

	// 2. Java, servicio y arranque en el destino.
	job.Begin("boot", "")
	var fin struct {
		Ready bool   `json:"ready"`
		Error string `json:"error"`
	}
	nid := url.PathEscape(dst.ID)
	if p.dstNode == "" {
		ready, err := a.m.FinishMigration(ctx, dst.ID)
		fin.Ready = ready
		if err != nil {
			fin.Error = err.Error()
		}
	} else if err := a.call(ctx, p.dstNode, http.MethodPost, "/api/agent/migrate/"+nid+"/finish", id, nil, &fin); err != nil {
		fin.Error = err.Error()
	}
	if fin.Error != "" {
		if !fin.Ready {
			// No llegó a quedar dado de alta: se deshace y el original vuelve a como estaba.
			if p.dstNode == "" {
				a.m.AbortMigration(context.WithoutCancel(ctx), dst.ID)
			} else {
				a.call(context.WithoutCancel(ctx), p.dstNode, http.MethodPost, "/api/agent/migrate/"+nid+"/abort", id, nil, nil)
			}
			restore()
			return nil, errors.New(fin.Error)
		}
		// Quedó copiado pero no arrancó: el original no se toca.
		restore()
		a.acc.svc.ShareServer(context.WithoutCancel(ctx), p.sid, dst.ID)
		return nil, fmt.Errorf("%s quedó en %s pero no arrancó; el original sigue en %s. %s", dst.Name, p.dstName, p.srcName, fin.Error)
	}
	job.OK("boot", fmt.Sprintf("Puerto %d", dst.Port))

	// 3. Los roles que veían el original ven la copia; el original deja de arrancar solo o sale del panel.
	job.Begin("source", "")
	a.acc.svc.ShareServer(ctx, p.sid, dst.ID)
	var warn string
	if err := a.finishSource(ctx, p, servers.MigrateDone{Remove: q.Remove, Files: q.Delete}, id); err != nil {
		warn = "El original no se pudo cerrar: " + err.Error()
		job.Skip("source", warn)
	} else if q.Delete {
		job.OK("source", "Borrado de "+p.srcName)
	} else if q.Remove {
		job.OK("source", "Quitado del panel. Sus archivos siguen en "+p.src.Dir)
	} else {
		job.OK("source", "Apagado y sin arranque automático")
	}
	// Las listas de servidores de las máquinas se ponen al día ya, no en la próxima vuelta.
	for _, n := range []string{p.srcNode, p.dstNode} {
		if n != "" {
			a.hub.Refresh(ctx, n)
		}
	}
	if a.m.Audit != nil {
		a.m.Audit(by, "server.migrate", p.src.Record.Name, fmt.Sprintf("%s → %s (%s)", p.srcName, p.dstName, dst.Name))
	}
	a.notifyOn(ctx, p.dstNode, dst.ID, "ok", dst.Name+" llegó a "+p.dstName, fmt.Sprintf("En línea en el puerto %d.", dst.Port), "/", id)
	return map[string]any{"id": dst.ID, "node": p.dstNode, "port": dst.Port, "warn": warn}, nil
}

func (a *serversAPI) finishSource(ctx context.Context, p *migratePlan, d servers.MigrateDone, id *account.Identity) error {
	if p.srcNode == "" {
		return a.m.FinishSource(ctx, p.sid, d, id.User.Email)
	}
	return a.call(ctx, p.srcNode, http.MethodPost, "/api/servers/"+url.PathEscape(p.sid)+"/migrate/source", id, d, nil)
}

// notifyOn deja un aviso en el servidor, esté donde esté.
func (a *serversAPI) notifyOn(ctx context.Context, node, sid, kind, title, body, to string, id *account.Identity) {
	ctx = context.WithoutCancel(ctx)
	if node == "" {
		a.m.Notify(ctx, sid, kind, title, body, to, "")
		return
	}
	a.call(ctx, node, http.MethodPost, "/api/servers/"+url.PathEscape(sid)+"/notifications", id, map[string]string{"kind": kind, "title": title, "body": body, "to": to}, nil)
}

/* ---------- Del lado del agente (solo las llama el panel, por el túnel) ---------- */

func (a *serversAPI) registerMigrateAgent(mux *http.ServeMux) {
	l := a.local
	mux.HandleFunc("POST /api/servers/{id}/migrate/info", l(anyone, a.agentMigrateInfo))
	mux.HandleFunc("POST /api/servers/{id}/migrate/pack", l(anyone, a.agentMigratePack))
	mux.HandleFunc("POST /api/servers/{id}/migrate/source", l(anyone, a.agentMigrateSource))
	mux.HandleFunc("POST /api/agent/migrate/check", l(anyone, a.agentMigrateCheck))
	mux.HandleFunc("POST /api/agent/migrate/receive", l(anyone, a.agentMigrateReceive))
	mux.HandleFunc("POST /api/agent/migrate/{nid}/finish", l(anyone, a.agentMigrateFinish))
	mux.HandleFunc("POST /api/agent/migrate/{nid}/abort", l(anyone, a.agentMigrateAbort))
}

func (a *serversAPI) agentMigrateInfo(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	out, err := a.m.MigrateInfo(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *serversAPI) agentMigratePack(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var o servers.MigrateOpts
	if err := decode(r, &o); err != nil {
		writeError(w, a.log, err)
		return
	}
	lw := &lazyWriter{w: w}
	if err := a.m.WriteMigration(r.Context(), r.PathValue("id"), o, lw); err != nil {
		if lw.started {
			panic(http.ErrAbortHandler)
		}
		a.fail(w, err)
	}
}

func (a *serversAPI) agentMigrateSource(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var d servers.MigrateDone
	if err := decode(r, &d); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.FinishSource(r.Context(), r.PathValue("id"), d, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *serversAPI) agentMigrateCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var q struct {
		Name string `json:"name"`
		Port int    `json:"port"`
	}
	if err := decode(r, &q); err != nil {
		writeError(w, a.log, err)
		return
	}
	out, err := a.m.MigrateDestCheck(r.Context(), q.Name, q.Port)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *serversAPI) agentMigrateReceive(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.MigrateRecv
	if err := json.Unmarshal([]byte(r.URL.Query().Get("req")), &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": "Petición no válida."})
		return
	}
	s, err := a.m.ReceiveMigration(r.Context(), req, r.Body, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (a *serversAPI) agentMigrateFinish(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	ready, err := a.m.FinishMigration(r.Context(), r.PathValue("nid"))
	out := map[string]any{"ready": ready}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *serversAPI) agentMigrateAbort(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.m.AbortMigration(r.Context(), r.PathValue("nid")); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
