package account

import (
	"context"
	"database/sql"
	"time"

	"ultraconsole/internal/auth"
	"ultraconsole/internal/store"
)

// TrustDuration es cuánto se recuerda un equipo marcado al verificar el código.
const TrustDuration = 30 * 24 * time.Hour

// TrustedDevices recuerda los equipos donde no hace falta volver a pedir el código de 2FA.
// Un equipo recordado necesita las tres cosas a la vez: la cookie que se le dio, el mismo navegador
// y la misma red. Con la cookie copiada a otro navegador, o desde otra red, se vuelve a pedir el código.
// Se borran todos al cambiar la contraseña o el 2FA.
type TrustedDevices struct{ db *sql.DB }

func (r *TrustedDevices) Create(ctx context.Context, userID string, c Client) (string, error) {
	tok := auth.Token()
	now := time.Now()
	_, err := r.db.ExecContext(ctx, `INSERT INTO trusted_devices (token_hash, user_id, created_at, expires_at, device, network) VALUES (?,?,?,?,?,?)`,
		auth.HashToken(tok), userID, now.UnixMilli(), now.Add(TrustDuration).UnixMilli(), c.Device(), c.Network())
	return tok, err
}

// Recognizes dice si el token pertenece a ese usuario y lo presenta el mismo navegador desde la misma red.
func (r *TrustedDevices) Recognizes(ctx context.Context, token, userID string, c Client) bool {
	if token == "" {
		return false
	}
	var n int
	r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM trusted_devices
		WHERE token_hash = ? AND user_id = ? AND expires_at > ? AND device = ? AND network = ?`,
		auth.HashToken(token), userID, store.Now(), c.Device(), c.Network()).Scan(&n)
	return n == 1
}

// Revoke deja de recordar un equipo (por ejemplo, al volver a recordarlo desde otra red).
func (r *TrustedDevices) Revoke(ctx context.Context, token string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE token_hash = ?`, auth.HashToken(token))
	return err
}

func (r *TrustedDevices) PurgeExpired(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE expires_at <= ?`, store.Now())
	return err
}

func (r *TrustedDevices) Forget(ctx context.Context, userID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE user_id = ?`, userID)
	return err
}

// LoginEvent es un intento de acceso, para "Accesos recientes".
type LoginEvent struct {
	At     int64
	OK     bool
	How    string
	IP     string
	Device string
}

type LoginEvents struct{ db *sql.DB }

const loginEventsKept = 50

func (r *LoginEvents) Add(ctx context.Context, userID string, e LoginEvent) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO login_events (user_id, at, ok, how, ip, device) VALUES (?,?,?,?,?,?)`,
		userID, store.Now(), e.OK, e.How, e.IP, e.Device)
	if err != nil {
		return err
	}
	// Se guardan solo los últimos de cada cuenta.
	_, err = r.db.ExecContext(ctx, `DELETE FROM login_events WHERE user_id = ? AND id NOT IN
		(SELECT id FROM login_events WHERE user_id = ? ORDER BY at DESC LIMIT ?)`, userID, userID, loginEventsKept)
	return err
}

func (r *LoginEvents) Recent(ctx context.Context, userID string, n int) ([]LoginEvent, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT at, ok, how, ip, device FROM login_events WHERE user_id = ? ORDER BY at DESC LIMIT ?`, userID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LoginEvent
	for rows.Next() {
		var e LoginEvent
		if err := rows.Scan(&e.At, &e.OK, &e.How, &e.IP, &e.Device); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
