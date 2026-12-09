package account

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"ultraconsole/internal/store"
)

// Permisos. Cada página de un servidor tiene "pagina.view" (entrar) y sus acciones ("pagina.accion").
// Los permisos globales no dependen de un servidor. El propietario no necesita permisos: puede todo.
// Este catálogo es el mismo que muestra la interfaz (team.ts): si cambia uno, cambia el otro.

var catalog = []struct {
	page    string
	actions []string
}{
	{"resumen", []string{"power"}},
	{"consola", []string{"cmd"}},
	{"jugadores", []string{"mod", "admin"}},
	{"red", []string{"edit"}},
	{"mundos", []string{"edit"}},
	{"plugins", []string{"edit"}},
	{"archivos", []string{"edit", "delete"}},
	{"respaldos", []string{"create", "restore"}},
	{"datapacks", []string{"edit"}},
	{"salud", []string{"edit"}},
	{"tareas", []string{"run", "edit"}},
	{"registros", nil},
	{"ajustes", []string{"edit", "clone", "archive", "migrate", "remove"}},
}

// Permisos globales.
const (
	PermServersCreate = "servers.create"
	PermServersRemove = "servers.remove"
	PermUsersManage   = "users.manage"
)

var globalPerms = map[string]bool{PermServersCreate: true, PermServersRemove: true, PermUsersManage: true}

// pagePerms: cada permiso de página y el "ver" de su página.
var pagePerms = func() map[string]string {
	out := map[string]string{}
	for _, p := range catalog {
		v := p.page + ".view"
		out[v] = v
		for _, a := range p.actions {
			out[p.page+"."+a] = v
		}
	}
	return out
}()

// AllPerms es el catálogo completo, en orden.
func AllPerms() []string {
	var out []string
	for _, p := range catalog {
		out = append(out, p.page+".view")
		for _, a := range p.actions {
			out = append(out, p.page+"."+a)
		}
	}
	return append(out, PermServersCreate, PermServersRemove, PermUsersManage)
}

var ErrForbidden = newErr(http.StatusForbidden, "forbidden", "No tienes permiso para esto.")

// Access es lo que una cuenta puede hacer ahora, sumando sus roles vigentes.
type Access struct {
	Owner  bool
	Global map[string]bool
	// All son permisos de página en todos los servidores, también los que se agreguen después.
	All map[string]bool
	// By son permisos de página en servidores concretos.
	By map[string]map[string]bool
}

func newAccess() *Access {
	return &Access{Global: map[string]bool{}, All: map[string]bool{}, By: map[string]map[string]bool{}}
}

// Can dice si puede hacer perm en el servidor.
func (a *Access) Can(server, perm string) bool {
	if a.Owner {
		return true
	}
	return a.All[perm] || a.By[server][perm]
}

// Has dice si tiene un permiso global.
func (a *Access) Has(perm string) bool { return a.Owner || a.Global[perm] }

// AnyOn dice si ve algo del servidor.
func (a *Access) AnyOn(server string) bool {
	return a.Owner || len(a.All) > 0 || len(a.By[server]) > 0
}

// Anywhere dice si puede hacer perm en algún servidor.
func (a *Access) Anywhere(perm string) bool {
	if a.Owner || a.All[perm] {
		return true
	}
	for _, ps := range a.By {
		if ps[perm] {
			return true
		}
	}
	return false
}

// Covers dice si a puede hacer todo lo que puede b (en los mismos servidores o más).
func (a *Access) Covers(b *Access) bool {
	if a.Owner {
		return true
	}
	if b.Owner {
		return false
	}
	for p := range b.Global {
		if !a.Global[p] {
			return false
		}
	}
	for p := range b.All {
		if !a.All[p] {
			return false
		}
	}
	for s, ps := range b.By {
		for p := range ps {
			if !a.Can(s, p) {
				return false
			}
		}
	}
	return true
}

func (a *Access) add(r *Role) {
	for _, p := range r.Perms {
		switch {
		case globalPerms[p]:
			a.Global[p] = true
		case r.AllServers:
			a.All[p] = true
		default:
			for _, s := range r.Servers {
				if a.By[s] == nil {
					a.By[s] = map[string]bool{}
				}
				a.By[s][p] = true
			}
		}
	}
}

