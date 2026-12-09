package account

import (
	"context"
	"errors"
	"strings"

	"ultraconsole/internal/auth"
)

// LoginResult dice cómo sigue el inicio de sesión.
// Con SessionToken ya se entró; con Ticket falta el código de la app.
type LoginResult struct {
	SessionToken string
	Ticket       string
	TrustToken   string
	// Twofa indica si la cuenta tiene verificación en dos pasos (la interfaz sugiere activarla si no).
	Twofa bool
}

func (r *LoginResult) Done() bool { return r.SessionToken != "" }

// Login es el primer paso: email y contraseña. trustToken es la cookie de equipo recordado, si la hay.
func (s *Service) Login(ctx context.Context, email, password, trustToken string, c Client) (*LoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if err := s.limited(email, c.IP); err != nil {
		return nil, err
	}
	u, err := s.users.ByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	if u == nil || u.PasswordHash == "" {
		auth.CheckPassword(s.dummyHash, password)
		s.failed(email, c.IP)
		return nil, ErrBadCredentials
	}
	if !auth.CheckPassword(u.PasswordHash, password) {
		s.failed(email, c.IP)
		s.record(ctx, u, c, false, "Contraseña incorrecta")
		return nil, ErrBadCredentials
	}
	if u.Status == StatusSuspended {
		s.record(ctx, u, c, false, "Cuenta suspendida")
		return nil, ErrSuspended
	}
	if !u.CanLogin() {
		return nil, ErrBadCredentials
	}
	if u.HasTwofa() {
		if s.trusted.Recognizes(ctx, trustToken, u.ID, c) {
			return s.finish(ctx, u, c, "Contraseña · equipo recordado", SecondFactor{})
		}
		return &LoginResult{Ticket: s.tickets.issue(u.ID), Twofa: true}, nil
	}
	return s.finish(ctx, u, c, "Contraseña", SecondFactor{})
}

// SecondFactor es el código del segundo paso: de la app o de recuperación.
type SecondFactor struct {
	Code     string
	Recovery string
	// Trust recuerda este equipo (navegador y red) 30 días.
	Trust bool
	// PrevTrust es la cookie de equipo recordado que ya tenía el navegador: se reemplaza si se vuelve a recordar.
	PrevTrust string
}

// VerifyLogin completa el inicio de sesión con el código.
func (s *Service) VerifyLogin(ctx context.Context, ticketTok string, f SecondFactor, c Client) (*LoginResult, error) {
	userID, ok := s.tickets.get(ticketTok)
	if !ok {
		return nil, ErrTicketExpired
	}
	if err := s.limited(userID, c.IP); err != nil {
		return nil, err
	}
	u, err := s.users.ByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil || !u.CanLogin() || !u.HasTwofa() {
		s.tickets.drop(ticketTok)
		return nil, ErrTicketExpired
	}

	how := "Contraseña y código"
	if f.Recovery != "" {
		how = "Código de recuperación"
		err = s.checkRecovery(ctx, u, f.Recovery)
	} else {
		err = s.checkTOTP(ctx, u, f.Code)
	}
	if err != nil {
		var userErr *Error
		if !errors.As(err, &userErr) {
			return nil, err
		}
		s.failed(userID, c.IP)
		failure := "Código incorrecto"
		if f.Recovery != "" {
			failure = "Código de recuperación inválido"
		}
		s.record(ctx, u, c, false, failure)
		if s.tickets.fail(ticketTok) {
			return nil, ErrTicketExpired
		}
		return nil, err
	}
	s.tickets.drop(ticketTok)
	return s.finish(ctx, u, c, how, f)
}

func (s *Service) finish(ctx context.Context, u *User, c Client, how string, f SecondFactor) (*LoginResult, error) {
	tok, err := s.sessions.Create(ctx, u.ID, c)
	if err != nil {
		return nil, err
	}
	res := &LoginResult{SessionToken: tok, Twofa: u.HasTwofa()}
	if f.Trust {
		if f.PrevTrust != "" {
			s.trusted.Revoke(ctx, f.PrevTrust)
		}
		if res.TrustToken, err = s.trusted.Create(ctx, u.ID, c); err != nil {
			return nil, err
		}
	}
	s.byAccount.Reset(u.Email)
	s.byAccount.Reset(u.ID)
	s.users.Touch(ctx, u.ID)
	s.record(ctx, u, c, true, how)
	return res, nil
}

func (s *Service) record(ctx context.Context, u *User, c Client, ok bool, how string) {
	s.events.Add(ctx, u.ID, LoginEvent{OK: ok, How: how, IP: c.IP, Device: c.Device()})
}

func (s *Service) Logout(ctx context.Context, token string) error {
	return s.sessions.DeleteToken(ctx, token)
}

// StepUp confirma que quien está frente a la sesión es el dueño de la cuenta antes de una acción delicada:
// con el código de la app si tiene 2FA, o con la contraseña si no.
func (s *Service) StepUp(ctx context.Context, id *Identity, code, password string, c Client) error {
	key := "stepup:" + id.User.ID
	if err := s.limited(key, c.IP); err != nil {
		return err
	}
	var err error
	if id.User.HasTwofa() {
		err = s.checkTOTP(ctx, id.User, code)
	} else if !auth.CheckPassword(id.User.PasswordHash, password) {
		err = ErrBadPassword
	}
	if err != nil {
		s.failed(key, c.IP)
		return err
	}
	s.byAccount.Reset(key)
	return nil
}
