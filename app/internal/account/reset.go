package account

import (
	"context"

	"ultraconsole/internal/auth"
)

// StepUpStrict pide contraseña y código de la app de autenticación a la vez: para lo que no se puede deshacer
// y afecta a todo el panel (restablecer de fábrica, volver a una versión anterior). Sin 2FA activa no se permite.
func (s *Service) StepUpStrict(ctx context.Context, id *Identity, code, password string, c Client) error {
	if !id.User.HasTwofa() {
		return ErrTwofaOff
	}
	key := "stepup:" + id.User.ID
	if err := s.limited(key, c.IP); err != nil {
		return err
	}
	err := s.checkTOTP(ctx, id.User, code)
	if err == nil && !auth.CheckPassword(id.User.PasswordHash, password) {
		err = ErrBadPassword
	}
	if err != nil {
		s.failed(key, c.IP)
		return err
	}
	s.byAccount.Reset(key)
	return nil
}

// FactoryReset deja las cuentas como recién instalado: solo queda el propietario, con su contraseña y su 2FA.
// Se borran las demás cuentas, los roles, las invitaciones, todas las sesiones (también la de quien lo pide),
// los dispositivos de confianza, el registro de accesos y la auditoría.
func (s *Service) FactoryReset(ctx context.Context, ownerID string) error {
	tx, err := s.users.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM sessions`,
		`DELETE FROM links`,
		`DELETE FROM trusted_devices`,
		`DELETE FROM login_events`,
		`DELETE FROM audit`,
		`DELETE FROM grants WHERE user_id <> ?`,
		`DELETE FROM recovery_codes WHERE user_id <> ?`,
		`DELETE FROM users WHERE id <> ?`,
		`DELETE FROM roles WHERE owner = 0`,
	} {
		var args []any
		if containsParam(q) {
			args = []any{ownerID}
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func containsParam(q string) bool {
	for i := range q {
		if q[i] == '?' {
			return true
		}
	}
	return false
}
