package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"ultraconsole/internal/store"
)

// OwnerRole es el rol del propietario: tiene todo, siempre, y no se edita ni se asigna.
const OwnerRole = "owner"

var ErrOwnerExists = errors.New("ya hay un propietario")

func NormalizeEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || !strings.Contains(s[strings.LastIndex(s, "@"):], ".") {
		return "", errors.New("ese email no es válido")
	}
	return strings.ToLower(s), nil
}

// CreateOwner crea la primera cuenta. Solo se puede una vez: después, el propietario invita al resto desde el panel.
func CreateOwner(s *store.Store, email, name, password string) error {
	email, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("falta el nombre")
	}
	if err := ValidatePassword(password, email); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	tx.QueryRow(`SELECT COUNT(*) FROM users WHERE owner = 1`).Scan(&n)
	if n > 0 {
		return ErrOwnerExists
	}
	now := store.Now()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO roles (id, name, perms, servers, owner, created_at) VALUES (?, 'Propietario', '["*"]', '"all"', 1, ?)`, OwnerRole, now); err != nil {
		return err
	}
	id := NewID()
	if _, err := tx.Exec(`INSERT INTO users (id, email, name, password_hash, password_at, status, owner, created_at) VALUES (?,?,?,?,?, 'active', 1, ?)`, id, email, name, hash, now, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO grants (user_id, role_id, until, by, at) VALUES (?, ?, NULL, 'Instalación', ?)`, id, OwnerRole, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Audit("Instalación", "owner.create", email, "")
	return nil
}

// ResetPassword cambia la contraseña desde la terminal del servidor y cierra todas las sesiones de esa cuenta.
// Es la vía de recuperación del propietario: quien la usa ya tiene acceso root a la máquina.
func ResetPassword(s *store.Store, email, password string) error {
	email, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	var id string
	if err := s.DB.QueryRow(`SELECT id FROM users WHERE email = ?`, email).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no hay ninguna cuenta con %s", email)
		}
		return err
	}
	if err := ValidatePassword(password, email); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tx.Exec(`UPDATE users SET password_hash = ?, password_at = ?, status = CASE status WHEN 'invited' THEN 'active' ELSE status END WHERE id = ?`, hash, store.Now(), id)
	tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id)
	tx.Exec(`DELETE FROM links WHERE user_id = ? AND kind = 'reset'`, id)
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Audit("Terminal", "user.reset_password", email, "")
	return nil
}

func OwnerEmail(s *store.Store) (string, error) {
	var e string
	err := s.DB.QueryRow(`SELECT email FROM users WHERE owner = 1`).Scan(&e)
	return e, err
}
