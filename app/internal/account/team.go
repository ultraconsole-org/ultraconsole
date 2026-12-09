package account

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"ultraconsole/internal/auth"
	"ultraconsole/internal/store"
)

// Usuarios y roles. Toda regla se comprueba aquí, en el servidor: la interfaz solo esconde lo que no se puede.
// El panel no envía correos: invitar o restablecer genera un enlace de un solo uso que quien administra
// pasa a la persona. Se guarda solo el hash del token; el enlace se muestra una vez.

const (
	InviteTTL = 48 * time.Hour
	ResetTTL  = 2 * time.Hour
)

var (
	errLinkGone    = newErr(http.StatusNotFound, "link_gone", "Este enlace ya no sirve. Pide otro a un administrador del panel.")
	errLinkExpired = newErr(http.StatusGone, "link_expired", "Este enlace venció. Pide otro a un administrador del panel.")
	errRoleName    = newErr(http.StatusConflict, "role_name", "Ya hay un rol con ese nombre.")
	errRoleAbove   = newErr(http.StatusForbidden, "forbidden", "Ese rol tiene permisos o servidores que tú no tienes.")
	errRoleHolders = newErr(http.StatusForbidden, "forbidden", "Ese rol lo tiene alguien con tantos permisos como tú o más: solo el propietario puede cambiarlo.")
	errNoManage    = newErr(http.StatusForbidden, "forbidden", "No puedes administrar a esta cuenta: tiene tantos permisos como tú o más.")
)

/* ---------- Vistas ---------- */

type RoleView struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Perms     []string `json:"perms"`
	Servers   any      `json:"servers"` // "all" o lista de ids
	Owner     bool     `json:"owner,omitempty"`
	CreatedAt int64    `json:"createdAt"`
	// Grantable: quien pregunta puede darlo. Editable: además puede cambiarlo o borrarlo.
	Grantable bool `json:"grantable"`
	Editable  bool `json:"editable"`
}

type GrantView struct {
	RoleID string `json:"roleId"`
	Until  *int64 `json:"until"`
	By     string `json:"by"`
	At     int64  `json:"at"`
}

type LinkState struct {
	Expires int64 `json:"expires"`
	SentAt  int64 `json:"sentAt"`
}

type MemberView struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Email      string      `json:"email"`
	Grants     []GrantView `json:"grants"`
	Status     Status      `json:"status"`
	Twofa      bool        `json:"twofa"`
	LastSeen   *int64      `json:"lastSeen"`
	Invite     *LinkState  `json:"invite,omitempty"`
	Reset      *LinkState  `json:"reset,omitempty"`
	Owner      bool        `json:"owner,omitempty"`
	CreatedAt  int64       `json:"createdAt"`
	Manageable bool        `json:"manageable"`
}

type TeamView struct {
	Roles   []RoleView   `json:"roles"`
	Members []MemberView `json:"members"`
}

func roleView(r *Role) RoleView {
	v := RoleView{ID: r.ID, Name: r.Name, Perms: r.Perms, Owner: r.Owner, CreatedAt: r.CreatedAt}
	if v.Perms == nil {
		v.Perms = []string{}
	}
	if r.AllServers {
		v.Servers = "all"
	} else if r.Servers == nil {
		v.Servers = []string{}
	} else {
		v.Servers = r.Servers
	}
	return v
}

/* ---------- Quién administra ---------- */

// manager devuelve el acceso de quien pide, si puede administrar usuarios.
func (s *Service) manager(ctx context.Context, id *Identity) (*Access, error) {
	a, err := s.Access(ctx, id.User)
	if err != nil {
		return nil, err
	}
	if !a.Has(PermUsersManage) {
		return nil, ErrForbidden
	}
	return a, nil
}

// target carga la cuenta sobre la que se actúa y comprueba que quien pide la puede administrar.
func (s *Service) target(ctx context.Context, id *Identity, aa *Access, userID string) (*User, error) {
	u, err := s.users.ByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, ErrNotFound
	}
	ta, err := s.Access(ctx, u)
	if err != nil {
		return nil, err
	}
	if !canManage(id.User, aa, u, ta) {
		return nil, errNoManage
	}
	return u, nil
}

