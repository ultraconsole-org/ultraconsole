package web

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ultraconsole/internal/account"
	"ultraconsole/internal/helper"
	"ultraconsole/internal/mc"
	"ultraconsole/internal/nodes"
	"ultraconsole/internal/servers"
	"ultraconsole/internal/updater"
)

// serversAPI traduce HTTP a llamadas del gestor de servidores.
type serversAPI struct {
	m   *servers.Manager
	acc *accountAPI
	log *slog.Logger
	// hub: en el panel, las máquinas con agente. agent: este proceso es un agente (sin cuentas propias).
	hub     *nodes.Hub
	agent   bool
	version string
	upd     *updater.Service
}

func (a *serversAPI) register(mux *http.ServeMux) {
	// g: si el servidor (o ?node=) es de otra máquina, se reenvía allá después de comprobar los permisos.
	// l: se responde siempre aquí (el panel une o adapta lo que hace falta).
	g, l := a.guard, a.local
	mux.HandleFunc("GET /api/machine", g(anyone, a.machine))
	mux.HandleFunc("GET /api/catalog/{sw}", l(anyone, a.versions))
	mux.HandleFunc("POST /api/catalog/via", l(anyone, a.via))
	mux.HandleFunc("GET /api/ports/{port}", g(anywhere(account.PermServersCreate, "ajustes.edit", "red.edit"), a.port))
	mux.HandleFunc("GET /api/fs", g(global(account.PermServersCreate), a.browse))
	mux.HandleFunc("GET /api/names", g(global(account.PermServersCreate), a.nameCheck))
	mux.HandleFunc("POST /api/inspect", g(global(account.PermServersCreate), a.inspect))
	mux.HandleFunc("POST /api/uploads", g(anywhere(account.PermServersCreate, "mundos.edit", "plugins.edit", "archivos.edit", "datapacks.edit"), a.upload))

	mux.HandleFunc("GET /api/servers", l(anyone, a.list))
	mux.HandleFunc("POST /api/servers/create", g(global(account.PermServersCreate), a.create))
	mux.HandleFunc("POST /api/servers/connect", g(global(account.PermServersCreate), a.connect))
	mux.HandleFunc("POST /api/servers/proxy", g(global(account.PermServersCreate), a.proxy))
	mux.HandleFunc("GET /api/servers/{id}", l(anyOn, a.get))
	mux.HandleFunc("PATCH /api/servers/{id}", g(serverPatch, a.update))
	mux.HandleFunc("POST /api/servers/{id}/net/reach", g(reachRule, a.reach))
	mux.HandleFunc("GET /api/servers/{id}/logs", g(on("registros.view"), a.logs))
	mux.HandleFunc("GET /api/servers/{id}/health", l(on("salud.view"), a.health))
	mux.HandleFunc("GET /api/servers/{id}/notifications", g(anyOn, a.notifs))
	mux.HandleFunc("POST /api/servers/{id}/notifications", g(anyOn, a.notifAdd))
	mux.HandleFunc("POST /api/servers/{id}/notifications/read", g(anyOn, a.notifRead))
	mux.HandleFunc("POST /api/servers/{id}/health/prefs", g(healthPrefsRule, a.healthPrefs))
	mux.HandleFunc("GET /api/servers/{id}/logs/{group}/{name}", g(on("registros.view"), a.logRead))
	// Quitar o borrar: el permiso global, o el de Ajustes en ese servidor.
	mux.HandleFunc("DELETE /api/servers/{id}", l(anyOf(global(account.PermServersRemove), on("ajustes.remove")), a.remove))
	mux.HandleFunc("POST /api/servers/{id}/destroy", l(anyOf(global(account.PermServersRemove), on("ajustes.remove")), a.destroy))
	// Clonar crea un servidor nuevo: además del permiso en Ajustes, el de crear servidores.
	mux.HandleFunc("POST /api/servers/{id}/clone", g(allOf(on("ajustes.clone"), global(account.PermServersCreate)), a.clone))
	mux.HandleFunc("POST /api/servers/{id}/archive", g(on("ajustes.archive"), a.archive))
	mux.HandleFunc("POST /api/servers/{id}/power", g(on("resumen.power"), a.power))
	mux.HandleFunc("GET /api/servers/{id}/console", g(on("consola.view", "registros.view"), a.console))
	mux.HandleFunc("POST /api/servers/{id}/command", g(on("consola.cmd"), a.command))
	mux.HandleFunc("GET /api/servers/{id}/players", g(on("jugadores.view", "resumen.view"), a.players))
	mux.HandleFunc("POST /api/servers/{id}/players/{name}", g(playerAction, a.player))
	mux.HandleFunc("POST /api/servers/{id}/whitelist", g(on("jugadores.admin"), a.whitelist))
	mux.HandleFunc("POST /api/servers/{id}/properties", g(property, a.property))
	mux.HandleFunc("GET /api/servers/{id}/worlds", g(on("mundos.view"), a.worlds))
	mux.HandleFunc("GET /api/servers/{id}/worlds/download", g(on("mundos.view"), a.worldDownload))
	mux.HandleFunc("POST /api/servers/{id}/worlds/backup", g(on("mundos.edit"), a.worldBackup))
	mux.HandleFunc("POST /api/servers/{id}/worlds/regenerate", g(on("mundos.edit"), a.worldRegenerate))
	mux.HandleFunc("POST /api/servers/{id}/worlds/import", g(on("mundos.edit"), a.worldImport))
	mux.HandleFunc("POST /api/servers/{id}/worlds/apply", g(on("mundos.edit"), a.worldApply))
	mux.HandleFunc("GET /api/servers/{id}/backups", g(on("respaldos.view"), a.backups))
	mux.HandleFunc("GET /api/heads/{name}", l(anyone, a.head))
	mux.HandleFunc("GET /api/servers/{id}/plugins", g(on("plugins.view"), a.plugins))
	mux.HandleFunc("POST /api/servers/{id}/plugins/install", g(on("plugins.edit"), a.pluginInstall))
	mux.HandleFunc("POST /api/servers/{id}/plugins/check", g(on("plugins.view"), a.pluginCheck))
	mux.HandleFunc("POST /api/servers/{id}/plugins/restore", g(on("plugins.edit"), a.pluginRestore))
	mux.HandleFunc("POST /api/servers/{id}/plugins/unstage", g(on("plugins.edit"), a.pluginUnstage))
	mux.HandleFunc("POST /api/servers/{id}/plugins/{pid}/toggle", g(on("plugins.edit"), a.pluginToggle))
	mux.HandleFunc("POST /api/servers/{id}/plugins/{pid}/update", g(on("plugins.edit"), a.pluginUpdate))
	mux.HandleFunc("DELETE /api/servers/{id}/plugins/{pid}", g(on("plugins.edit"), a.pluginDelete))
	mux.HandleFunc("POST /api/servers/{id}/backups", g(on("respaldos.create"), a.backupCreate))
	mux.HandleFunc("POST /api/servers/{id}/backups/plan", g(on("respaldos.create"), a.backupPlan))
	mux.HandleFunc("POST /api/servers/{id}/backups/{bid}/restore", g(on("respaldos.restore"), a.backupRestore))
	mux.HandleFunc("GET /api/servers/{id}/backups/{bid}/download", g(on("respaldos.view"), a.backupDownload))
	mux.HandleFunc("DELETE /api/servers/{id}/backups/{bid}", g(on("respaldos.restore"), a.backupDelete))
	mux.HandleFunc("GET /api/jobs/{id}", l(anyone, a.job))
	mux.HandleFunc("GET /api/servers/{id}/files", g(on("archivos.view"), a.filesList))
	mux.HandleFunc("GET /api/servers/{id}/files/read", g(on("archivos.view"), a.filesRead))
	mux.HandleFunc("GET /api/servers/{id}/files/history", g(on("archivos.view"), a.filesHistory))
	mux.HandleFunc("GET /api/servers/{id}/files/download", g(on("archivos.view"), a.filesDownload))
	mux.HandleFunc("POST /api/servers/{id}/files/write", g(on("archivos.edit"), a.filesWrite))
	mux.HandleFunc("POST /api/servers/{id}/files/mkdir", g(on("archivos.edit"), a.filesMkdir))
	mux.HandleFunc("POST /api/servers/{id}/files/rename", g(on("archivos.edit"), a.filesRename))
	mux.HandleFunc("POST /api/servers/{id}/files/delete", g(on("archivos.delete"), a.filesDelete))
	mux.HandleFunc("POST /api/servers/{id}/files/restore", g(on("archivos.edit"), a.filesRestore))
	mux.HandleFunc("POST /api/servers/{id}/files/upload", g(on("archivos.edit"), a.filesUpload))
	mux.HandleFunc("POST /api/servers/{id}/files/paste", g(on("archivos.edit"), a.filesPaste))
	mux.HandleFunc("POST /api/servers/{id}/files/compress", g(on("archivos.edit"), a.filesCompress))
	mux.HandleFunc("POST /api/servers/{id}/files/transfer/check", l(transfer, a.filesTransferCheck))
	mux.HandleFunc("POST /api/servers/{id}/files/transfer", l(transfer, a.filesTransfer))
	mux.HandleFunc("GET /api/servers/{id}/datapacks", g(on("datapacks.view"), a.datapacks))
	mux.HandleFunc("POST /api/servers/{id}/datapacks/apply", g(on("datapacks.edit"), a.datapacksApply))
	mux.HandleFunc("POST /api/servers/{id}/datapacks/reload", g(on("datapacks.edit"), a.datapacksReload))
	mux.HandleFunc("POST /api/servers/{id}/datapacks/upload", g(on("datapacks.edit"), a.datapacksUpload))
	mux.HandleFunc("POST /api/servers/{id}/datapacks/delete", g(on("datapacks.edit"), a.datapacksDelete))
	mux.HandleFunc("GET /api/servers/{id}/settings", g(on("ajustes.view"), a.settings))
	mux.HandleFunc("GET /api/servers/{id}/gc", g(on("salud.view"), a.gcStats))
	mux.HandleFunc("POST /api/servers/{id}/settings", g(settingsRule, a.settingsSave))
	if a.agent {
		a.registerAgent(mux)
		a.registerMigrateAgent(mux)
	} else {
		// Migrar crea un servidor en otra máquina: además de la acción de Ajustes pide poder crear servidores.
		migrateRule := allOf(on("ajustes.migrate"), global(account.PermServersCreate))
		mux.HandleFunc("POST /api/servers/{id}/migrate/check", l(migrateRule, a.migrateCheck))
		mux.HandleFunc("POST /api/servers/{id}/migrate", l(migrateRule, a.migrate))
		mux.HandleFunc("GET /api/panel/settings", l(anyone, a.panelSettings))
		mux.HandleFunc("POST /api/panel/settings", l(ownerOnly, a.panelSettingsSave))
		mux.HandleFunc("POST /api/panel/reset", l(ownerOnly, a.panelReset))
		mux.HandleFunc("GET /api/panel/https", l(ownerOnly, a.panelHTTPS))
		mux.HandleFunc("POST /api/panel/https", l(ownerOnly, a.panelHTTPSSave))
	}
	mux.HandleFunc("GET /api/servers/{id}/workflows", g(on("tareas.view", "ajustes.view"), a.workflows))
	mux.HandleFunc("POST /api/servers/{id}/workflows", g(workflowSteps, a.workflowCreate))
	mux.HandleFunc("POST /api/servers/{id}/workflows/preview", g(on("tareas.edit"), a.workflowPreview))
	mux.HandleFunc("POST /api/servers/{id}/workflows/settings", g(both("ajustes.edit", "tareas.edit"), a.workflowSettings))
	mux.HandleFunc("PATCH /api/servers/{id}/workflows/{wid}", g(workflowSteps, a.workflowUpdate))
	mux.HandleFunc("DELETE /api/servers/{id}/workflows/{wid}", g(on("tareas.edit"), a.workflowDelete))
	mux.HandleFunc("POST /api/servers/{id}/workflows/{wid}/toggle", g(on("tareas.edit"), a.workflowToggle))
	mux.HandleFunc("POST /api/servers/{id}/workflows/{wid}/run", g(on("tareas.run"), a.workflowRun))
	mux.HandleFunc("POST /api/servers/{id}/workflows/{wid}/runs/{rid}/cancel", g(on("tareas.run"), a.workflowCancel))
}

