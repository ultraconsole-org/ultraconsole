package web

import (
	"net/http"
	"runtime"

	"ultraconsole/internal/account"
	"ultraconsole/internal/updater"
)

// Actualizaciones del panel. Todo es del propietario y se responde aquí (las máquinas remotas se actualizan
// con los comandos de su arquitectura, en Máquinas).
func (a *serversAPI) registerUpdates(mux *http.ServeMux) {
	l := a.local
	mux.HandleFunc("GET /api/panel/updates", l(ownerOnly, a.updatesView))
	mux.HandleFunc("POST /api/panel/updates/check", l(ownerOnly, a.updatesCheck))
}

func (a *serversAPI) updatesView(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	hist := updater.ReadHistory(a.m.Cfg.DataDir)
	canBack := false
	for _, e := range hist {
		if e.OK && e.Backup != "" {
			canBack = true
			break
		}
	}
	last := a.upd.Fresh(r.Context())
	var cmds *updater.Commands
	if last != nil && last.Available && last.Manifest != nil {
		cmds = updater.CommandsFor(last.Manifest, runtime.GOARCH)
	}
	writeJSON(w, 200, map[string]any{
		"current":  updater.Current,
		"dev":      updater.Current.Dev(),
		"last":     last,
		"commands": cmds,
		"progress": a.upd.Progress(),
		"history":  hist,
		"rollback": map[string]any{"available": canBack, "command": "sudo ultraconsole rollback"},
		"repo":     "https://github.com/" + updater.Repo,
	})
}

func (a *serversAPI) updatesCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	writeJSON(w, 200, a.upd.Check(r.Context()))
}
