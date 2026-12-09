package web

import (
	"net/http"

	"ultraconsole/internal/account"
)

// Usuarios, roles y enlaces de invitación o restablecimiento. Las reglas están en account: aquí solo se traduce.

func (a *accountAPI) registerTeam(mux *http.ServeMux) {
	au := a.authed
	mux.HandleFunc("GET /api/team", au(a.team))
	mux.HandleFunc("POST /api/team/roles", au(a.saveRole))
	mux.HandleFunc("DELETE /api/team/roles/{id}", au(a.deleteRole))
	mux.HandleFunc("POST /api/team/invites", au(a.invite))
	mux.HandleFunc("POST /api/team/members/{id}/invite", au(a.resendInvite))
	mux.HandleFunc("POST /api/team/members/{id}/reset", au(a.resetLink))
	mux.HandleFunc("POST /api/team/members/{id}/twofa", au(a.clearTwofa))
	mux.HandleFunc("POST /api/team/members/{id}/suspend", au(a.suspend))
	mux.HandleFunc("POST /api/team/members/{id}/remove", au(a.removeMember))
	mux.HandleFunc("POST /api/team/members/{id}/grants", au(a.addGrant))
	mux.HandleFunc("DELETE /api/team/members/{id}/grants/{role}", au(a.removeGrant))

	// Sin sesión: se abren desde el enlace.
	mux.HandleFunc("GET /api/links/{token}", a.linkInfo)
	mux.HandleFunc("POST /api/links/{token}", a.redeemLink)
}

func (a *accountAPI) reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *accountAPI) team(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.svc.Team(r.Context(), id)
	a.reply(w, v, err)
}

func (a *accountAPI) saveRole(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in account.RoleInput
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	known := func(sid string) bool { return a.knownServer != nil && a.knownServer(r, sid) }
	v, err := a.svc.SaveRole(r.Context(), id, in, known)
	a.reply(w, v, err)
}

func (a *accountAPI) deleteRole(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	a.reply(w, nil, a.svc.DeleteRole(r.Context(), id, r.PathValue("id")))
}

func (a *accountAPI) invite(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct {
		Name   string `json:"name"`
		Email  string `json:"email"`
		RoleID string `json:"roleId"`
		Until  *int64 `json:"until"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	v, err := a.svc.Invite(r.Context(), id, in.Name, in.Email, in.RoleID, in.Until)
	a.reply(w, v, err)
}

func (a *accountAPI) resendInvite(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	v, err := a.svc.ResendInvite(r.Context(), id, r.PathValue("id"))
	a.reply(w, v, err)
}

func (a *accountAPI) proof(w http.ResponseWriter, r *http.Request) (account.Proof, bool) {
	var p account.Proof
	if r.ContentLength == 0 {
		return p, true
	}
	if err := decode(r, &p); err != nil {
		writeError(w, a.log, err)
		return p, false
	}
	return p, true
}

func (a *accountAPI) resetLink(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	p, ok := a.proof(w, r)
	if !ok {
		return
	}
	v, err := a.svc.ResetLink(r.Context(), id, r.PathValue("id"), p, a.client(r))
	a.reply(w, v, err)
}

func (a *accountAPI) clearTwofa(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	p, ok := a.proof(w, r)
	if !ok {
		return
	}
	a.reply(w, nil, a.svc.ClearTwofa(r.Context(), id, r.PathValue("id"), p, a.client(r)))
}

func (a *accountAPI) suspend(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct {
		On bool `json:"on"`
		account.Proof
	}
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	a.reply(w, nil, a.svc.SetSuspended(r.Context(), id, r.PathValue("id"), in.On, in.Proof, a.client(r)))
}

func (a *accountAPI) removeMember(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	p, ok := a.proof(w, r)
	if !ok {
		return
	}
	a.reply(w, nil, a.svc.RemoveMember(r.Context(), id, r.PathValue("id"), p, a.client(r)))
}

func (a *accountAPI) addGrant(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct {
		RoleID string `json:"roleId"`
		Until  *int64 `json:"until"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	a.reply(w, nil, a.svc.AddGrant(r.Context(), id, r.PathValue("id"), in.RoleID, in.Until))
}

func (a *accountAPI) removeGrant(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	a.reply(w, nil, a.svc.RemoveGrant(r.Context(), id, r.PathValue("id"), r.PathValue("role")))
}

func (a *accountAPI) linkInfo(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.LinkInfo(r.Context(), r.PathValue("token"), a.client(r))
	a.reply(w, v, err)
}

func (a *accountAPI) redeemLink(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	email, err := a.svc.RedeemLink(r.Context(), r.PathValue("token"), in.Password, a.client(r))
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	// La sesión que hubiera en este navegador era de otra cuenta o ya se cerró: se limpia.
	a.clearCookie(w, sessionCookie)
	writeJSON(w, http.StatusOK, map[string]string{"email": email})
}