// fail convierte los errores del gestor en respuestas con mensaje para mostrar.
func (a *serversAPI) fail(w http.ResponseWriter, err error) {
	var ue *servers.UserError
	var he *helper.UserError
	var ae *account.Error
	var re *remoteError
	var ne *nodes.UserError
	switch {
	case errors.As(err, &ae):
		writeError(w, a.log, err)
	case errors.As(err, &re):
		writeJSON(w, re.Status, map[string]string{"error": re.Code, "field": re.Field, "message": re.Msg})
	case errors.As(err, &ne):
		writeJSON(w, ne.Status, map[string]string{"error": ne.Code, "message": ne.Msg})
	case errors.As(err, &ue) && (ue.Field == "conflict" || ue.Field == "exists"):
		writeJSON(w, http.StatusConflict, map[string]string{"error": ue.Field, "message": ue.Msg})
	case errors.As(err, &ue):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "field": ue.Field, "message": ue.Msg})
	case errors.As(err, &he):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "helper", "message": he.Msg})
	case errors.Is(err, servers.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "Ese servidor ya no existe."})
	case errors.Is(err, servers.ErrObserved):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "observed", "message": "Este servidor solo se observa: se enciende y apaga fuera de UltraConsole."})
	default:
		a.log.Error("servidores", "err", err)
		msg := err.Error()
		if msg != "" {
			msg = strings.ToUpper(msg[:1]) + msg[1:]
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed", "message": msg})
	}
}

