package helper

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ultraconsole/internal/config"
	"ultraconsole/internal/install"
	"ultraconsole/internal/updater"
)

const upgradeUnit = "ultraconsole-upgrade"

// upgrade lanza la instalación (o la vuelta atrás) en una unidad aparte de systemd, para que siga aunque el
// panel y este ayudante se reinicien. Lo que el panel dejó preparado se vuelve a verificar allí, como root.
func (s *Server) upgrade(ctx context.Context, r Request) (any, error) {
	if !install.Installed() {
		return nil, userErr("Las actualizaciones desde el panel solo están en la máquina del panel.")
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		return nil, err
	}
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", upgradeUnit).Run() == nil {
		return nil, userErr("Ya hay una actualización en curso.")
	}
	var arg string
	switch r.Op {
	case "upgrade":
		// Solo carpetas dentro de <data_dir>/updates/staged, sin enlaces.
		base := updater.StagedDir(cfg.DataDir)
		p := filepath.Clean(r.Path)
		real, err := filepath.EvalSymlinks(p)
		if err != nil || real != p || filepath.Dir(p) != base {
			return nil, userErr("Carpeta de actualización no válida.")
		}
		if st, err := os.Lstat(p); err != nil || !st.IsDir() {
			return nil, userErr("Carpeta de actualización no válida.")
		}
		if _, _, err := updater.VerifyStaged(p); err != nil {
			return nil, userErr("%s", err.Error())
		}
		arg = p
	case "rollback":
		if _, err := updater.BackupInfo(cfg.DataDir, r.Path); err != nil {
			return nil, userErr("%s", err.Error())
		}
		arg = r.Path
	}
	by := strings.Map(func(c rune) rune {
		if c < 32 || c == 127 {
			return -1
		}
		return c
	}, r.By)
	exec.Command("systemctl", "reset-failed", upgradeUnit).Run()
	cmd := exec.CommandContext(ctx, "systemd-run", "--unit="+upgradeUnit, "--collect", "--quiet",
		"--property=TimeoutStartSec=15min", "--description=Actualización de UltraConsole",
		config.BinPath, "upgrade-"+map[string]string{"upgrade": "apply", "rollback": "rollback"}[r.Op], "--arg", arg, "--by", by)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, userErr("No se pudo lanzar la actualización: %s", strings.TrimSpace(string(out)))
	}
	time.Sleep(300 * time.Millisecond)
	return map[string]bool{"ok": true}, nil
}
