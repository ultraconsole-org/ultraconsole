package updater

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"ultraconsole/internal/config"
)

// Esto corre como root, en una unidad propia de systemd (ultraconsole upgrade-apply): sigue aunque el panel
// y el ayudante se reinicien a mitad.

const keepBackups = 5

var backupID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9A-Za-z.+_-]{1,60}$`)

// ArchAsset es el nombre del archivo de esta arquitectura en el manifiesto.
func ArchAsset() string { return "linux-" + runtime.GOARCH }

// VerifyStaged comprueba, por su cuenta, lo que el panel dejó preparado: firma del manifiesto y SHA-256 de cada
// binario. Devuelve el manifiesto y los binarios verificados (clave del manifiesto → ruta).
func VerifyStaged(staged string) (*Manifest, map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(staged, "manifest.json"))
	if err != nil {
		return nil, nil, errors.New("falta el manifiesto")
	}
	sig, err := os.ReadFile(filepath.Join(staged, "manifest.json.sig"))
	if err != nil {
		return nil, nil, errors.New("falta la firma del manifiesto")
	}
	m, err := Verify(raw, string(sig))
	if err != nil {
		return nil, nil, err
	}
	bins := map[string]string{}
	for key, a := range m.Assets {
		p := filepath.Join(staged, a.Name)
		st, err := os.Lstat(p)
		if err != nil {
			continue // la otra arquitectura es opcional
		}
		if !st.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("%s no es un archivo normal", a.Name)
		}
		sum, n, err := FileSHA256(p)
		if err != nil {
			return nil, nil, err
		}
		if !strings.EqualFold(sum, a.SHA256) || n != a.Size {
			return nil, nil, fmt.Errorf("el SHA-256 de %s no coincide con el manifiesto firmado", a.Name)
		}
		bins[key] = p
	}
	if bins[ArchAsset()] == "" {
		return nil, nil, fmt.Errorf("falta el binario para %s", runtime.GOARCH)
	}
	return m, bins, nil
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}

// waitActive espera a que el panel quede encendido y siga así unos segundos.
func waitActive() error {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if exec.Command("systemctl", "is-active", "--quiet", config.Unit).Run() == nil {
			time.Sleep(8 * time.Second)
			if exec.Command("systemctl", "is-active", "--quiet", config.Unit).Run() == nil {
				return nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return errors.New("el panel no quedó encendido después de reiniciar")
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if mode == 0 {
		mode = st.Mode().Perm()
	}
	os.MkdirAll(filepath.Dir(dst), 0o700)
	tmp := dst + ".uc-tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		os.Chown(tmp, int(sys.Uid), int(sys.Gid))
	}
	os.Chmod(tmp, mode)
	return os.Rename(tmp, dst)
}

// copyFlat copia los archivos normales de una carpeta (sin subcarpetas).
func copyFlat(src, dst string) error {
	ents, err := os.ReadDir(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		if err := copyFile(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), 0); err != nil {
			return err
		}
	}
	return nil
}

var dbFiles = []string{"panel.db", "panel.db-wal", "panel.db-shm"}

// snapshot guarda binario, binarios de otras arquitecturas, configuración y base de datos. El panel tiene que
// estar detenido para que la base quede consistente.
func snapshot(dataDir string, info Info) (string, error) {
	id := time.Now().Format("20060102-150405") + "-" + strings.ReplaceAll(info.Version, "/", "") + "-b" + fmt.Sprint(info.Build)
	dir := filepath.Join(BackupsDir(dataDir), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	os.Chmod(BackupsDir(dataDir), 0o700)
	if err := copyFile(config.BinPath, filepath.Join(dir, "bin", "ultraconsole"), 0o755); err != nil {
		return "", fmt.Errorf("respaldo del binario: %w", err)
	}
	if err := copyFlat(config.ArchDir, filepath.Join(dir, "arch")); err != nil {
		return "", err
	}
	if err := copyFlat(config.Dir, filepath.Join(dir, "etc")); err != nil {
		return "", fmt.Errorf("respaldo de la configuración: %w", err)
	}
	for _, f := range dbFiles {
		p := filepath.Join(dataDir, f)
		if _, err := os.Stat(p); err == nil {
			if err := copyFile(p, filepath.Join(dir, "db", f), 0); err != nil {
				return "", fmt.Errorf("respaldo de la base de datos: %w", err)
			}
		}
	}
	if err := writeJSON(filepath.Join(dir, "info.json"), info, 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// restore deja binario, configuración y base de datos como estaban en el respaldo.
func restore(dataDir, id string) error {
	dir := filepath.Join(BackupsDir(dataDir), id)
	if err := copyFile(filepath.Join(dir, "bin", "ultraconsole"), config.BinPath, 0o755); err != nil {
		return fmt.Errorf("restaurar el binario: %w", err)
	}
	if err := copyFlat(filepath.Join(dir, "arch"), config.ArchDir); err != nil {
		return err
	}
	if err := copyFlat(filepath.Join(dir, "etc"), config.Dir); err != nil {
		return fmt.Errorf("restaurar la configuración: %w", err)
	}
	for _, f := range dbFiles {
		os.Remove(filepath.Join(dataDir, f))
	}
	return copyFlat(filepath.Join(dir, "db"), dataDir)
}

func pruneBackups(dataDir string) {
	ents, _ := os.ReadDir(BackupsDir(dataDir))
	var ids []string
	for _, e := range ents {
		if e.IsDir() && backupID.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	for len(ids) > keepBackups {
		os.RemoveAll(filepath.Join(BackupsDir(dataDir), ids[0]))
		ids = ids[1:]
	}
}

// BackupInfo lee la versión guardada en un respaldo.
func BackupInfo(dataDir, id string) (Info, error) {
	if !backupID.MatchString(id) {
		return Info{}, errors.New("respaldo no válido")
	}
	b, err := os.ReadFile(filepath.Join(BackupsDir(dataDir), id, "info.json"))
	if err != nil {
		return Info{}, errors.New("ese respaldo ya no existe")
	}
	var i Info
	if err := json.Unmarshal(b, &i); err != nil {
		return Info{}, errors.New("el respaldo está dañado")
	}
	if _, err := os.Stat(filepath.Join(BackupsDir(dataDir), id, "bin", "ultraconsole")); err != nil {
		return Info{}, errors.New("al respaldo le falta el binario")
	}
	return i, nil
}

// IncomingDir es donde verify-update deja lo verificado. Es de root: desde ahí se ejecuta el instalador nuevo.
func IncomingDir() string { return incomingDir() }

// PrepareInstall copia lo que el panel descargó en staged a la carpeta de root y lo verifica allí (firma del
// manifiesto y SHA-256 de cada binario). Lo corre el binario instalado, a pedido del usuario: no ejecuta nada.
func PrepareInstall(dataDir, staged string) (*Manifest, error) {
	base := StagedDir(dataDir)
	p := filepath.Clean(staged)
	if real, err := filepath.EvalSymlinks(p); err != nil || real != p || filepath.Dir(p) != base {
		return nil, fmt.Errorf("%s no es una carpeta de %s", staged, base)
	}
	os.MkdirAll(BackupsDir(dataDir), 0o700)
	os.Chmod(BackupsDir(dataDir), 0o700)
	os.RemoveAll(incomingDir())
	if err := os.MkdirAll(incomingDir(), 0o700); err != nil {
		return nil, err
	}
	if err := copyFlat(p, incomingDir()); err != nil {
		return nil, err
	}
	m, _, err := VerifyStaged(incomingDir())
	if err != nil {
		os.RemoveAll(incomingDir())
		return nil, err
	}
	if !Newer(m.Info(), Current) {
		os.RemoveAll(incomingDir())
		return nil, fmt.Errorf("%s no es más nueva que la instalada (%s)", m.Info(), Current)
	}
	return m, nil
}

// InstalledInfo lee la versión del panel instalado.
func InstalledInfo() (Info, error) {
	out, err := exec.Command(config.BinPath, "version", "--json").Output()
	if err != nil {
		return Info{}, err
	}
	var i Info
	if err := json.Unmarshal(out, &i); err != nil || i.Version == "" {
		// Versiones viejas responden solo el número.
		return Info{Version: strings.TrimSpace(string(out))}, nil
	}
	return i, nil
}

// LocalManifest lee el manifiesto firmado que acompaña a este binario (para mostrar los cambios al actualizar).
func LocalManifest(dir string) *Manifest {
	raw, err1 := os.ReadFile(filepath.Join(dir, "manifest.json"))
	sig, err2 := os.ReadFile(filepath.Join(dir, "manifest.json.sig"))
	if err1 != nil || err2 != nil {
		return nil
	}
	m, err := Verify(raw, string(sig))
	if err != nil {
		return nil
	}
	return m
}

// Upgrade reemplaza el panel instalado (from) por este binario (Current). update hace el reemplazo y reescribe
// los servicios. Antes respalda binario, configuración y base de datos; si el panel no arranca, vuelve solo.
func Upgrade(dataDir string, from Info, m *Manifest, by string, update func() error, say func(string)) error {
	st := &Status{ID: fmt.Sprint(now()), Kind: "update", From: from, To: Current, Steps: InstallSteps(), By: by, Started: now()}
	fail := func(err error) error {
		st.Done, st.Error, st.Finished = true, err.Error(), now()
		for i := range st.Steps {
			if st.Steps[i].State == "running" {
				st.Steps[i].State = "failed"
			}
		}
		WriteStatus(dataDir, st)
		appendHistory(dataDir, Entry{ID: st.ID, Kind: "update", From: st.From, To: st.To, Error: st.Error, By: by, At: now()})
		return err
	}
	say("Respaldando binario, configuración y base de datos")
	st.Set("backup", "running", "Deteniendo el panel")
	WriteStatus(dataDir, st)
	if err := systemctl("stop", config.Unit); err != nil {
		return fail(err)
	}
	id, err := snapshot(dataDir, from)
	if err != nil {
		systemctl("start", config.Unit)
		return fail(err)
	}
	st.Set("backup", "ok", id)
	say("Instalando " + Current.String())
	st.Set("install", "running", "")
	WriteStatus(dataDir, st)
	back := func(cause error) error {
		restore(dataDir, id)
		systemctl("daemon-reload")
		systemctl("restart", config.Unit)
		return fail(fmt.Errorf("%v. Se volvió a %s", cause, from))
	}
	if err := update(); err != nil {
		return back(err)
	}
	st.Set("install", "ok", "")
	say("Esperando a que el panel arranque")
	st.Set("restart", "running", "")
	WriteStatus(dataDir, st)
	if err := waitActive(); err != nil {
		return back(err)
	}
	st.Set("restart", "ok", "")
	st.Done, st.OK, st.Finished = true, true, now()
	WriteStatus(dataDir, st)
	appendHistory(dataDir, Entry{ID: st.ID, Kind: "update", From: from, To: Current, OK: true, By: by, At: now(), Backup: id, Manifest: m})
	os.RemoveAll(StagedDir(dataDir))
	pruneBackups(dataDir)
	return nil
}

// Backups lista los respaldos a los que se puede volver, del más nuevo al más viejo.
func Backups(dataDir string) []struct {
	ID   string
	Info Info
} {
	ents, _ := os.ReadDir(BackupsDir(dataDir))
	var out []struct {
		ID   string
		Info Info
	}
	for i := len(ents) - 1; i >= 0; i-- {
		e := ents[i]
		if !e.IsDir() || !backupID.MatchString(e.Name()) {
			continue
		}
		if info, err := BackupInfo(dataDir, e.Name()); err == nil {
			out = append(out, struct {
				ID   string
				Info Info
			}{e.Name(), info})
		}
	}
	return out
}

// Rollback vuelve al estado de un respaldo. Antes respalda el estado actual, así que también se puede deshacer.
func Rollback(dataDir, id, by string) error {
	target, err := BackupInfo(dataDir, id)
	st := &Status{ID: fmt.Sprint(now()), Kind: "rollback", From: Current, To: target, Steps: RollbackSteps(), By: by, Started: now()}
	fail := func(err error) error {
		st.Done, st.Error, st.Finished = true, err.Error(), now()
		for i := range st.Steps {
			if st.Steps[i].State == "running" {
				st.Steps[i].State = "failed"
			}
		}
		WriteStatus(dataDir, st)
		appendHistory(dataDir, Entry{ID: st.ID, Kind: "rollback", From: st.From, To: st.To, Error: st.Error, By: by, At: now()})
		return err
	}
	if err != nil {
		return fail(err)
	}
	st.Set("backup", "running", "Deteniendo el panel")
	WriteStatus(dataDir, st)
	if err := systemctl("stop", config.Unit); err != nil {
		return fail(err)
	}
	cur, err := snapshot(dataDir, Current)
	if err != nil {
		systemctl("start", config.Unit)
		return fail(err)
	}
	st.Set("backup", "ok", cur)
	st.Set("install", "running", "")
	WriteStatus(dataDir, st)
	if err := restore(dataDir, id); err != nil {
		restore(dataDir, cur)
		systemctl("restart", config.Unit)
		return fail(err)
	}
	st.Set("install", "ok", "")
	st.Set("restart", "running", "")
	WriteStatus(dataDir, st)
	systemctl("daemon-reload")
	if err := systemctl("restart", config.Unit); err == nil {
		err = waitActive()
	}
	if err != nil {
		restore(dataDir, cur)
		systemctl("restart", config.Unit)
		return fail(fmt.Errorf("%v. Se quedó en %s", err, Current))
	}
	st.Set("restart", "ok", "")
	st.Done, st.OK, st.Finished = true, true, now()
	WriteStatus(dataDir, st)
	appendHistory(dataDir, Entry{ID: st.ID, Kind: "rollback", From: st.From, To: st.To, OK: true, By: by, At: now(), Backup: cur})
	pruneBackups(dataDir)
	return nil
}