func (a *serversAPI) machine(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	writeJSON(w, 200, a.m.Machine(r.Context()))
}

func (a *serversAPI) versions(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	sw := r.PathValue("sw")
	if _, ok := mc.Names[sw]; !ok {
		writeJSON(w, 404, map[string]string{"error": "not_found", "message": "Software desconocido."})
		return
	}
	vs, err := a.m.Catalog.Versions(r.Context(), sw)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, vs)
}

func (a *serversAPI) via(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Software string `json:"software"`
		Version  string `json:"version"`
		Lo       string `json:"lo"`
		Hi       string `json:"hi"`
		Java     int    `json:"java"` // 0: el recomendado para la versión
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	java := req.Java
	if java <= 0 {
		java, _ = a.m.Catalog.JavaFor(r.Context(), req.Software, req.Version)
	}
	plan, err := a.m.Catalog.ViaPlan(r.Context(), req.Software, req.Version, req.Lo, req.Hi, java)
	if err != nil {
		a.fail(w, err)
		return
	}
	if plan == nil {
		plan = []mc.Plugin{}
	}
	// java8: con ese Java se instalan las compilaciones rebajadas a Java 8 (la interfaz lo avisa y ofrece Java 17).
	out := map[string]any{"plugins": plan, "java": java, "java8": len(plan) > 0 && java < mc.ViaNeedsJava, "need": mc.ViaNeedsJava}
	// Clientes más nuevos de lo que ViaVersion conoce todavía: se instala igual, pero esos no entran aún.
	if hi := mc.Family(req.Hi); hi != "" && len(plan) > 0 && java >= mc.ViaNeedsJava {
		if top, err := a.m.Catalog.ViaTop(r.Context(), req.Software); err == nil && top != "" && mc.CompareVersions(hi, top) > 0 {
			out["note"] = fmt.Sprintf("ViaVersion todavía no admite clientes %s: por ahora llega hasta la %s. Suele tardar unos días tras cada versión de Minecraft; actualízalo desde Plugins cuando salga.", hi, top)
		}
	}
	writeJSON(w, 200, out)
}

