// Package account: inicio de sesión, sesiones, verificación en dos pasos y datos de la propia cuenta.
package account

import (
	"fmt"
	"net/http"
	"time"
)

// Error es un fallo que se le puede mostrar a quien usa el panel tal cual.
type Error struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string { return e.Message }

func newErr(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

var (
	// Mismo mensaje si el email no existe o la contraseña falla: no se revela qué cuentas hay.
	ErrBadCredentials = newErr(http.StatusUnauthorized, "bad_credentials", "Email o contraseña incorrectos.")
	ErrSuspended      = newErr(http.StatusForbidden, "suspended", "Esta cuenta está suspendida. Habla con un administrador del panel.")
	ErrBadCode        = newErr(http.StatusUnauthorized, "bad_code", "Código incorrecto o vencido.")
	ErrBadRecovery    = newErr(http.StatusUnauthorized, "bad_recovery", "Ese código no es válido o ya se usó.")
	ErrTicketExpired  = newErr(http.StatusUnauthorized, "ticket_expired", "Pasó demasiado tiempo. Vuelve a escribir tu contraseña.")
	ErrUnauthorized   = newErr(http.StatusUnauthorized, "unauthorized", "Inicia sesión para continuar.")
	ErrBadPassword    = newErr(http.StatusUnauthorized, "bad_password", "La contraseña actual no es correcta.")
	ErrTwofaOff       = newErr(http.StatusConflict, "twofa_off", "La verificación en dos pasos no está activada.")
	ErrTwofaOn        = newErr(http.StatusConflict, "twofa_on", "La verificación en dos pasos ya está activada.")
	ErrNoSetup        = newErr(http.StatusConflict, "no_setup", "Vuelve a empezar: escanea el código otra vez.")
	ErrNotFound       = newErr(http.StatusNotFound, "not_found", "No existe.")
	ErrEmailTaken     = newErr(http.StatusConflict, "email_taken", "Ya hay una cuenta con ese email.")
)

func invalid(msg string) *Error { return newErr(http.StatusBadRequest, "invalid", msg) }

func tooMany(wait time.Duration) *Error {
	mins := int(wait.Minutes()) + 1
	e := newErr(http.StatusTooManyRequests, "rate_limited", fmt.Sprintf("Demasiados intentos. Espera %d %s.", mins, plural(mins, "minuto", "minutos")))
	e.RetryAfter = wait
	return e
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
