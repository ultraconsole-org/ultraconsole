package account

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"ultraconsole/internal/store"
)

type Status string

const (
	StatusActive    Status = "active"
	StatusInvited   Status = "invited"
	StatusSuspended Status = "suspended"
)

// User es una cuenta del panel tal como está en la base. Los secretos TOTP van cifrados.
type User struct {
	ID            string
	Email         string
	Name          string
	PasswordHash  string
	PasswordAt    int64
	Status        Status
	Owner         bool
	TOTPSecret    []byte
	TOTPSince     int64
	TOTPLastStep  int64
	TOTPPending   []byte
	TOTPPendingAt int64
}

func (u *User) HasTwofa() bool { return len(u.TOTPSecret) > 0 }
func (u *User) CanLogin() bool { return u.Status == StatusActive && u.PasswordHash != "" }

// Users es el repositorio de cuentas: solo lee y escribe, sin reglas de negocio.
type Users struct{ db *sql.DB }

const userCols = `id, email, name, COALESCE(password_hash, ''), COALESCE(password_at, 0), status, owner,
	totp_secret, COALESCE(totp_since, 0), totp_last_step, totp_pending, COALESCE(totp_pending_at, 0)`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.PasswordAt, &u.Status, &u.Owner,
		&u.TOTPSecret, &u.TOTPSince, &u.TOTPLastStep, &u.TOTPPending, &u.TOTPPendingAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

func (r *Users) ByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(r.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, strings.ToLower(email)))
}

func (r *Users) ByID(ctx context.Context, id string) (*User, error) {
	return scanUser(r.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (r *Users) EmailTaken(ctx context.Context, email, exceptID string) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE email = ? AND id <> ?`, email, exceptID).Scan(&n)
	return n > 0, err
}

func (r *Users) exec(ctx context.Context, q string, args ...any) error {
	_, err := r.db.ExecContext(ctx, q, args...)
	return err
}

func (r *Users) SetName(ctx context.Context, id, name string) error {
	return r.exec(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, id)
}

func (r *Users) SetEmail(ctx context.Context, id, email string) error {
	return r.exec(ctx, `UPDATE users SET email = ? WHERE id = ?`, email, id)
}

func (r *Users) SetPassword(ctx context.Context, id, hash string) error {
	return r.exec(ctx, `UPDATE users SET password_hash = ?, password_at = ? WHERE id = ?`, hash, store.Now(), id)
}

func (r *Users) Touch(ctx context.Context, id string) error {
	return r.exec(ctx, `UPDATE users SET last_seen = ? WHERE id = ?`, store.Now(), id)
}

func (r *Users) SetPendingTOTP(ctx context.Context, id string, sealed []byte) error {
	return r.exec(ctx, `UPDATE users SET totp_pending = ?, totp_pending_at = ? WHERE id = ?`, sealed, store.Now(), id)
}

func (r *Users) SetTOTPStep(ctx context.Context, id string, step int64) error {
	return r.exec(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ?`, step, id)
}

// EnableTOTP pasa la clave pendiente a definitiva y reemplaza los códigos de recuperación, todo junto.
func (r *Users) EnableTOTP(ctx context.Context, id string, sealed []byte, step int64, codeHashes []string) error {
	return r.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret = ?, totp_since = ?, totp_last_step = ?, totp_pending = NULL, totp_pending_at = NULL WHERE id = ?`, sealed, store.Now(), step, id); err != nil {
			return err
		}
		return replaceCodes(ctx, tx, id, codeHashes)
	})
}

func (r *Users) DisableTOTP(ctx context.Context, id string) error {
	return r.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret = NULL, totp_since = NULL, totp_last_step = 0, totp_pending = NULL, totp_pending_at = NULL WHERE id = ?`, id); err != nil {
			return err
		}
		return replaceCodes(ctx, tx, id, nil)
	})
}

func (r *Users) ReplaceRecoveryCodes(ctx context.Context, id string, hashes []string) error {
	return r.tx(ctx, func(tx *sql.Tx) error { return replaceCodes(ctx, tx, id, hashes) })
}

// UseRecoveryCode marca el código como usado. Devuelve false si no existe o ya se había usado.
func (r *Users) UseRecoveryCode(ctx context.Context, id, hash string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`, store.Now(), id, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (r *Users) RecoveryCodesLeft(ctx context.Context, id string) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, id).Scan(&n)
	return n, err
}

// RoleLabel es lo que se muestra como rol: "Propietario" o los roles vigentes separados por coma.
func (r *Users) RoleLabel(ctx context.Context, u *User) (string, error) {
	if u.Owner {
		return "Propietario", nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT r.name FROM grants g JOIN roles r ON r.id = g.role_id
		WHERE g.user_id = ? AND (g.until IS NULL OR g.until > ?) ORDER BY r.name`, u.ID, store.Now())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	if len(names) == 0 {
		return "Sin rol", rows.Err()
	}
	return strings.Join(names, ", "), rows.Err()
}

func replaceCodes(ctx context.Context, tx *sql.Tx, id string, hashes []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, id); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, id, h); err != nil {
			return err
		}
	}
	return nil
}

func (r *Users) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
