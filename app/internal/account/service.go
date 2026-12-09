package account

import (
	"context"
	"sync"
	"time"

	"ultraconsole/internal/auth"
	"ultraconsole/internal/store"
)

// Service reúne las reglas de la cuenta. Los handlers HTTP solo traducen JSON a llamadas de aquí.
type Service struct {
	users    *Users
	sessions *Sessions
	trusted  *TrustedDevices
	events   *LoginEvents
	sealer   *auth.Sealer
	audit    func(actor, action, target, detail string)
	issuer   string
	tickets  *tickets

	// Fuerza bruta: 5 fallos por cuenta y 20 por IP cada 15 minutos.
	byAccount *auth.Limiter
	byIP      *auth.Limiter

	// dummyHash iguala el tiempo de respuesta cuando el email no existe, para no delatar qué cuentas hay.
	dummyHash string

	// now es el reloj de los códigos y los límites; las pruebas lo reemplazan para no esperar 30 s reales.
	now func() time.Time
}

// Option ajusta el servicio al crearlo.
type Option func(*Service)

// WithClock usa otro reloj (para pruebas).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

func NewService(st *store.Store, sealer *auth.Sealer, issuer string, opts ...Option) *Service {
	dummy, _ := auth.HashPassword(auth.Token())
	s := &Service{
		users:     &Users{db: st.DB},
		sessions:  &Sessions{db: st.DB},
		trusted:   &TrustedDevices{db: st.DB},
		events:    &LoginEvents{db: st.DB},
		sealer:    sealer,
		audit:     st.Audit,
		issuer:    issuer,
		tickets:   newTickets(),
		byAccount: auth.NewLimiter(5, 15*time.Minute),
		byIP:      auth.NewLimiter(20, 15*time.Minute),
		dummyHash: dummy,
		now:       time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Identity es quien hizo la petición, ya autenticado.
type Identity struct {
	User    *User
	Session *Session
}

// Authenticate valida la cookie de sesión. Cuentas suspendidas o eliminadas pierden el acceso al instante.
func (s *Service) Authenticate(ctx context.Context, token string, c Client) (*Identity, error) {
	if token == "" {
		return nil, ErrUnauthorized
	}
	sess, err := s.sessions.Find(ctx, token)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, ErrUnauthorized
	}
	u, err := s.users.ByID(ctx, sess.UserID)
	if err != nil {
		return nil, err
	}
	if u == nil || u.Status != StatusActive {
		s.sessions.DeleteToken(ctx, token)
		return nil, ErrUnauthorized
	}
	if s.now().Sub(time.UnixMilli(sess.SeenAt)) >= touchEvery {
		s.users.Touch(ctx, u.ID)
	}
	if err := s.sessions.Touch(ctx, sess, c); err != nil {
		return nil, err
	}
	return &Identity{User: u, Session: sess}, nil
}

// StartCleanup borra sesiones vencidas cada hora mientras ctx siga vivo.
func (s *Service) StartCleanup(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			s.sessions.PurgeExpired(ctx)
			s.trusted.PurgeExpired(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Service) totpOf(u *User) (auth.TOTP, error) {
	secret, err := s.sealer.Open(u.TOTPSecret)
	if err != nil {
		return auth.TOTP{}, err
	}
	return auth.NewTOTP(secret), nil
}

// checkTOTP verifica un código de la app y lo "gasta" para que no sirva dos veces.
func (s *Service) checkTOTP(ctx context.Context, u *User, code string) error {
	if !u.HasTwofa() {
		return ErrTwofaOff
	}
	t, err := s.totpOf(u)
	if err != nil {
		return err
	}
	step, ok := t.Verify(code, s.now(), u.TOTPLastStep)
	if !ok {
		return ErrBadCode
	}
	u.TOTPLastStep = step
	return s.users.SetTOTPStep(ctx, u.ID, step)
}

func (s *Service) checkRecovery(ctx context.Context, u *User, code string) error {
	norm := auth.NormalizeRecoveryCode(code)
	if len(norm) != 8 {
		return ErrBadRecovery
	}
	ok, err := s.users.UseRecoveryCode(ctx, u.ID, auth.HashToken(norm))
	if err != nil {
		return err
	}
	if !ok {
		return ErrBadRecovery
	}
	return nil
}

// limited comprueba los límites de intentos de una cuenta y de una IP antes de verificar nada.
func (s *Service) limited(accountKey, ip string) error {
	now := s.now()
	if blocked, wait := s.byAccount.Blocked(accountKey, now); blocked {
		return tooMany(wait)
	}
	if blocked, wait := s.byIP.Blocked(ip, now); blocked {
		return tooMany(wait)
	}
	return nil
}

func (s *Service) failed(accountKey, ip string) {
	now := s.now()
	s.byAccount.Fail(accountKey, now)
	s.byIP.Fail(ip, now)
}

/* ---------- Tickets: el paso entre la contraseña correcta y el código de 2FA ---------- */

const (
	ticketTTL      = 5 * time.Minute
	ticketAttempts = 5
)

type ticket struct {
	userID   string
	expires  time.Time
	attempts int
}

// tickets vive en memoria: si el panel se reinicia en medio, basta con volver a escribir la contraseña.
type tickets struct {
	mu sync.Mutex
	m  map[string]*ticket
}

func newTickets() *tickets { return &tickets{m: map[string]*ticket{}} }

func (t *tickets) issue(userID string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for k, v := range t.m {
		if now.After(v.expires) {
			delete(t.m, k)
		}
	}
	tok := auth.Token()
	t.m[tok] = &ticket{userID: userID, expires: now.Add(ticketTTL)}
	return tok
}

// get devuelve el usuario del ticket si sigue vigente y le quedan intentos.
func (t *tickets) get(tok string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.m[tok]
	if !ok || time.Now().After(v.expires) || v.attempts >= ticketAttempts {
		delete(t.m, tok)
		return "", false
	}
	return v.userID, true
}

// fail suma un intento; al quinto el ticket se anula y hay que volver a la contraseña.
func (t *tickets) fail(tok string) (exhausted bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.m[tok]
	if !ok {
		return true
	}
	v.attempts++
	if v.attempts >= ticketAttempts {
		delete(t.m, tok)
		return true
	}
	return false
}

func (t *tickets) drop(tok string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, tok)
}
