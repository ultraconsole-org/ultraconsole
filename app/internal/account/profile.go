package account

import (
	"context"
	"strings"

	"ultraconsole/internal/auth"
)

// Profile es lo que la interfaz sabe de la cuenta con sesión abierta.
type Profile struct {
	ID         string `json:"id"`
	Email      string `json:"email"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	Owner      bool   `json:"owner"`
	PasswordAt int64  `json:"passwordAt"`
	// TwofaSince es 0 si no tiene verificación en dos pasos.
	TwofaSince int64 `json:"twofaSince"`
	CodesLeft  int   `json:"codesLeft"`
	SessionAt  int64 `json:"sessionAt"`
	// Access es lo que puede hacer: la interfaz esconde lo demás, y el servidor lo exige igual.
	Access *AccessView `json:"access"`
}

func (s *Service) Profile(ctx context.Context, id *Identity) (*Profile, error) {
	u := id.User
	role, err := s.users.RoleLabel(ctx, u)
	if err != nil {
		return nil, err
	}
	left := 0
	if u.HasTwofa() {
		if left, err = s.users.RecoveryCodesLeft(ctx, u.ID); err != nil {
			return nil, err
		}
	}
	acc, err := s.Access(ctx, u)
	if err != nil {
		return nil, err
	}
	return &Profile{
		Access: acc.View(),
		ID:     u.ID, Email: u.Email, Name: u.Name, Role: role, Owner: u.Owner,
		PasswordAt: u.PasswordAt, TwofaSince: u.TOTPSince, CodesLeft: left, SessionAt: id.Session.CreatedAt,
	}, nil
}

func (s *Service) Rename(ctx context.Context, id *Identity, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return invalid("Escribe un nombre de hasta 80 caracteres.")
	}
	return s.users.SetName(ctx, id.User.ID, name)
}

// ChangePassword exige la actual, cierra las demás sesiones y olvida los dispositivos de confianza.
func (s *Service) ChangePassword(ctx context.Context, id *Identity, current, next string, c Client) (closed int, err error) {
	u := id.User
	if err := s.checkCurrentPassword(u, current, c); err != nil {
		return 0, err
	}
	if current == next {
		return 0, invalid("La nueva tiene que ser distinta a la actual.")
	}
	if err := auth.ValidatePassword(next, u.Email); err != nil {
		return 0, invalid(capitalize(err.Error()) + ".")
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		return 0, err
	}
	if err := s.users.SetPassword(ctx, u.ID, hash); err != nil {
		return 0, err
	}
	s.trusted.Forget(ctx, u.ID)
	s.audit(u.Email, "user.change_password", u.Email, "")
	return s.sessions.DeleteOthers(ctx, u.ID, id.Session.ID)
}

// ChangeEmail pide la contraseña y, si hay 2FA, también el código.
func (s *Service) ChangeEmail(ctx context.Context, id *Identity, email, password, code string, c Client) error {
	u := id.User
	email, err := auth.NormalizeEmail(email)
	if err != nil {
		return invalid("Ese email no es válido.")
	}
	if email == u.Email {
		return invalid("Es el mismo email que ya tienes.")
	}
	if err := s.checkCurrentPassword(u, password, c); err != nil {
		return err
	}
	if u.HasTwofa() {
		if err := s.guardedTOTP(ctx, u, code); err != nil {
			return err
		}
	}
	taken, err := s.users.EmailTaken(ctx, email, u.ID)
	if err != nil {
		return err
	}
	if taken {
		return ErrEmailTaken
	}
	if err := s.users.SetEmail(ctx, u.ID, email); err != nil {
		return err
	}
	s.audit(u.Email, "user.change_email", email, "antes: "+u.Email)
	return nil
}

func (s *Service) checkCurrentPassword(u *User, password string, c Client) error {
	key := "pw:" + u.ID
	if err := s.limited(key, c.IP); err != nil {
		return err
	}
	if !auth.CheckPassword(u.PasswordHash, password) {
		s.failed(key, c.IP)
		return ErrBadPassword
	}
	s.byAccount.Reset(key)
	return nil
}

// SessionView es una sesión tal como se muestra en Seguridad.
type SessionView struct {
	ID      string `json:"id"`
	Device  string `json:"device"`
	IP      string `json:"ip"`
	At      int64  `json:"at"`
	Current bool   `json:"current"`
}

func (s *Service) Sessions(ctx context.Context, id *Identity) ([]SessionView, error) {
	list, err := s.sessions.List(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make([]SessionView, len(list))
	for i, x := range list {
		out[i] = SessionView{ID: x.ID, Device: DeviceLabel(x.Agent), IP: x.IP, At: x.SeenAt, Current: x.ID == id.Session.ID}
	}
	return out, nil
}

func (s *Service) CloseSession(ctx context.Context, id *Identity, sessionID string) error {
	if sessionID == id.Session.ID {
		return invalid("Para cerrar esta sesión usa Cerrar sesión.")
	}
	ok, err := s.sessions.Delete(ctx, id.User.ID, sessionID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func (s *Service) CloseOtherSessions(ctx context.Context, id *Identity) (int, error) {
	return s.sessions.DeleteOthers(ctx, id.User.ID, id.Session.ID)
}

type LoginView struct {
	At     int64  `json:"at"`
	OK     bool   `json:"ok"`
	How    string `json:"how"`
	IP     string `json:"ip"`
	Device string `json:"where"`
}

func (s *Service) RecentLogins(ctx context.Context, id *Identity) ([]LoginView, error) {
	list, err := s.events.Recent(ctx, id.User.ID, 10)
	if err != nil {
		return nil, err
	}
	out := make([]LoginView, len(list))
	for i, e := range list {
		out[i] = LoginView{At: e.At, OK: e.OK, How: e.How, IP: e.IP, Device: e.Device}
	}
	return out, nil
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
