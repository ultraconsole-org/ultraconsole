// Package servers administra los servidores de Minecraft del panel: el registro en la base, sus servicios
// de systemd, el encendido y apagado, y los trabajos largos de crear o conectar uno.
package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"ultraconsole/internal/store"
)

// Server es una fila del registro.
type Server struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Software  string          `json:"software"`
	Version   string          `json:"version"`
	Build     string          `json:"build"`
	Dir       string          `json:"dir"`
	Jar       string          `json:"jar"`
	Java      int             `json:"java"`
	RAMMB     int             `json:"ramMB"`
	Port      int             `json:"port"`
	Flags     []string        `json:"flags"`
	Autostart bool            `json:"autostart"`
	Control   string          `json:"control"`
	Status    string          `json:"status"`
	Error     string          `json:"error,omitempty"`
	Origin    string          `json:"origin"`
	Meta      json.RawMessage `json:"meta"`
	CreatedAt int64           `json:"createdAt"`
	CreatedBy string          `json:"-"`
}

var ErrNotFound = errors.New("no existe ese servidor")

const cols = `id, name, kind, software, version, build, dir, jar, java, ram_mb, port, flags, autostart, control, status, error, origin, meta, created_at, created_by`

type scanner interface{ Scan(...any) error }

func scan(r scanner) (*Server, error) {
	var s Server
	var flags, meta string
	var auto int
	if err := r.Scan(&s.ID, &s.Name, &s.Kind, &s.Software, &s.Version, &s.Build, &s.Dir, &s.Jar, &s.Java, &s.RAMMB, &s.Port, &flags, &auto, &s.Control, &s.Status, &s.Error, &s.Origin, &meta, &s.CreatedAt, &s.CreatedBy); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(flags), &s.Flags)
	s.Autostart = auto == 1
	s.Meta = json.RawMessage(meta)
	if len(s.Meta) == 0 {
		s.Meta = json.RawMessage("{}")
	}
	return &s, nil
}

type Registry struct{ st *store.Store }

func (r *Registry) List(ctx context.Context) ([]*Server, error) {
	rows, err := r.st.DB.QueryContext(ctx, `SELECT `+cols+` FROM servers ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Server
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Registry) Get(ctx context.Context, id string) (*Server, error) {
	s, err := scan(r.st.DB.QueryRowContext(ctx, `SELECT `+cols+` FROM servers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

func (r *Registry) Insert(ctx context.Context, s *Server) error {
	flags, _ := json.Marshal(s.Flags)
	if len(s.Meta) == 0 {
		s.Meta = json.RawMessage("{}")
	}
	if s.CreatedAt == 0 {
		s.CreatedAt = store.Now()
	}
	_, err := r.st.DB.ExecContext(ctx, `INSERT INTO servers (`+cols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, s.Name, s.Kind, s.Software, s.Version, s.Build, s.Dir, s.Jar, s.Java, s.RAMMB, s.Port, string(flags), b2i(s.Autostart), s.Control, s.Status, s.Error, s.Origin, string(s.Meta), s.CreatedAt, s.CreatedBy)
	return err
}

// Save escribe todos los campos de s.
func (r *Registry) Save(ctx context.Context, s *Server) error {
	flags, _ := json.Marshal(s.Flags)
	_, err := r.st.DB.ExecContext(ctx, `UPDATE servers SET name=?, kind=?, software=?, version=?, build=?, dir=?, jar=?, java=?, ram_mb=?, port=?, flags=?, autostart=?, control=?, status=?, error=?, meta=? WHERE id=?`,
		s.Name, s.Kind, s.Software, s.Version, s.Build, s.Dir, s.Jar, s.Java, s.RAMMB, s.Port, string(flags), b2i(s.Autostart), s.Control, s.Status, s.Error, string(s.Meta), s.ID)
	return err
}

func (r *Registry) Delete(ctx context.Context, id string) error {
	_, err := r.st.DB.ExecContext(ctx, `DELETE FROM servers WHERE id = ?`, id)
	return err
}

// MergeMeta mezcla claves en meta sin perder las demás.
func MergeMeta(meta json.RawMessage, patch map[string]any) json.RawMessage {
	m := map[string]any{}
	json.Unmarshal(meta, &m)
	for k, v := range patch {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	b, _ := json.Marshal(m)
	return b
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Slug es el identificador de un servidor (y de su carpeta) a partir del nombre.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = "servidor"
	}
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	return s
}

// Setting lee un ajuste general del panel.
func (r *Registry) Setting(ctx context.Context, key string) (string, bool) {
	var v string
	if err := r.st.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return "", false
	}
	return v, true
}

func (r *Registry) SetSetting(ctx context.Context, key, value string) error {
	_, err := r.st.DB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