func accessOf(roles ...*Role) *Access {
	a := newAccess()
	for _, r := range roles {
		if r.Owner {
			a.Owner = true
		}
		a.add(r)
	}
	return a
}

// AccessView es Access para la interfaz.
type AccessView struct {
	Owner   bool                `json:"owner"`
	Global  []string            `json:"global"`
	All     []string            `json:"all"`
	Servers map[string][]string `json:"servers"`
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (a *Access) View() *AccessView {
	v := &AccessView{Owner: a.Owner, Global: keys(a.Global), All: keys(a.All), Servers: map[string][]string{}}
	for s, ps := range a.By {
		v.Servers[s] = keys(ps)
	}
	return v
}

/* ---------- Roles ---------- */

// Role es un rol tal como está en la base.
type Role struct {
	ID         string
	Name       string
	Perms      []string
	AllServers bool
	Servers    []string
	Owner      bool
	CreatedAt  int64
}

func scanRole(row interface{ Scan(...any) error }) (*Role, error) {
	var r Role
	var perms, srv string
	if err := row.Scan(&r.ID, &r.Name, &perms, &srv, &r.Owner, &r.CreatedAt); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(perms), &r.Perms)
	r.AllServers, r.Servers = parseScope([]byte(srv))
	if r.Owner {
		r.Perms, r.AllServers = AllPerms(), true
	}
	return &r, nil
}

// parseScope lee "all" o una lista de ids.
func parseScope(b []byte) (all bool, ids []string) {
	var s string
	if json.Unmarshal(b, &s) == nil {
		return s == "all", nil
	}
	json.Unmarshal(b, &ids)
	return false, ids
}

const roleCols = `id, name, perms, servers, owner, created_at`

func (s *Service) roles(ctx context.Context) ([]*Role, error) {
	rows, err := s.users.db.QueryContext(ctx, `SELECT `+roleCols+` FROM roles ORDER BY owner DESC, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Role
	for rows.Next() {
		r, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) role(ctx context.Context, id string) (*Role, error) {
	r, err := scanRole(s.users.db.QueryRowContext(ctx, `SELECT `+roleCols+` FROM roles WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

// liveRoles son los roles vigentes de una cuenta.
func (s *Service) liveRoles(ctx context.Context, userID string) ([]*Role, error) {
	rows, err := s.users.db.QueryContext(ctx, `SELECT r.id, r.name, r.perms, r.servers, r.owner, r.created_at
		FROM grants g JOIN roles r ON r.id = g.role_id WHERE g.user_id = ? AND (g.until IS NULL OR g.until > ?)`, userID, store.Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Role
	for rows.Next() {
		r, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Access calcula lo que puede hacer la cuenta ahora. Se lee en cada petición: un rol que se quita o
// vence deja de valer al instante.
func (s *Service) Access(ctx context.Context, u *User) (*Access, error) {
	if u.Owner {
		return &Access{Owner: true, Global: map[string]bool{}, All: map[string]bool{}, By: map[string]map[string]bool{}}, nil
	}
	roles, err := s.liveRoles(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	a := newAccess()
	for _, r := range roles {
		if !r.Owner { // el rol de propietario solo vale para la cuenta propietaria
			a.add(r)
		}
	}
	return a, nil
}

// canManage: el propietario administra a todos; los demás necesitan users.manage y solo administran a
// quien puede estrictamente menos que ellos. Nadie se administra a sí mismo ni al propietario.
func canManage(actor *User, aa *Access, target *User, ta *Access) bool {
	if target.Owner || target.ID == actor.ID {
		return false
	}
	if actor.Owner {
		return true
	}
	if !aa.Has(PermUsersManage) {
		return false
	}
	return aa.Covers(ta) && !ta.Covers(aa)
}

// canGrant: solo se da (o se edita) un rol cuyos permisos y servidores tenga uno mismo.
func canGrant(aa *Access, r *Role) bool {
	if r.Owner {
		return false
	}
	return aa.Covers(accessOf(r))
}

func normName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// TwofaCount: cuentas activas y cuántas tienen 2FA.
func (s *Service) TwofaCount(ctx context.Context) (with, total int, err error) {
	err = s.users.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN totp_secret IS NOT NULL AND length(totp_secret) > 0 THEN 1 ELSE 0 END), 0) FROM users WHERE status = 'active'`).Scan(&total, &with)
	return
}
