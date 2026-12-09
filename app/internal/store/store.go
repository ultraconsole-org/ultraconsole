// Package store guarda el estado del panel en un único archivo SQLite.
package store

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ DB *sql.DB }

// Open abre la base en modo WAL: muchas lecturas a la vez y una escritura, que es lo que hace el panel.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite escribe de a uno; así no hay bloqueos entre conexiones.
	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// Cada migración se aplica una sola vez, en orden. No se editan las ya publicadas: se agrega una nueva.
var migrations = []string{
	`CREATE TABLE roles (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL UNIQUE,
		perms      TEXT NOT NULL DEFAULT '[]',
		servers    TEXT NOT NULL DEFAULT '"all"',
		owner      INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE users (
		id            TEXT PRIMARY KEY,
		email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
		name          TEXT NOT NULL,
		password_hash TEXT,
		password_at   INTEGER,
		status        TEXT NOT NULL CHECK (status IN ('active','invited','suspended')),
		owner         INTEGER NOT NULL DEFAULT 0,
		totp_secret   BLOB,
		totp_since    INTEGER,
		last_seen     INTEGER,
		created_at    INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX one_owner ON users(owner) WHERE owner = 1;
	CREATE TABLE grants (
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		role_id TEXT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
		until   INTEGER,
		by      TEXT NOT NULL,
		at      INTEGER NOT NULL,
		PRIMARY KEY (user_id, role_id)
	);
	-- Enlaces de invitación y restablecimiento: se guarda solo el hash del token.
	CREATE TABLE links (
		token_hash TEXT PRIMARY KEY,
		user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind       TEXT NOT NULL CHECK (kind IN ('invite','reset')),
		expires_at INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE sessions (
		id_hash    TEXT PRIMARY KEY,
		user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at INTEGER NOT NULL,
		seen_at    INTEGER NOT NULL,
		expires_at INTEGER NOT NULL,
		ip         TEXT,
		agent      TEXT
	);
	CREATE TABLE recovery_codes (
		user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		code_hash TEXT NOT NULL,
		used_at   INTEGER,
		PRIMARY KEY (user_id, code_hash)
	);
	CREATE TABLE audit (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		at      INTEGER NOT NULL,
		actor   TEXT,
		action  TEXT NOT NULL,
		target  TEXT,
		detail  TEXT
	);
	CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,

	// 2: verificación en dos pasos, dispositivos de confianza e historial de accesos.
	`ALTER TABLE users ADD COLUMN totp_pending BLOB;
	ALTER TABLE users ADD COLUMN totp_pending_at INTEGER;
	ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX sessions_user ON sessions(user_id);
	CREATE TABLE trusted_devices (
		token_hash TEXT PRIMARY KEY,
		user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE TABLE login_events (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
		at      INTEGER NOT NULL,
		ok      INTEGER NOT NULL,
		how     TEXT NOT NULL,
		ip      TEXT NOT NULL,
		device  TEXT NOT NULL
	);
	CREATE INDEX login_events_user ON login_events(user_id, at);`,

	// 3: un equipo recordado queda atado a su navegador y a su red. Los anteriores no tienen esos datos y se descartan.
	`DELETE FROM trusted_devices;
	ALTER TABLE trusted_devices ADD COLUMN device TEXT NOT NULL DEFAULT '';
	ALTER TABLE trusted_devices ADD COLUMN network TEXT NOT NULL DEFAULT '';`,

	// 4: servidores administrados. `meta` guarda lo que solo usa la interfaz (red del proxy, cómo se creó).
	`CREATE TABLE servers (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
		kind       TEXT NOT NULL CHECK (kind IN ('server','proxy')),
		software   TEXT NOT NULL,
		version    TEXT NOT NULL,
		build      TEXT NOT NULL DEFAULT '',
		dir        TEXT NOT NULL UNIQUE,
		jar        TEXT NOT NULL DEFAULT '',
		java       INTEGER NOT NULL DEFAULT 0,
		ram_mb     INTEGER NOT NULL,
		port       INTEGER NOT NULL,
		flags      TEXT NOT NULL DEFAULT '[]',
		autostart  INTEGER NOT NULL DEFAULT 1,
		control    TEXT NOT NULL DEFAULT 'manage' CHECK (control IN ('manage','observe')),
		status     TEXT NOT NULL DEFAULT 'ready' CHECK (status IN ('installing','ready','failed')),
		error      TEXT NOT NULL DEFAULT '',
		origin     TEXT NOT NULL CHECK (origin IN ('created','connected')),
		meta       TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL,
		created_by TEXT NOT NULL DEFAULT ''
	);`,
	// 5-7: avisos de cada servidor y quién los leyó. Se guardan para que no se pierdan al recargar.
	`CREATE TABLE notifications (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		server_id TEXT NOT NULL,
		at        INTEGER NOT NULL,
		kind      TEXT NOT NULL,
		title     TEXT NOT NULL,
		body      TEXT NOT NULL DEFAULT '',
		to_path   TEXT NOT NULL DEFAULT '',
		dkey      TEXT NOT NULL DEFAULT ''
	);`,
	`CREATE INDEX notifications_server ON notifications (server_id, id);`,
	`CREATE TABLE notif_reads (
		user_id  TEXT NOT NULL,
		notif_id INTEGER NOT NULL,
		PRIMARY KEY (user_id, notif_id)
	);`,
	// 8-9: máquinas con agente y los códigos para vincularlas (solo se guarda el hash del código).
	`CREATE TABLE nodes (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		pubkey     TEXT NOT NULL UNIQUE,
		info       TEXT NOT NULL DEFAULT '{}',
		servers    TEXT NOT NULL DEFAULT '[]',
		created_at INTEGER NOT NULL,
		created_by TEXT NOT NULL DEFAULT '',
		last_seen  INTEGER NOT NULL DEFAULT 0
	);`,
	`CREATE TABLE node_tokens (
		hash       TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		expires_at INTEGER NOT NULL,
		created_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);`,
}

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_version (v INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(v), 0) FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migración %d: %w", i+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version (v) VALUES (?)`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func Now() int64 { return time.Now().UnixMilli() }

// Audit deja constancia de una acción. Si falla no detiene la operación: el registro es secundario.
func (s *Store) Audit(actor, action, target, detail string) {
	s.DB.Exec(`INSERT INTO audit (at, actor, action, target, detail) VALUES (?,?,?,?,?)`, Now(), actor, action, target, detail)
}
