package web

import (
	"context"
	"net/http"
	"strings"

	"ultraconsole/internal/account"
	"ultraconsole/internal/updater"
)

// Actualizaciones del panel. Todo es del propietario y se responde aquí (los agentes se actualizan aparte).
func (a *serversAPI) registerUpdates(mux *http.ServeMux) {
	l := a.local
	mux.HandleFunc("GET /api/panel/updates", l(ownerOnly, a.updatesView))
	mux.HandleFunc("POST /api/panel/updates/check", l(ownerOnly, a.updatesCheck))
	mux.HandleFunc("POST /api/panel/updates/install", l(ownerOnly, a.updatesInstall))
	mux.HandleFunc("POST /api/panel/updates/auto", l(ownerOnly, a.updatesAuto))
	mux.HandleFunc("POST /api/panel/updates/rollback", l(ownerOnly, a.updatesRollback))
}

type historyView struct {
	updater.Entry
	CanRollback bool `json:"canRollback"`
}

// AutoUpdate: lo que se eligió en Ajustes del panel; si nunca se tocó, lo del instalador.
func AutoUpdate(ctx context.Context, a *serversAPI) bool {
	if v, ok := a.m.Reg.Setting(ctx, "auto_update"); ok && v != "" {
		return v == "on"
	}
	return !a.m.Cfg.NoAutoUpdate
}

func (a *serversAPI) updatesView(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	ctx := r.Context()
	prog, running := a.upd.Progress()
	hist := updater.ReadHistory(a.m.Cfg.DataDir)
	out := make([]historyView, 0, len(hist))
	// Solo se conservan los últimos respaldos: los más viejos ya no se pueden usar.
	left := 5
	for _, e := range hist {
		v := historyView{Entry: e}
		if e.OK && e.Backup != "" && left > 0 {
			v.CanRollback = true
			left--
		}
		out = append(out, v)
	}
	writeJSON(w, 200, map[string]any{
		"current":  updater.Current,
		"dev":      updater.Current.Dev(),
		"auto":     AutoUpdate(ctx, a),
		"last":     a.upd.Last(),
		"progress": prog,
		"running":  running,
		"history":  out,
		"helper":   a.m.Helper.Available(ctx),
		"repo":     "https://github.com/" + updater.Repo,
	})
}

func (a *serversAPI) updatesCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	writeJSON(w, 200, a.upd.Check(r.Context()))
}

func (a *serversAPI) updatesInstall(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if !a.m.Helper.Available(r.Context()) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "helper", "message": "Instalar versiones desde el panel necesita el ayudante root. Se instala con: sudo ultraconsole update"})
		return
	}
	if err := a.upd.Start(r.Context(), id.User.Email); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "busy", "message": err.Error()})
		return
	}
	a.m.Audit(id.User.Email, "panel.update", "panel", "instalación iniciada")
	writeJSON(w, 202, map[string]bool{"ok": true})
}

func (a *serversAPI) updatesAuto(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	v := map[bool]string{true: "on", false: "off"}[req.On]
	if err := a.m.Reg.SetSetting(r.Context(), "auto_update", v); err != nil {
		writeError(w, a.log, err)
		return
	}
	a.m.Audit(id.User.Email, "panel.settings", "panel", "actualizaciones automáticas: "+v)
	writeJSON(w, 200, map[string]bool{"on": req.On})
}

func (a *serversAPI) updatesRollback(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		ID       string `json:"id"`
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.acc.svc.StepUpStrict(r.Context(), id, req.Code, req.Password, a.acc.client(r)); err != nil {
		writeError(w, a.log, err)
		return
	}
	if _, running := a.upd.Progress(); running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "busy", "message": "Ya hay una actualización en curso."})
		return
	}
	if err := a.upd.Rollback(context.WithoutCancel(r.Context()), strings.TrimSpace(req.ID), id.User.Email); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": err.Error()})
		return
	}
	a.m.Audit(id.User.Email, "panel.rollback", "panel", req.ID)
	writeJSON(w, 202, map[string]bool{"ok": true})
}
