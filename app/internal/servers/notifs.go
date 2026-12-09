package servers

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

// Avisos de cada servidor. Se guardan en la base para que sigan ahí al recargar o al entrar desde otro
// navegador; cada cuenta marca los suyos como leídos. Los cambios de estado (en línea, caído) los anota el
// propio panel, aunque nadie tenga la página abierta.

type Notif struct {
	ID    int64  `json:"id"`
	At    int64  `json:"at"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	To    string `json:"to,omitempty"`
	Read  bool   `json:"read"`
}

const (
	notifKeep   = 200
	notifMaxAge = 30 * 24 * time.Hour
	notifDedupe = 24 * time.Hour
)

var notifKinds = map[string]bool{"error": true, "warn": true, "ok": true, "info": true}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// Notify anota un aviso. Con key, no se repite si ya hay uno igual en las últimas 24 h.
func (m *Manager) Notify(ctx context.Context, serverID, kind, title, body, to, key string) error {
	if !notifKinds[kind] {
		return bad("kind", "Tipo de aviso no válido.")
	}
	title, body, key = clip(title, 120), clip(body, 400), clip(key, 120)
	if title == "" {
		return bad("title", "Falta el título.")
	}
	// Solo rutas del propio panel.
	if to != "" && (!strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.ContainsAny(to, "\\:") || len(to) > 200) {
		to = ""
	}
	db := m.Reg.st.DB
	now := time.Now()
	if key != "" {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE server_id = ? AND dkey = ? AND at > ?`, serverID, key, now.Add(-notifDedupe).UnixMilli()).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO notifications (server_id, at, kind, title, body, to_path, dkey) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		serverID, now.UnixMilli(), kind, title, body, to, key); err != nil {
		return err
	}
	// Se queda con los últimos notifKeep de cada servidor y nada de más de 30 días.
	db.ExecContext(ctx, `DELETE FROM notifications WHERE server_id = ? AND (at < ? OR id <= (SELECT id FROM notifications WHERE server_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?))`,
		serverID, now.Add(-notifMaxAge).UnixMilli(), serverID, notifKeep)
	db.ExecContext(ctx, `DELETE FROM notif_reads WHERE notif_id NOT IN (SELECT id FROM notifications)`)
	return nil
}

// Notifs devuelve los últimos avisos del servidor, con lo que esta cuenta ya leyó.
func (m *Manager) Notifs(ctx context.Context, serverID, userID string) ([]Notif, error) {
	rows, err := m.Reg.st.DB.QueryContext(ctx, `SELECT n.id, n.at, n.kind, n.title, n.body, n.to_path, r.notif_id IS NOT NULL
		FROM notifications n LEFT JOIN notif_reads r ON r.notif_id = n.id AND r.user_id = ?
		WHERE n.server_id = ? ORDER BY n.id DESC LIMIT 50`, userID, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notif{}
	for rows.Next() {
		var n Notif
		if err := rows.Scan(&n.ID, &n.At, &n.Kind, &n.Title, &n.Body, &n.To, &n.Read); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkRead marca como leídos esos avisos del servidor; sin ids, todos.
func (m *Manager) MarkRead(ctx context.Context, serverID, userID string, ids []int64) error {
	db := m.Reg.st.DB
	if ids == nil {
		_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO notif_reads (user_id, notif_id) SELECT ?, id FROM notifications WHERE server_id = ?`, userID, serverID)
		return err
	}
	if len(ids) > 200 {
		ids = ids[:200]
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO notif_reads (user_id, notif_id) SELECT ?, id FROM notifications WHERE id = ? AND server_id = ?`, userID, id, serverID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// notifyLoop anota los cambios de estado de cada servidor: en línea, reinicio completado, caído.
func (m *Manager) notifyLoop(ctx context.Context) {
	type seen struct {
		state   string
		crashed bool
	}
	prev := map[string]seen{}
	tk := time.NewTicker(5 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		list, err := m.Reg.List(ctx)
		if err != nil {
			continue
		}
		alive := map[string]bool{}
		for _, s := range list {
			if s.Status != "ready" {
				continue
			}
			alive[s.ID] = true
			v, err := m.View(ctx, s.ID)
			if err != nil {
				continue
			}
			cur := seen{v.State, v.Crashed}
			p, had := prev[s.ID]
			prev[s.ID] = cur
			if !had || p.state == cur.state && p.crashed == cur.crashed {
				continue
			}
			what := "Servidor"
			if s.Kind == "proxy" {
				what = "Proxy"
			}
			switch {
			case cur.state == "online" && p.state != "online":
				title := what + " en línea"
				if p.state == "restarting" {
					title = "Reinicio completado"
				}
				m.Notify(ctx, s.ID, "ok", title, "", "/", "")
			case cur.crashed && !p.crashed:
				m.Notify(ctx, s.ID, "error", what+" caído", "Se detuvo por un error y no volvió a arrancar. Revisa la consola.", "/consola", "")
			}
		}
		for id := range prev {
			if !alive[id] {
				delete(prev, id)
			}
		}
	}
}

// forgetNotifs borra los avisos de un servidor que se quita del panel.
func (m *Manager) forgetNotifs(ctx context.Context, serverID string) {
	db := m.Reg.st.DB
	db.ExecContext(ctx, `DELETE FROM notifications WHERE server_id = ?`, serverID)
	db.ExecContext(ctx, `DELETE FROM notif_reads WHERE notif_id NOT IN (SELECT id FROM notifications)`)
}
