package account

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ultraconsole/internal/auth"
	"ultraconsole/internal/store"
)

// Una sesión dura como máximo 30 días y se cierra sola tras 7 sin usarse.
const (
	sessionMaxAge = 30 * 24 * time.Hour
	sessionIdle   = 7 * 24 * time.Hour
	// La actividad se anota como mucho una vez por minuto, para no escribir en cada petición.
	touchEvery = time.Minute
)

// Session es una sesión abierta. ID es el hash del token: se puede mostrar sin riesgo; el token solo lo tiene la cookie.
type Session struct {
	ID        string
	UserID    string
	CreatedAt int64
	SeenAt    int64
	ExpiresAt int64
	IP        string
	Agent     string
}

type Sessions struct{ db *sql.DB }

func expiry(created, seen time.Time) int64 {
	return min(created.Add(sessionMaxAge).UnixMilli(), seen.Add(sessionIdle).UnixMilli())
}

func (r *Sessions) Create(ctx context.Context, userID string, c Client) (token string, err error) {
	token = auth.Token()
	now := time.Now()
	_, err = r.db.ExecContext(ctx, `INSERT INTO sessions (id_hash, user_id, created_at, seen_at, expires_at, ip, agent) VALUES (?,?,?,?,?,?,?)`,
		auth.HashToken(token), userID, now.UnixMilli(), now.UnixMilli(), expiry(now, now), c.IP, c.Agent)
	return token, err
}

// Find devuelve la sesión del token si sigue vigente, o nil.
func (r *Sessions) Find(ctx context.Context, token string) (*Session, error) {
	var s Session
	err := r.db.QueryRowContext(ctx, `SELECT id_hash, user_id, created_at, seen_at, expires_at, COALESCE(ip,''), COALESCE(agent,'')
		FROM sessions WHERE id_hash = ? AND expires_at > ?`, auth.HashToken(token), store.Now()).
		Scan(&s.ID, &s.UserID, &s.CreatedAt, &s.SeenAt, &s.ExpiresAt, &s.IP, &s.Agent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &s, err
}

// Touch anota actividad y extiende el vencimiento por inactividad.
func (r *Sessions) Touch(ctx context.Context, s *Session, c Client) error {
	now := time.Now()
	if now.Sub(time.UnixMilli(s.SeenAt)) < touchEvery {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `UPDATE sessions SET seen_at = ?, expires_at = ?, ip = ? WHERE id_hash = ?`,
		now.UnixMilli(), expiry(time.UnixMilli(s.CreatedAt), now), c.IP, s.ID)
	return err
}

func (r *Sessions) List(ctx context.Context, userID string) ([]Session, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id_hash, user_id, created_at, seen_at, expires_at, COALESCE(ip,''), COALESCE(agent,'')
		FROM sessions WHERE user_id = ? AND expires_at > ? ORDER BY seen_at DESC`, userID, store.Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.ID, &s.UserID, &s.CreatedAt, &s.SeenAt, &s.ExpiresAt, &s.IP, &s.Agent); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Delete cierra una sesión de ese usuario. Devuelve false si no era suya o no existía.
func (r *Sessions) Delete(ctx context.Context, userID, id string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// DeleteOthers cierra todas las sesiones del usuario menos keepID ("" las cierra todas).
func (r *Sessions) DeleteOthers(ctx context.Context, userID, keepID string) (int, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id_hash <> ?`, userID, keepID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (r *Sessions) DeleteToken(ctx context.Context, token string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, auth.HashToken(token))
	return err
}

func (r *Sessions) PurgeExpired(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, store.Now())
	return err
}