// holdersOK: un rol que tienen otros solo lo cambia quien puede administrar a todos ellos.
func (s *Service) holdersOK(ctx context.Context, id *Identity, aa *Access, roleID string) (bool, error) {
	if id.User.Owner {
		return true, nil
	}
	rows, err := s.users.db.QueryContext(ctx, `SELECT user_id FROM grants WHERE role_id = ? AND user_id <> ?`, roleID, id.User.ID)
	if err != nil {
		return false, err
	}
	var ids []string
	for rows.Next() {
		var x string
		rows.Scan(&x)
		ids = append(ids, x)
	}
	rows.Close()
	for _, uid := range ids {
		u, err := s.users.ByID(ctx, uid)
		if err != nil {
			return false, err
		}
		if u == nil {
			continue
		}
		ta, err := s.Access(ctx, u)
		if err != nil {
			return false, err
		}
		if !canManage(id.User, aa, u, ta) {
			return false, nil
		}
	}
	return true, nil
}

/* ---------- Leer ---------- */

func (s *Service) Team(ctx context.Context, id *Identity) (*TeamView, error) {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return nil, err
	}
	roles, err := s.roles(ctx)
	if err != nil {
		return nil, err
	}
	db := s.users.db
	now := store.Now()

	grants := map[string][]GrantView{}
	rows, err := db.QueryContext(ctx, `SELECT user_id, role_id, until, by, at FROM grants ORDER BY at`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var uid string
		var g GrantView
		var until sql.NullInt64
		if err := rows.Scan(&uid, &g.RoleID, &until, &g.By, &g.At); err != nil {
			rows.Close()
			return nil, err
		}
		if until.Valid {
			g.Until = &until.Int64
		}
		grants[uid] = append(grants[uid], g)
	}
	rows.Close()

	links := map[string]map[string]*LinkState{}
	rows, err = db.QueryContext(ctx, `SELECT user_id, kind, expires_at, created_at FROM links ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var uid, kind string
		var l LinkState
		if err := rows.Scan(&uid, &kind, &l.Expires, &l.SentAt); err != nil {
			rows.Close()
			return nil, err
		}
		if links[uid] == nil {
			links[uid] = map[string]*LinkState{}
		}
		links[uid][kind] = &l
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, `SELECT `+userCols+`, last_seen, created_at FROM users ORDER BY owner DESC, created_at`)
	if err != nil {
		return nil, err
	}
	type row struct {
		u        *User
		lastSeen sql.NullInt64
		created  int64
	}
	var users []row
	for rows.Next() {
		var u User
		var x row
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.PasswordAt, &u.Status, &u.Owner,
			&u.TOTPSecret, &u.TOTPSince, &u.TOTPLastStep, &u.TOTPPending, &u.TOTPPendingAt, &x.lastSeen, &x.created); err != nil {
			rows.Close()
			return nil, err
		}
		x.u = &u
		users = append(users, x)
	}
	rows.Close()

	byID := map[string]*Role{}
	for _, r := range roles {
		byID[r.ID] = r
	}
	out := &TeamView{Roles: []RoleView{}, Members: []MemberView{}}
	for _, x := range users {
		u := x.u
		ta := newAccess()
		if u.Owner {
			ta.Owner = true
		}
		for _, g := range grants[u.ID] {
			if r := byID[g.RoleID]; r != nil && !r.Owner && (g.Until == nil || *g.Until > now) {
				ta.add(r)
			}
		}
		m := MemberView{
			ID: u.ID, Name: u.Name, Email: u.Email, Grants: grants[u.ID], Status: u.Status, Twofa: u.HasTwofa(),
			Owner: u.Owner, CreatedAt: x.created, Manageable: canManage(id.User, aa, u, ta),
		}
		if m.Grants == nil {
			m.Grants = []GrantView{}
		}
		if x.lastSeen.Valid {
			m.LastSeen = &x.lastSeen.Int64
		}
		if l := links[u.ID]; l != nil {
			m.Invite, m.Reset = l["invite"], l["reset"]
		}
		out.Members = append(out.Members, m)
	}
	for _, r := range roles {
		v := roleView(r)
		v.Grantable = canGrant(aa, r)
		if v.Grantable {
			ok, err := s.holdersOK(ctx, id, aa, r.ID)
			if err != nil {
				return nil, err
			}
			v.Editable = ok
		}
		out.Roles = append(out.Roles, v)
	}
	return out, nil
}

/* ---------- Roles ---------- */

type RoleInput struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Perms   []string        `json:"perms"`
	Servers json.RawMessage `json:"servers"`
}

// SaveRole crea (sin ID) o cambia un rol. known dice si un servidor existe.
func (s *Service) SaveRole(ctx context.Context, id *Identity, in RoleInput, known func(string) bool) (*RoleView, error) {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return nil, err
	}
	name := strings.Join(strings.Fields(in.Name), " ")
	if name == "" || len([]rune(name)) > 40 {
		return nil, invalid("Ponle un nombre de hasta 40 caracteres.")
	}
	// Permisos: solo los del catálogo; una acción incluye el "ver" de su página.
	set := map[string]bool{}
	pages := false
	for _, p := range in.Perms {
		if globalPerms[p] {
			set[p] = true
			continue
		}
		v, ok := pagePerms[p]
		if !ok {
			return nil, invalid("Hay un permiso que no existe: " + p + ".")
		}
		set[p], set[v] = true, true
		pages = true
	}
	if len(set) == 0 {
		return nil, invalid("Elige al menos una página o un permiso.")
	}
	perms := keys(set)
	r := &Role{ID: in.ID, Name: name, Perms: perms}
	all, ids := parseScope(in.Servers)
	if all || !pages {
		r.AllServers = true
	} else {
		seen := map[string]bool{}
		for _, sid := range ids {
			if seen[sid] {
				continue
			}
			if !known(sid) {
				return nil, invalid("Uno de los servidores elegidos ya no existe.")
			}
			seen[sid] = true
			r.Servers = append(r.Servers, sid)
		}
		if len(r.Servers) == 0 {
			return nil, invalid("Elige al menos un servidor.")
		}
	}
	if !canGrant(aa, r) {
		return nil, errRoleAbove
	}
	var prev *Role
	if in.ID != "" {
		if prev, err = s.role(ctx, in.ID); err != nil {
			return nil, err
		}
		if prev == nil {
			return nil, ErrNotFound
		}
		if prev.Owner {
			return nil, invalid("El rol de propietario no se edita.")
		}
		if !canGrant(aa, prev) {
			return nil, errRoleAbove
		}
		if ok, err := s.holdersOK(ctx, id, aa, prev.ID); err != nil {
			return nil, err
		} else if !ok {
			return nil, errRoleHolders
		}
	}
	var n int
	if err := s.users.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM roles WHERE lower(name) = ? AND id <> ?`, normName(name), in.ID).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, errRoleName
	}
	pj, _ := json.Marshal(perms)
	var sj []byte
	if r.AllServers {
		sj = []byte(`"all"`)
	} else {
		sj, _ = json.Marshal(r.Servers)
	}
	if prev == nil {
		r.ID, r.CreatedAt = auth.NewID(), store.Now()
		if _, err := s.users.db.ExecContext(ctx, `INSERT INTO roles (id, name, perms, servers, owner, created_at) VALUES (?,?,?,?,0,?)`, r.ID, name, string(pj), string(sj), r.CreatedAt); err != nil {
			return nil, err
		}
		s.audit(id.User.Email, "role.create", name, strings.Join(perms, ","))
	} else {
		r.CreatedAt = prev.CreatedAt
		if _, err := s.users.db.ExecContext(ctx, `UPDATE roles SET name = ?, perms = ?, servers = ? WHERE id = ? AND owner = 0`, name, string(pj), string(sj), r.ID); err != nil {
			return nil, err
		}
		s.audit(id.User.Email, "role.update", name, strings.Join(perms, ","))
	}
	v := roleView(r)
	v.Grantable, v.Editable = true, true
	return &v, nil
}

