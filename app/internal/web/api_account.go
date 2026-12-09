package web

import (
	"log/slog"
	"net/http"
	"time"

	"ultraconsole/internal/account"
)

const (
	sessionCookie = "uc_session"
	trustCookie   = "uc_trust"
)

// accountAPI traduce HTTP a llamadas del servicio de cuentas. No tiene reglas propias.
type accountAPI struct {
	svc         *account.Service
	log         *slog.Logger
	secure      bool // cookies solo por HTTPS
	behindProxy bool
	// knownServer dice si existe un servidor (para validar el alcance de un rol).
	knownServer func(r *http.Request, id string) bool
}

type authedHandler func(w http.ResponseWriter, r *http.Request, id *account.Identity)

func (a *accountAPI) client(r *http.Request) account.Client { return clientOf(r, a.behindProxy) }

// trustToken es la cookie de equipo recordado, o "" si no la hay.
func (a *accountAPI) trustToken(r *http.Request) string {
	if c, err := r.Cookie(trustCookie); err == nil {
		return c.Value
	}
	return ""
}

// authed exige una sesión válida antes de llamar al handler.
func (a *accountAPI) authed(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Cookie(sessionCookie)
		tok := ""
		if c != nil {
			tok = c.Value
		}
		id, err := a.svc.Authenticate(r.Context(), tok, a.client(r))
		if err != nil {
			if c != nil {
				a.clearCookie(w, sessionCookie)
			}
			writeError(w, a.log, err)
			return
		}
		h(w, r, id)
	}
}

func (a *accountAPI) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/login/verify", a.verify)
	mux.HandleFunc("POST /api/auth/logout", a.logout)
	mux.HandleFunc("GET /api/auth/me", a.authed(a.me))
	mux.HandleFunc("POST /api/auth/step-up", a.authed(a.stepUp))

	mux.HandleFunc("PATCH /api/account", a.authed(a.rename))
	mux.HandleFunc("POST /api/account/password", a.authed(a.changePassword))
	mux.HandleFunc("POST /api/account/email", a.authed(a.changeEmail))
	mux.HandleFunc("POST /api/account/2fa/setup", a.authed(a.twofaSetup))
	mux.HandleFunc("POST /api/account/2fa/confirm", a.authed(a.twofaConfirm))
	mux.HandleFunc("POST /api/account/2fa/codes", a.authed(a.twofaCodes))
	mux.HandleFunc("POST /api/account/2fa/disable", a.authed(a.twofaDisable))
	mux.HandleFunc("GET /api/account/sessions", a.authed(a.sessions))
	mux.HandleFunc("DELETE /api/account/sessions/{id}", a.authed(a.closeSession))
	mux.HandleFunc("DELETE /api/account/sessions", a.authed(a.closeOthers))
	mux.HandleFunc("GET /api/account/logins", a.authed(a.logins))
	a.registerTeam(mux)
}

/* ---------- Cookies ---------- */

func (a *accountAPI) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: int(maxAge.Seconds()),
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	})
}

func (a *accountAPI) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode})
}

// started deja las cookies de un inicio de sesión completo y responde.
func (a *accountAPI) started(w http.ResponseWriter, res *account.LoginResult) {
	a.setCookie(w, sessionCookie, res.SessionToken, 30*24*time.Hour)
	if res.TrustToken != "" {
		a.setCookie(w, trustCookie, res.TrustToken, account.TrustDuration)
	}
	writeJSON(w, http.StatusOK, map[string]any{"next": "done", "twofa": res.Twofa})
}

/* ---------- Inicio de sesión ---------- */

func (a *accountAPI) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Password string }
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	res, err := a.svc.Login(r.Context(), in.Email, in.Password, a.trustToken(r), a.client(r))
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	if !res.Done() {
		writeJSON(w, http.StatusOK, map[string]any{"next": "code", "ticket": res.Ticket})
		return
	}
	a.started(w, res)
}

func (a *accountAPI) verify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ticket, Code, Recovery string
		Trust                  bool
	}
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	f := account.SecondFactor{Code: in.Code, Recovery: in.Recovery, Trust: in.Trust, PrevTrust: a.trustToken(r)}
	res, err := a.svc.VerifyLogin(r.Context(), in.Ticket, f, a.client(r))
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	a.started(w, res)
}

func (a *accountAPI) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		a.svc.Logout(r.Context(), c.Value)
	}
	a.clearCookie(w, sessionCookie)
	w.WriteHeader(http.StatusNoContent)
}

func (a *accountAPI) me(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	p, err := a.svc.Profile(r.Context(), id)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *accountAPI) stepUp(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct{ Code, Password string }
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.svc.StepUp(r.Context(), id, in.Code, in.Password, a.client(r)); err != nil {
		writeError(w, a.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

/* ---------- Mi cuenta ---------- */

func (a *accountAPI) rename(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct{ Name string }
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.svc.Rename(r.Context(), id, in.Name); err != nil {
		writeError(w, a.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *accountAPI) changePassword(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct{ Current, Next string }
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	closed, err := a.svc.ChangePassword(r.Context(), id, in.Current, in.Next, a.client(r))
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	a.clearCookie(w, trustCookie)
	writeJSON(w, http.StatusOK, map[string]int{"closedSessions": closed})
}

func (a *accountAPI) changeEmail(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in struct{ Email, Password, Code string }
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	if err := a.svc.ChangeEmail(r.Context(), id, in.Email, in.Password, in.Code, a.client(r)); err != nil {
		writeError(w, a.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

/* ---------- Verificación en dos pasos ---------- */

type codeIn struct{ Code string }

func (a *accountAPI) twofaSetup(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	var in codeIn
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			writeError(w, a.log, err)
			return
		}
	}
	setup, err := a.svc.StartTwofa(r.Context(), id, in.Code)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, setup)
}

func (a *accountAPI) twofaConfirm(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	a.withCode(w, r, func(code string) (any, error) {
		codes, err := a.svc.ConfirmTwofa(r.Context(), id, code)
		if err == nil {
			a.clearCookie(w, trustCookie)
		}
		return map[string]any{"codes": codes}, err
	})
}

func (a *accountAPI) twofaCodes(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	a.withCode(w, r, func(code string) (any, error) {
		codes, err := a.svc.RegenerateCodes(r.Context(), id, code)
		return map[string]any{"codes": codes}, err
	})
}

func (a *accountAPI) twofaDisable(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	a.withCode(w, r, func(code string) (any, error) {
		err := a.svc.DisableTwofa(r.Context(), id, code)
		if err == nil {
			a.clearCookie(w, trustCookie)
		}
		return nil, err
	})
}

// withCode lee {"code": "..."} y responde con lo que devuelva fn.
func (a *accountAPI) withCode(w http.ResponseWriter, r *http.Request, fn func(code string) (any, error)) {
	var in codeIn
	if err := decode(r, &in); err != nil {
		writeError(w, a.log, err)
		return
	}
	out, err := fn(in.Code)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	if out == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

/* ---------- Sesiones y accesos ---------- */

func (a *accountAPI) sessions(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	list, err := a.svc.Sessions(r.Context(), id)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *accountAPI) closeSession(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	if err := a.svc.CloseSession(r.Context(), id, r.PathValue("id")); err != nil {
		writeError(w, a.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *accountAPI) closeOthers(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	n, err := a.svc.CloseOtherSessions(r.Context(), id)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"closed": n})
}

func (a *accountAPI) logins(w http.ResponseWriter, r *http.Request, id *account.Identity) {
	list, err := a.svc.RecentLogins(r.Context(), id)
	if err != nil {
		writeError(w, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