func (a *serversAPI) port(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	p, _ := strconv.Atoi(r.PathValue("port"))
	if err := a.m.CheckPort(r.Context(), p, r.URL.Query().Get("self")); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": err.Error(), "free": a.m.FreePort(r.Context(), 25565)})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// nameCheck dice si un nombre nuevo sirve: que no lo use otro servidor ni exista ya su carpeta.
func (a *serversAPI) nameCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.m.CheckName(r.Context(), r.URL.Query().Get("name"), ""); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *serversAPI) browse(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	l, err := a.m.Browse(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		a.fail(w, err)
		return
	}
	if l == nil {
		l = []mc.Entry{}
	}
	writeJSON(w, 200, l)
}

func (a *serversAPI) inspect(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	in, err := a.m.Inspect(r.Context(), req.Dir)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, in)
}

// upload recibe el archivo tal cual en el cuerpo (no un formulario): mundo en .zip o jar propio.
func (a *serversAPI) upload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	ext := r.URL.Query().Get("ext")
	limit := int64(64 << 20)
	if ext == ".zip" {
		limit = 8 << 30
	}
	up, n, err := a.m.SaveUpload(r.Body, ext, limit)
	if err != nil {
		a.fail(w, err)
		return
	}
	res := map[string]any{"id": up, "size": n}
	if ext == ".jar" {
		res["software"], res["version"] = a.m.IdentifyUpload(up)
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) list(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	vs, err := a.m.Views(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	if a.agent {
		// El panel filtra por permisos; al agente solo le piden la lista completa por el túnel.
		writeJSON(w, 200, vs)
		return
	}
	acc, err := a.acc.svc.Access(r.Context(), id.User)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	// Solo los servidores donde la cuenta ve algo.
	out := []any{}
	for _, v := range vs {
		if acc.AnyOn(v.Server.ID) {
			out = append(out, v)
		}
	}
	if a.hub != nil {
		out = append(out, a.remoteViews(r, acc)...)
	}
	writeJSON(w, 200, out)
}

func (a *serversAPI) get(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if node := a.remoteNode(r); node != "" {
		a.remoteJSON(w, r, node, id, func(v map[string]any) { a.tagNode(v, node) })
		return
	}
	v, err := a.m.View(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func started(w http.ResponseWriter, job *servers.Job) {
	writeJSON(w, 202, map[string]string{"job": job.ID, "server": job.ServerID})
}

func (a *serversAPI) create(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.CreateReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.Create(r.Context(), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) connect(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.ConnectReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.Connect(r.Context(), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) proxy(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.ProxyReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.CreateProxy(r.Context(), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) update(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.UpdateReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.Update(r.Context(), r.PathValue("id"), req, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	a.get(w, r, id)
}

func (a *serversAPI) reach(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Name string `json:"name"`
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	v, err := a.m.Reach(r.Context(), r.PathValue("id"), req.Name, req.Host, req.Port)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *serversAPI) health(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if node := a.remoteNode(r); node != "" {
		// Las cuentas con 2FA son del panel: se completan aquí.
		a.remoteJSON(w, r, node, id, func(v map[string]any) {
			v["twofaWith"], v["twofaTotal"], _ = a.acc.svc.TwofaCount(r.Context())
		})
		return
	}
	if r.URL.Query().Get("fresh") == "1" {
		a.m.ForgetHealth(r.PathValue("id"))
	}
	f, err := a.m.HealthFacts(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		*servers.HealthFacts
		TwofaWith  int                 `json:"twofaWith"`
		TwofaTotal int                 `json:"twofaTotal"`
		Prefs      servers.HealthPrefs `json:"prefs"`
	}{HealthFacts: f}
	if !a.agent {
		out.TwofaWith, out.TwofaTotal, _ = a.acc.svc.TwofaCount(r.Context())
	}
	out.Prefs, _ = a.m.HealthPrefs(r.Context(), r.PathValue("id"))
	writeJSON(w, http.StatusOK, out)
}

func (a *serversAPI) healthPrefs(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Ignored []string           `json:"ignored"`
		Th      map[string]float64 `json:"th"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	v, err := a.m.SaveHealthPrefs(r.Context(), r.PathValue("id"), req.Ignored, req.Th, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *serversAPI) notifs(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Notifs(r.Context(), r.PathValue("id"), id.User.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// notifAdd: avisos que detecta la interfaz (salud, workflows). La clave evita que varias pestañas los repitan.
func (a *serversAPI) notifAdd(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Kind  string `json:"kind"`
		Title string `json:"title"`
		Body  string `json:"body"`
		To    string `json:"to"`
		Key   string `json:"key"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if _, err := a.m.Reg.Get(r.Context(), r.PathValue("id")); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.m.Notify(r.Context(), r.PathValue("id"), req.Kind, req.Title, req.Body, req.To, req.Key); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) notifRead(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.MarkRead(r.Context(), r.PathValue("id"), id.User.ID, req.IDs); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) logs(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Logs(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// logRead devuelve las líneas; con ?download=1, el archivo tal cual.
func (a *serversAPI) logRead(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	sid, group, name := r.PathValue("id"), r.PathValue("group"), r.PathValue("name")
	if r.URL.Query().Get("download") == "1" {
		f, fi, err := a.m.LogOpen(r.Context(), sid, group, name)
		if err != nil {
			a.fail(w, err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
		io.Copy(w, f)
		return
	}
	v, err := a.m.LogRead(r.Context(), sid, group, name)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// remove quita el servidor del panel y deja sus archivos. En un agente, ?files=1 borra también la carpeta:
// solo lo manda el panel después de confirmar la identidad (destroy).
func (a *serversAPI) remove(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	// Sin confirmar identidad solo se borra la carpeta de una creación que no terminó: es del propio panel y
	// está a medias. Lo demás pasa por destroy.
	files := r.URL.Query().Get("files") == "1"
	if node := a.remoteNode(r); node != "" {
		if files {
			var v struct {
				Status string `json:"status"`
				Origin string `json:"origin"`
			}
			a.call(r.Context(), node, http.MethodGet, "/api/servers/"+url.PathEscape(r.PathValue("id")), id, nil, &v)
			files = v.Status != "ready" && v.Status != "" && v.Origin == "created"
		}
		a.removeRemote(w, r, node, id, files)
		return
	}
	if files && !a.agent {
		s, err := a.m.Reg.Get(r.Context(), r.PathValue("id"))
		files = err == nil && s.Status != "ready" && s.Origin == "created"
	}
	if err := a.m.Remove(r.Context(), r.PathValue("id"), files, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) removeRemote(w http.ResponseWriter, r *http.Request, node string, id *account.Identity, files bool) {
	path := "/api/servers/" + url.PathEscape(r.PathValue("id"))
	if files {
		path += "?files=1"
	}
	if err := a.call(r.Context(), node, http.MethodDelete, path, id, nil, nil); err != nil {
		a.fail(w, err)
		return
	}
	a.hub.Refresh(r.Context(), node)
	w.WriteHeader(204)
}

// destroy borra el servidor y su carpeta con todo (mundos, plugins, respaldos de la carpeta). No se puede
// deshacer: se pide el código de 2FA o, sin 2FA, la contraseña.
func (a *serversAPI) destroy(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.acc.svc.StepUp(r.Context(), id, req.Code, req.Password, a.acc.client(r)); err != nil {
		writeError(w, a.log, err)
		return
	}
	if node := a.remoteNode(r); node != "" {
		a.removeRemote(w, r, node, id, true)
		return
	}
	if err := a.m.Remove(r.Context(), r.PathValue("id"), true, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) power(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Action string `json:"action"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.Power(r.Context(), r.PathValue("id"), req.Action, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	a.get(w, r, id)
}

func (a *serversAPI) console(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	from := int64(-1)
	if f := r.URL.Query().Get("from"); f != "" {
		from, _ = strconv.ParseInt(f, 10, 64)
	}
	lines, next, err := a.m.Console(r.Context(), r.PathValue("id"), from)
	// Con ?wait=1 la petición queda abierta hasta que llega algo (o 20 s): las líneas aparecen al momento.
	if r.URL.Query().Get("wait") == "1" && from >= 0 {
		end := time.Now().Add(20 * time.Second)
		for err == nil && len(lines) == 0 && next == from && time.Now().Before(end) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
			lines, next, err = a.m.Console(r.Context(), r.PathValue("id"), from)
		}
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, 200, map[string]any{"lines": lines, "next": next})
}

func (a *serversAPI) command(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Command string `json:"command"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if strings.TrimSpace(req.Command) == "" || strings.ContainsAny(req.Command, "\r\n") {
		writeJSON(w, 400, map[string]string{"error": "invalid", "message": "Escribe un solo comando."})
		return
	}
	if err := a.m.Command(r.Context(), r.PathValue("id"), req.Command, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) job(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if a.hub != nil && strings.Contains(r.PathValue("id"), "~") {
		a.remoteJob(w, r, id)
		return
	}
	j := a.m.Jobs.Get(r.PathValue("id"))
	if j != nil && j.ServerID != "" && !a.agent {
		// Un trabajo es de un servidor: solo lo sigue quien ve ese servidor (o quien lo está creando).
		acc, err := a.acc.svc.Access(r.Context(), id.User)
		if err != nil {
			writeError(w, a.log, err)
			return
		}
		if !acc.AnyOn(j.ServerID) && !acc.Has(account.PermServersCreate) {
			j = nil
		}
	}
	if j == nil {
		writeJSON(w, 404, map[string]string{"error": "not_found", "message": "Ese trabajo ya no está disponible."})
		return
	}
	writeJSON(w, 200, j.Snapshot())
}

/* ---------- Jugadores ---------- */

func (a *serversAPI) players(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Players(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) player(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.PlayerReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.PlayerAction(r.Context(), r.PathValue("id"), r.PathValue("name"), req, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) whitelist(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.Whitelist(r.Context(), r.PathValue("id"), req.On, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) property(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.SetProperty(r.Context(), r.PathValue("id"), req.Key, req.Value, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

/* ---------- Mundos ---------- */

func (a *serversAPI) worlds(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Worlds(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) worldDownload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	name, write, err := a.m.WorldZip(r.Context(), r.PathValue("id"), r.URL.Query().Get("world"))
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
	if err := write(w); err != nil {
		a.log.Warn("descarga de mundo", "error", err)
	}
}

func (a *serversAPI) worldBackup(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		World string `json:"world"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	p, n, err := a.m.BackupWorld(r.Context(), r.PathValue("id"), req.World, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"path": p, "size": n})
}

func (a *serversAPI) worldRegenerate(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		World string `json:"world"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.RegenerateWorld(r.Context(), r.PathValue("id"), req.World, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(202)
}

func (a *serversAPI) worldImport(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Upload string `json:"upload"`
		Name   string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	name, err := a.m.ImportWorld(r.Context(), r.PathValue("id"), req.Upload, req.Name, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"name": name})
}

/* ---------- Respaldos ---------- */

func (a *serversAPI) head(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	b, err := a.m.Head(r.Context(), r.PathValue("name"))
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=600")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(b)
}

func (a *serversAPI) backups(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Backups(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) backupCreate(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.BackupReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.CreateBackup(r.Context(), r.PathValue("id"), req, "manual", id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 202, map[string]string{"job": job.ID})
}

func (a *serversAPI) backupPlan(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.BackupPlan
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.SetBackupPlan(r.Context(), r.PathValue("id"), req, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) backupRestore(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Items []string `json:"items"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.RestoreBackup(r.Context(), r.PathValue("id"), r.PathValue("bid"), req.Items, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 202, map[string]string{"job": job.ID})
}

func (a *serversAPI) backupDownload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	p, name, err := a.m.BackupFile(r.Context(), r.PathValue("id"), r.PathValue("bid"))
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, p)
}

func (a *serversAPI) backupDelete(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.m.DeleteBackup(r.Context(), r.PathValue("id"), r.PathValue("bid"), id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *serversAPI) worldApply(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.WorldApply
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.ApplyWorld(r.Context(), r.PathValue("id"), req, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

/* ---------- Plugins ---------- */

func (a *serversAPI) plugins(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Plugins(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) pluginInstall(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Upload string `json:"upload"`
		Name   string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	res, err := a.m.InstallPlugin(r.Context(), r.PathValue("id"), req.Upload, req.Name, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) pluginCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	job, err := a.m.CheckPluginUpdates(r.Context(), r.PathValue("id"), id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) pluginRestore(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Trash string `json:"trash"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.RestorePlugin(r.Context(), r.PathValue("id"), req.Trash, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (a *serversAPI) pluginToggle(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.TogglePlugin(r.Context(), r.PathValue("id"), r.PathValue("pid"), req.On, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (a *serversAPI) pluginUpdate(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	job, err := a.m.UpdatePlugin(r.Context(), r.PathValue("id"), r.PathValue("pid"), id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) pluginDelete(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	t, staged, err := a.m.DeletePlugin(r.Context(), r.PathValue("id"), r.PathValue("pid"), id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"trash": t, "staged": staged})
}

func (a *serversAPI) pluginUnstage(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Plugin string `json:"plugin"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.UnstagePlugin(r.Context(), r.PathValue("id"), req.Plugin, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

/* ---------- Archivos ---------- */

func (a *serversAPI) filesList(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.ListFiles(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) filesRead(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.ReadFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"), r.URL.Query().Get("hash") == "1")
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) filesHistory(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, ok, err := a.m.FileHistory(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"versions": v, "enabled": ok})
}

func (a *serversAPI) filesDownload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	name, size, write, err := a.m.OpenDownload(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		a.fail(w, err)
		return
	}
	// Siempre como adjunto y sin interpretar: un .html o .svg del servidor nunca corre en el origen del panel.
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	if size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(size, 10))
	}
	if err := write(w); err != nil {
		a.log.Warn("descarga de archivo", "error", err)
	}
}

func (a *serversAPI) filesWrite(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.WriteReq
	if err := decodeN(r, &req, 3<<20); err != nil {
		writeError(w, a.log, err)
		return
	}
	res, err := a.m.WriteFile(r.Context(), r.PathValue("id"), req, id.User.Email, id.User.Name)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) filesMkdir(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.m.MakeDir(r.Context(), r.PathValue("id"), req.Path, id.User.Email); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (a *serversAPI) filesRename(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	fx, err := a.m.RenameFile(r.Context(), r.PathValue("id"), req.From, req.To, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"effects": fx})
}

func (a *serversAPI) filesDelete(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	res, err := a.m.DeleteFile(r.Context(), r.PathValue("id"), req.Path, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) filesRestore(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		Trash string `json:"trash"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	p, err := a.m.RestoreFile(r.Context(), r.PathValue("id"), req.Trash, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"path": p})
}

func (a *serversAPI) datapacks(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.m.Datapacks(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *serversAPI) datapacksApply(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.DatapackApply
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, res, err := a.m.ApplyDatapacks(r.Context(), r.PathValue("id"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	if job != nil {
		started(w, job)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) datapacksReload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	res, err := a.m.ReloadDatapacks(r.Context(), r.PathValue("id"), id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) datapacksUpload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	q := r.URL.Query()
	p, err := a.m.UploadDatapack(r.Context(), r.PathValue("id"), q.Get("name"), q.Get("overwrite") == "1", r.Body, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (a *serversAPI) datapacksDelete(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	t, err := a.m.DeleteDatapack(r.Context(), r.PathValue("id"), req.ID, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"trash": t})
}

func (a *serversAPI) filesPaste(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.PasteReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.PasteFiles(r.Context(), r.PathValue("id"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) filesUpload(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	q := r.URL.Query()
	res, err := a.m.UploadFile(r.Context(), r.PathValue("id"), q.Get("dir"), q.Get("name"), q.Get("overwrite") == "1", r.Body, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *serversAPI) filesTransferCheck(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.TransferReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if a.hub != nil {
		if a.transferCheckAcross(w, r, id, req) {
			return
		}
	}
	res, err := a.m.CheckTransfer(r.Context(), r.PathValue("id"), req)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *serversAPI) filesTransfer(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.TransferReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	if a.hub != nil {
		if a.transferAcross(w, r, id, req) {
			return
		}
	}
	job, err := a.m.TransferFiles(r.Context(), r.PathValue("id"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) gcStats(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	st, err := a.m.GCStats(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *serversAPI) filesCompress(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.CompressReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.CompressFiles(r.Context(), r.PathValue("id"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

func (a *serversAPI) clone(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var req servers.CloneReq
	if err := decode(r, &req); err != nil {
		writeError(w, a.log, err)
		return
	}
	job, err := a.m.Clone(r.Context(), r.PathValue("id"), req, id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}

// archive: toda la carpeta del servidor en un .zip, que queda en Respaldos.
func (a *serversAPI) archive(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	job, err := a.m.CreateBackup(r.Context(), r.PathValue("id"), servers.BackupReq{All: true, Note: "Servidor completo", Format: "zip"}, "manual", id.User.Email)
	if err != nil {
		a.fail(w, err)
		return
	}
	started(w, job)
}
