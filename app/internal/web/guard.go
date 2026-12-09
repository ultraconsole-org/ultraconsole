package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"ultraconsole/internal/account"
)

// Permisos de cada ruta. Cada petición vuelve a leer los roles vigentes de la cuenta: un rol quitado,
// vencido o editado vale al instante, sin esperar a que la interfaz se entere.

// rule decide con el acceso de la cuenta y la petición (el servidor va en {id}).
type rule func(acc *account.Access, r *http.Request) bool

// on: alguno de esos permisos en el servidor de la ruta.
func on(perms ...string) rule {
	return func(acc *account.Access, r *http.Request) bool {
		sid := r.PathValue("id")
		for _, p := range perms {
			if acc.Can(sid, p) {
				return true
			}
		}
		return false
	}
}

// anyOn: ve algo del servidor.
func anyOn(acc *account.Access, r *http.Request) bool { return acc.AnyOn(r.PathValue("id")) }

// global: un permiso del panel.
func global(perm string) rule {
	return func(acc *account.Access, r *http.Request) bool { return acc.Has(perm) }
}

// anywhere: alguno de esos permisos en algún servidor (o el global).
func anywhere(perms ...string) rule {
	return func(acc *account.Access, r *http.Request) bool {
		for _, p := range perms {
			if acc.Has(p) || acc.Anywhere(p) {
				return true
			}
		}
		return false
	}
}

// allOf: hacen falta todas las reglas. anyOf: alcanza con una.
func allOf(rules ...rule) rule {
	return func(acc *account.Access, r *http.Request) bool {
		for _, x := range rules {
			if !x(acc, r) {
				return false
			}
		}
		return true
	}
}

func anyOf(rules ...rule) rule {
	return func(acc *account.Access, r *http.Request) bool {
		for _, x := range rules {
			if x(acc, r) {
				return true
			}
		}
		return false
	}
}

func ownerOnly(acc *account.Access, r *http.Request) bool { return acc.Owner }

func anyone(*account.Access, *http.Request) bool { return true }

func forbidden(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "No tienes permiso para esto."})
}

// guard exige sesión y que la regla se cumpla antes de llamar al handler. Si el servidor está en otra
// máquina, la petición se reenvía a su agente solo después de esa comprobación: el agente no decide permisos.
func (a *serversAPI) guard(ok rule, h authedHandler) http.HandlerFunc { return a.guarded(ok, h, true) }

// local es igual que guard pero nunca reenvía: el handler sabe qué hacer con los servidores remotos.
func (a *serversAPI) local(ok rule, h authedHandler) http.HandlerFunc { return a.guarded(ok, h, false) }

func (a *serversAPI) guarded(ok rule, h authedHandler, fwd bool) http.HandlerFunc {
	if a.agent {
		// En un agente solo se llega por el túnel, que ya probó ser el panel vinculado; quien pide viene en
		// las cabeceras para la auditoría.
		return func(w http.ResponseWriter, r *http.Request) { h(w, r, agentIdentity(r)) }
	}
	return a.acc.authed(func(w http.ResponseWriter, r *http.Request, id *account.Identity) {
		acc, err := a.acc.svc.Access(r.Context(), id.User)
		if err != nil {
			writeError(w, a.log, err)
			return
		}
		if !ok(acc, r) {
			forbidden(w)
			return
		}
		if fwd && a.hub != nil {
			if node := a.remoteNode(r); node != "" {
				a.hub.Forward(w, r, node, hubUser(id))
				return
			}
		}
		h(w, r, id)
	})
}

// peek lee el cuerpo JSON sin consumirlo: el handler lo vuelve a leer igual.
func peek(r *http.Request, v any) {
	b, _ := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(b))
	json.Unmarshal(b, v)
}

// Reglas que dependen de lo que se pide.

// serverPatch: nombre, memoria y arranque son Ajustes. La red de un proxy (meta.net, también su MOTD y
// verificación de cuentas) solo la cambia quien edita la red de ese proxy; entrar o salir de una red
// (behind, bind), quien edita la red de algún proxy.
func serverPatch(acc *account.Access, r *http.Request) bool {
	var body map[string]json.RawMessage
	peek(r, &body)
	sid := r.PathValue("id")
	for k := range body {
		switch k {
		case "meta":
			var meta map[string]json.RawMessage
			if json.Unmarshal(body[k], &meta) != nil {
				return false
			}
			for mk := range meta {
				switch mk {
				case "net":
					if !acc.Can(sid, "red.edit") {
						return false
					}
				case "behind", "bind":
					if !acc.Can(sid, "red.edit") && !acc.Anywhere("red.edit") {
						return false
					}
				default:
					if !acc.Can(sid, "ajustes.edit") {
						return false
					}
				}
			}
		default:
			if !acc.Can(sid, "ajustes.edit") {
				return false
			}
		}
	}
	return true
}

