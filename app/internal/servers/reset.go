package servers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// FactoryReset quita todos los servidores de este panel (apaga y borra sus servicios) y borra lo que el panel
// guarda de ellos: workflows, respaldos, historial de configuración, avisos, cachés y ajustes del panel.
// Las carpetas de los servidores solo se borran con wipe, y nunca las que están fuera de la carpeta de servidores.
func (m *Manager) FactoryReset(ctx context.Context, wipe bool, by string) error {
	list, err := m.Reg.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range list {
		files := wipe && m.inServersDir(s.Dir) && filepath.Clean(s.Dir) != filepath.Clean(m.Cfg.ServersDir)
		m.mu.Lock()
		delete(m.busy, s.ID)
		m.mu.Unlock()
		if err := m.Remove(ctx, s.ID, files, by); err != nil {
			errs = append(errs, errors.New(s.Name+": "+err.Error()))
		}
	}
	for _, d := range []string{"backups", "workflows", "history", "cache"} {
		os.RemoveAll(filepath.Join(m.Cfg.DataDir, d))
	}
	db := m.Reg.st.DB
	for _, q := range []string{`DELETE FROM notif_reads`, `DELETE FROM notifications`, `DELETE FROM settings`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			errs = append(errs, err)
		}
	}
	m.Audit(by, "panel.factory_reset", "panel", map[bool]string{true: "con carpetas", false: "carpetas conservadas"}[wipe])
	return errors.Join(errs...)
}