// DeleteRole borra el rol: quien lo tenía lo pierde.
func (s *Service) DeleteRole(ctx context.Context, id *Identity, roleID string) error {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return err
	}
	r, err := s.role(ctx, roleID)
	if err != nil {
		return err
	}
	if r == nil {
		return ErrNotFound
	}
	if r.Owner {
		return invalid("El rol de propietario no se borra.")
	}
	if !canGrant(aa, r) {
		return errRoleAbove
	}
	if ok, err := s.holdersOK(ctx, id, aa, r.ID); err != nil {
		return err
	} else if !ok {
		return errRoleHolders
	}
	if _, err := s.users.db.ExecContext(ctx, `DELETE FROM roles WHERE id = ? AND owner = 0`, r.ID); err != nil {
		return err
	}
	s.audit(id.User.Email, "role.delete", r.Name, "")
	return nil
}

/* ---------- Enlaces ---------- */

// LinkOut es un enlace recién creado. El token solo existe en esta respuesta.
type LinkOut struct {
	UserID  string `json:"id"`
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}

func newLink(ctx context.Context, tx *sql.Tx, userID, kind string, ttl time.Duration) (*LinkOut, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM links WHERE user_id = ? AND kind = ?`, userID, kind); err != nil {
		return nil, err
	}
	tok := auth.Token()
	now := time.Now()
	out := &LinkOut{UserID: userID, Token: tok, Expires: now.Add(ttl).UnixMilli()}
	_, err := tx.ExecContext(ctx, `INSERT INTO links (token_hash, user_id, kind, expires_at, created_at) VALUES (?,?,?,?,?)`,
		auth.HashToken(tok), userID, kind, out.Expires, now.UnixMilli())
	return out, err
}

func checkUntil(until *int64) error {
	if until != nil && *until <= store.Now() {
		return invalid("Elige una fecha futura.")
	}
	return nil
}

// Invite crea la cuenta (sin contraseña) con un rol y devuelve el enlace para que la persona la elija.
func (s *Service) Invite(ctx context.Context, id *Identity, name, email, roleID string, until *int64) (*LinkOut, error) {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return nil, err
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > 80 {
		return nil, invalid("Escribe un nombre de hasta 80 caracteres.")
	}
	email, err = auth.NormalizeEmail(email)
	if err != nil {
		return nil, invalid("Ese email no es válido.")
	}
	if taken, err := s.users.EmailTaken(ctx, email, ""); err != nil {
		return nil, err
	} else if taken {
		return nil, ErrEmailTaken
	}
	r, err := s.role(ctx, roleID)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, invalid("Elige un rol.")
	}
	if !canGrant(aa, r) {
		return nil, errRoleAbove
	}
	if err := checkUntil(until); err != nil {
		return nil, err
	}
	var out *LinkOut
	err = s.users.tx(ctx, func(tx *sql.Tx) error {
		uid, now := auth.NewID(), store.Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO users (id, email, name, status, owner, created_at) VALUES (?,?,?, 'invited', 0, ?)`, uid, email, name, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO grants (user_id, role_id, until, by, at) VALUES (?,?,?,?,?)`, uid, r.ID, until, id.User.Name, now); err != nil {
			return err
		}
		out, err = newLink(ctx, tx, uid, "invite", InviteTTL)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.audit(id.User.Email, "user.invite", email, r.Name)
	return out, nil
}

// ResendInvite genera un enlace nuevo: el anterior deja de servir.
func (s *Service) ResendInvite(ctx context.Context, id *Identity, userID string) (*LinkOut, error) {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return nil, err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return nil, err
	}
	if u.Status != StatusInvited {
		return nil, invalid("Esta cuenta ya aceptó la invitación.")
	}
	var out *LinkOut
	err = s.users.tx(ctx, func(tx *sql.Tx) (err error) {
		out, err = newLink(ctx, tx, u.ID, "invite", InviteTTL)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.audit(id.User.Email, "user.invite_link", u.Email, "")
	return out, nil
}

// Proof es la confirmación de quien hace una acción delicada: el código de su app o su contraseña.
type Proof struct {
	Code     string `json:"code"`
	Password string `json:"password"`
}

// ResetLink cierra las sesiones de la cuenta, invalida su contraseña y devuelve un enlace para elegir otra.
func (s *Service) ResetLink(ctx context.Context, id *Identity, userID string, p Proof, c Client) (*LinkOut, error) {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return nil, err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return nil, err
	}
	if u.Status == StatusInvited {
		return nil, invalid("Aún no aceptó la invitación: genera un enlace de invitación nuevo.")
	}
	if err := s.StepUp(ctx, id, p.Code, p.Password, c); err != nil {
		return nil, err
	}
	var out *LinkOut
	err = s.users.tx(ctx, func(tx *sql.Tx) (err error) {
		if _, err = tx.ExecContext(ctx, `UPDATE users SET password_hash = NULL WHERE id = ?`, u.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, u.ID); err != nil {
			return err
		}
		out, err = newLink(ctx, tx, u.ID, "reset", ResetTTL)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.trusted.Forget(ctx, u.ID)
	s.audit(id.User.Email, "user.reset_password", u.Email, "")
	return out, nil
}

// ClearTwofa quita la verificación en dos pasos de otra cuenta (perdió el teléfono y los códigos).
func (s *Service) ClearTwofa(ctx context.Context, id *Identity, userID string, p Proof, c Client) error {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return err
	}
	if !u.HasTwofa() {
		return ErrTwofaOff
	}
	if err := s.StepUp(ctx, id, p.Code, p.Password, c); err != nil {
		return err
	}
	if err := s.users.DisableTOTP(ctx, u.ID); err != nil {
		return err
	}
	s.trusted.Forget(ctx, u.ID)
	s.audit(id.User.Email, "user.clear_2fa", u.Email, "")
	return nil
}

// SetSuspended suspende (cierra sus sesiones; conserva sus roles) o reactiva una cuenta.
func (s *Service) SetSuspended(ctx context.Context, id *Identity, userID string, on bool, p Proof, c Client) error {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return err
	}
	if u.Status == StatusInvited {
		return invalid("Aún no aceptó la invitación: cancélala si ya no debe entrar.")
	}
	if on == (u.Status == StatusSuspended) {
		return nil
	}
	if on {
		if err := s.StepUp(ctx, id, p.Code, p.Password, c); err != nil {
			return err
		}
	}
	next := StatusActive
	if on {
		next = StatusSuspended
	}
	if err := s.users.exec(ctx, `UPDATE users SET status = ? WHERE id = ?`, next, u.ID); err != nil {
		return err
	}
	if on {
		s.sessions.DeleteOthers(ctx, u.ID, "")
		s.trusted.Forget(ctx, u.ID)
		s.audit(id.User.Email, "user.suspend", u.Email, "")
	} else {
		s.audit(id.User.Email, "user.reactivate", u.Email, "")
	}
	return nil
}

// RemoveMember borra la cuenta (o cancela su invitación). Lo que hizo queda en el registro.
func (s *Service) RemoveMember(ctx context.Context, id *Identity, userID string, p Proof, c Client) error {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return err
	}
	if u.Status != StatusInvited {
		if err := s.StepUp(ctx, id, p.Code, p.Password, c); err != nil {
			return err
		}
	}
	if err := s.users.exec(ctx, `DELETE FROM users WHERE id = ? AND owner = 0`, u.ID); err != nil {
		return err
	}
	if u.Status == StatusInvited {
		s.audit(id.User.Email, "user.invite_cancel", u.Email, "")
	} else {
		s.audit(id.User.Email, "user.delete", u.Email, "")
	}
	return nil
}

// AddGrant da un rol (o cambia su duración). until nil es permanente.
func (s *Service) AddGrant(ctx context.Context, id *Identity, userID, roleID string, until *int64) error {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return err
	}
	r, err := s.role(ctx, roleID)
	if err != nil {
		return err
	}
	if r == nil {
		return ErrNotFound
	}
	if !canGrant(aa, r) {
		return errRoleAbove
	}
	if err := checkUntil(until); err != nil {
		return err
	}
	if err := s.users.exec(ctx, `INSERT INTO grants (user_id, role_id, until, by, at) VALUES (?,?,?,?,?)
		ON CONFLICT (user_id, role_id) DO UPDATE SET until = excluded.until, by = excluded.by, at = excluded.at`,
		u.ID, r.ID, until, id.User.Name, store.Now()); err != nil {
		return err
	}
	s.audit(id.User.Email, "user.grant", u.Email, r.Name)
	return nil
}

// RemoveGrant quita un rol. Vale también para un rol que uno no podría dar, si la cuenta es administrable.
func (s *Service) RemoveGrant(ctx context.Context, id *Identity, userID, roleID string) error {
	aa, err := s.manager(ctx, id)
	if err != nil {
		return err
	}
	u, err := s.target(ctx, id, aa, userID)
	if err != nil {
		return err
	}
	r, err := s.role(ctx, roleID)
	if err != nil {
		return err
	}
	if r != nil && r.Owner {
		return ErrForbidden
	}
	if err := s.users.exec(ctx, `DELETE FROM grants WHERE user_id = ? AND role_id = ?`, u.ID, roleID); err != nil {
		return err
	}
	name := roleID
	if r != nil {
		name = r.Name
	}
	s.audit(id.User.Email, "user.revoke", u.Email, name)
	return nil
}

/* ---------- Enlaces públicos ---------- */

// PublicLink es lo que ve quien abre un enlace, sin sesión.
type PublicLink struct {
	Kind    string   `json:"kind"`
	Email   string   `json:"email"`
	Name    string   `json:"name"`
	Expired bool     `json:"expired"`
	Roles   []string `json:"roles"`
	By      string   `json:"by"`
}

type linkRow struct {
	userID, kind string
	expires      int64
}

func (s *Service) findLink(ctx context.Context, token string, c Client) (*linkRow, *User, error) {
	key := "link:" + c.IP
	if err := s.limited(key, c.IP); err != nil {
		return nil, nil, err
	}
	var l linkRow
	err := s.users.db.QueryRowContext(ctx, `SELECT user_id, kind, expires_at FROM links WHERE token_hash = ?`, auth.HashToken(token)).Scan(&l.userID, &l.kind, &l.expires)
	if errors.Is(err, sql.ErrNoRows) || token == "" {
		s.failed(key, c.IP)
		return nil, nil, errLinkGone
	}
	if err != nil {
		return nil, nil, err
	}
	u, err := s.users.ByID(ctx, l.userID)
	if err != nil {
		return nil, nil, err
	}
	if u == nil || u.Owner {
		return nil, nil, errLinkGone
	}
	return &l, u, nil
}

func (s *Service) LinkInfo(ctx context.Context, token string, c Client) (*PublicLink, error) {
	l, u, err := s.findLink(ctx, token, c)
	if err != nil {
		return nil, err
	}
	out := &PublicLink{Kind: l.kind, Email: u.Email, Name: u.Name, Expired: l.expires <= store.Now(), Roles: []string{}}
	rows, err := s.users.db.QueryContext(ctx, `SELECT r.name, g.by FROM grants g JOIN roles r ON r.id = g.role_id
		WHERE g.user_id = ? AND (g.until IS NULL OR g.until > ?) ORDER BY g.at`, u.ID, store.Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n, by string
		rows.Scan(&n, &by)
		out.Roles = append(out.Roles, n)
		if out.By == "" {
			out.By = by
		}
	}
	return out, rows.Err()
}

// RedeemLink pone la contraseña elegida. El enlace (y cualquier otro de la cuenta) deja de servir y
// se cierran las sesiones que hubiera.
func (s *Service) RedeemLink(ctx context.Context, token, password string, c Client) (string, error) {
	l, u, err := s.findLink(ctx, token, c)
	if err != nil {
		return "", err
	}
	if l.expires <= store.Now() {
		return "", errLinkExpired
	}
	if err := auth.ValidatePassword(password, u.Email); err != nil {
		return "", invalid(capitalize(err.Error()) + ".")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	err = s.users.tx(ctx, func(tx *sql.Tx) error {
		// Se borra primero: si otra pestaña ya lo usó, no queda nada que borrar y no se sigue.
		res, err := tx.ExecContext(ctx, `DELETE FROM links WHERE token_hash = ?`, auth.HashToken(token))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errLinkGone
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM links WHERE user_id = ?`, u.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, password_at = ?,
			status = CASE WHEN status = 'invited' THEN 'active' ELSE status END WHERE id = ?`, hash, store.Now(), u.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, u.ID)
		return err
	})
	if err != nil {
		return "", err
	}
	s.trusted.Forget(ctx, u.ID)
	if l.kind == "invite" {
		s.audit(u.Email, "user.join", u.Email, "")
	} else {
		s.audit(u.Email, "user.password_reset_done", u.Email, "")
	}
	return u.Email, nil
}

// ShareServer: los roles que tenían acceso a `from` también lo tienen a `to` (un servidor que se migró a otra
// máquina con otro id). Los roles con "todos" no cambian.
func (s *Service) ShareServer(ctx context.Context, from, to string) error {
	if from == to {
		return nil
	}
	rows, err := s.users.db.QueryContext(ctx, `SELECT id, servers FROM roles WHERE owner = 0`)
	if err != nil {
		return err
	}
	type upd struct{ id, servers string }
	var ups []upd
	for rows.Next() {
		var id, raw string
		if rows.Scan(&id, &raw) != nil {
			continue
		}
		var list []string
		if json.Unmarshal([]byte(raw), &list) != nil || !slices.Contains(list, from) || slices.Contains(list, to) {
			continue
		}
		b, _ := json.Marshal(append(list, to))
		ups = append(ups, upd{id, string(b)})
	}
	rows.Close()
	for _, u := range ups {
		if _, err := s.users.db.ExecContext(ctx, `UPDATE roles SET servers = ? WHERE id = ? AND owner = 0`, u.servers, u.id); err != nil {
			return err
		}
	}
	return nil
}