// playerAction: expulsar, banear y mensajes son moderación; operadores y whitelist, administración.
func playerAction(acc *account.Access, r *http.Request) bool {
	var body struct {
		Action string `json:"action"`
	}
	peek(r, &body)
	sid := r.PathValue("id")
	switch body.Action {
	case "op", "deop", "white", "unwhite":
		return acc.Can(sid, "jugadores.admin")
	case "kick", "ban", "pardon", "msg":
		return acc.Can(sid, "jugadores.mod")
	}
	return acc.Can(sid, "jugadores.mod") && acc.Can(sid, "jugadores.admin")
}

// property: la whitelist es de Jugadores; distancia y dificultad, de Mundos.
func property(acc *account.Access, r *http.Request) bool {
	var body struct {
		Key string `json:"key"`
	}
	peek(r, &body)
	sid := r.PathValue("id")
	switch body.Key {
	case "white-list", "enforce-whitelist":
		return acc.Can(sid, "jugadores.admin")
	}
	return acc.Can(sid, "mundos.edit") || acc.Can(sid, "ajustes.edit")
}

// transfer: editar archivos en los dos servidores; mover además borra en el de origen.
func transfer(acc *account.Access, r *http.Request) bool {
	var body struct {
		To   string `json:"to"`
		Move bool   `json:"move"`
	}
	peek(r, &body)
	sid := r.PathValue("id")
	if !acc.Can(sid, "archivos.edit") || !acc.Can(body.To, "archivos.edit") {
		return false
	}
	return !body.Move || acc.Can(sid, "archivos.delete")
}

// workflowSteps: un workflow hace lo que sus pasos; quien lo crea o edita necesita también esos permisos,
// para que no sirva de atajo (enviar comandos sin poder usar la consola, por ejemplo).
func workflowSteps(acc *account.Access, r *http.Request) bool {
	sid := r.PathValue("id")
	if !acc.Can(sid, "tareas.edit") {
		return false
	}
	var body struct {
		Stages [][]struct {
			Type string `json:"type"`
		} `json:"stages"`
	}
	// Los workflows pueden ser grandes: se lee con el límite del handler.
	b, _ := io.ReadAll(io.LimitReader(r.Body, 512<<10+1))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(b))
	json.Unmarshal(b, &body)
	for _, st := range body.Stages {
		for _, s := range st {
			need := ""
			switch s.Type {
			case "message", "command", "save":
				need = "consola.cmd"
			case "backup":
				need = "respaldos.create"
			case "start", "stop", "restart":
				need = "resumen.power"
			}
			if need != "" && !acc.Can(sid, need) {
				return false
			}
		}
	}
	return true
}

// reachRule: probar un servidor que ya está en la red es de quien ve la red; probar una dirección nueva,
// de quien puede agregarla.
func reachRule(acc *account.Access, r *http.Request) bool {
	var body struct {
		Name string `json:"name"`
	}
	peek(r, &body)
	sid := r.PathValue("id")
	if body.Name != "" {
		return acc.Can(sid, "red.view")
	}
	return acc.Can(sid, "red.edit")
}

// healthPrefsRule: ignorar comprobaciones es de Salud; los umbrales se cambian en Salud o en Ajustes.
func healthPrefsRule(acc *account.Access, r *http.Request) bool {
	var body struct {
		Ignored json.RawMessage `json:"ignored"`
		Th      json.RawMessage `json:"th"`
	}
	peek(r, &body)
	sid := r.PathValue("id")
	if len(body.Ignored) > 0 && string(body.Ignored) != "null" && !acc.Can(sid, "salud.edit") {
		return false
	}
	// Los umbrales son de Salud: también se ven en Ajustes, pero cambiarlos pide poder editar Salud.
	if len(body.Th) > 0 && string(body.Th) != "null" && !acc.Can(sid, "salud.edit") {
		return false
	}
	return acc.Can(sid, "salud.edit")
}

// settingsKeys: lo de Ajustes que también es de otra página pide además el permiso de esa página.
var settingsKeys = map[string]string{
	"whitelist": "jugadores.admin", "enforce": "jugadores.admin",
	"view": "mundos.edit", "sim": "mundos.edit",
	"compression": "red.edit", "haproxy": "red.edit",
}

func settingsRule(acc *account.Access, r *http.Request) bool {
	sid := r.PathValue("id")
	if !acc.Can(sid, "ajustes.edit") {
		return false
	}
	var body struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	peek(r, &body)
	for k := range body.Values {
		if p, ok := settingsKeys[k]; ok && !acc.Can(sid, p) {
			return false
		}
	}
	return true
}

// both: todos esos permisos en el servidor de la ruta.
func both(perms ...string) rule {
	return func(acc *account.Access, r *http.Request) bool {
		sid := r.PathValue("id")
		for _, p := range perms {
			if !acc.Can(sid, p) {
				return false
			}
		}
		return true
	}
}
