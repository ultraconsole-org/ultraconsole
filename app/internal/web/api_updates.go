package web

import (
	"context"
	"net/http"

	"ultraconsole/internal/account"
	"ultraconsole/internal/updater"
)

// Actualizaciones del panel. Todo es del propietario y se responde aquí (los agentes se actualizan aparte).
func (a *serversAPI) registerUpdates(mux *http.ServeMux) {
	l := a.local
	mux.HandleFunc("GET /api/panel/updates", l(ownerOnly, a.updatesView))
	mux.HandleFunc("POST /api/panel/updates/check", l(ownerOnly, a.updatesCheck))
	mux.HandleFunc("POST /api/panel/updates/download", l(ownerOnly, a.updatesDownload))
	mux.HandleFunc("POST /api/panel/updates/auto", l(ownerOnly, a.updatesAuto))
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
	canBack := false
	for _, e := range hist {
		if e.OK && e.Backup != "" {
			canBack = true
			break
		}
	}
	writeJSON(w, 200, map[string]any{
		"current":  updater.Current,
		"dev":      updater.Current.Dev(),
		"auto":     AutoUpdate(ctx, a),
		"last":     a.upd.Last(),
		"progress": prog,
		"running":  running,
		"history":  hist,
		"staged":   a.upd.Staged(),
		"rollback": map[string]any{"available": canBack, "command": "sudo ultraconsole rollback"},
		"repo":     "https://github.com/" + updater.Repo,
	})
}

func (a *serversAPI) updatesCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	writeJSON(w, 200, a.upd.Check(r.Context()))
}

func (a *serversAPI) updatesDownload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.upd.Start(r.Context(), id.User.Email); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "busy", "message": err.Error()})
		return
	}
	a.m.Audit(id.User.Email, "panel.update", "panel", "descarga iniciada")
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
	a.m.Audit(id.User.Email, "panel.settings", "panel", "descarga automática de versiones: "+v)
	writeJSON(w, 200, map[string]bool{"on": req.On})
}
