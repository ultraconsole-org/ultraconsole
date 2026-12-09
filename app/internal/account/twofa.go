package account

import (
	"context"
	"time"

	"ultraconsole/internal/auth"
)

// Una clave escaneada y sin confirmar vale 15 minutos.
const pendingTTL = 15 * time.Minute

// TwofaSetup es lo que necesita la app del teléfono: la URI para el QR y la clave para escribirla a mano.
type TwofaSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// StartTwofa genera una clave nueva pendiente de confirmar. Si ya hay 2FA (cambio de teléfono),
// pide antes un código del teléfono actual.
func (s *Service) StartTwofa(ctx context.Context, id *Identity, currentCode string) (*TwofaSetup, error) {
	u := id.User
	if u.HasTwofa() {
		if err := s.guardedTOTP(ctx, u, currentCode); err != nil {
			return nil, err
		}
	}
	secret := auth.NewTOTPSecret()
	if err := s.users.SetPendingTOTP(ctx, u.ID, s.sealer.Seal(secret)); err != nil {
		return nil, err
	}
	t := auth.NewTOTP(secret)
	return &TwofaSetup{Secret: t.Base32(), URI: t.URI(s.issuer, u.Email)}, nil
}

// ConfirmTwofa activa la clave pendiente si el código coincide y devuelve los códigos de recuperación,
// que solo se muestran esta vez. Los dispositivos de confianza se olvidan.
func (s *Service) ConfirmTwofa(ctx context.Context, id *Identity, code string) ([]string, error) {
	u := id.User
	if len(u.TOTPPending) == 0 || s.now().Sub(time.UnixMilli(u.TOTPPendingAt)) > pendingTTL {
		return nil, ErrNoSetup
	}
	secret, err := s.sealer.Open(u.TOTPPending)
	if err != nil {
		return nil, err
	}
	step, ok := auth.NewTOTP(secret).Verify(code, s.now(), 0)
	if !ok {
		return nil, ErrBadCode
	}
	codes, hashes := newCodes()
	if err := s.users.EnableTOTP(ctx, u.ID, s.sealer.Seal(secret), step, hashes); err != nil {
		return nil, err
	}
	s.trusted.Forget(ctx, u.ID)
	action := "twofa.enable"
	if u.HasTwofa() {
		action = "twofa.change_device"
	}
	s.audit(u.Email, action, u.Email, "")
	return codes, nil
}

// RegenerateCodes reemplaza los códigos de recuperación; los anteriores dejan de servir.
func (s *Service) RegenerateCodes(ctx context.Context, id *Identity, code string) ([]string, error) {
	if err := s.guardedTOTP(ctx, id.User, code); err != nil {
		return nil, err
	}
	codes, hashes := newCodes()
	if err := s.users.ReplaceRecoveryCodes(ctx, id.User.ID, hashes); err != nil {
		return nil, err
	}
	s.audit(id.User.Email, "twofa.new_codes", id.User.Email, "")
	return codes, nil
}

func (s *Service) DisableTwofa(ctx context.Context, id *Identity, code string) error {
	if err := s.guardedTOTP(ctx, id.User, code); err != nil {
		return err
	}
	if err := s.users.DisableTOTP(ctx, id.User.ID); err != nil {
		return err
	}
	s.trusted.Forget(ctx, id.User.ID)
	s.audit(id.User.Email, "twofa.disable", id.User.Email, "")
	return nil
}

// guardedTOTP verifica un código con límite de intentos: una sesión robada no puede probar códigos sin fin.
func (s *Service) guardedTOTP(ctx context.Context, u *User, code string) error {
	key := "totp:" + u.ID
	if blocked, wait := s.byAccount.Blocked(key, s.now()); blocked {
		return tooMany(wait)
	}
	if err := s.checkTOTP(ctx, u, code); err != nil {
		if err == ErrBadCode {
			s.byAccount.Fail(key, s.now())
		}
		return err
	}
	s.byAccount.Reset(key)
	return nil
}

func newCodes() (codes, hashes []string) {
	codes = auth.NewRecoveryCodes()
	hashes = make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = auth.HashToken(auth.NormalizeRecoveryCode(c))
	}
	return codes, hashes
}
