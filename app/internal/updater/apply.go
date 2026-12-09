package updater

import (
	"context"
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

// probe ejecuta un binario con «version --json»: que arranque en esta máquina y diga lo que se espera.
func probe(bin string) (Info, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "version", "--json").Output()
	if err != nil {
		return Info{}, fmt.Errorf("el binario nuevo no arranca en esta máquina: %v", err)
	}
	var i Info
	if err := json.Unmarshal(out, &i); err != nil {
		return Info{}, errors.New("el binario nuevo no respondió su versión")
	}
	return i, nil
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

// ApplyStaged instala lo verificado en staged. Si el panel nuevo no arranca, vuelve solo al anterior.
func ApplyStaged(dataDir, staged, by string) error {
	st := &Status{ID: fmt.Sprint(now()), Kind: "update", From: Current, Steps: UpdateSteps(), By: by, Started: now()}
	st.Set("download", "ok", "")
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
	st.Set("verify", "running", "")
	WriteStatus(dataDir, st)
	// Se copia a una carpeta de root antes de verificar: lo que se verifica es lo que se instala.
	os.MkdirAll(BackupsDir(dataDir), 0o700)
	os.RemoveAll(incomingDir())
	if err := os.MkdirAll(incomingDir(), 0o700); err != nil {
		return fail(err)
	}
	defer os.RemoveAll(incomingDir())
	if err := copyFlat(staged, incomingDir()); err != nil {
		return fail(err)
	}
	m, bins, err := VerifyStaged(incomingDir())
	if err != nil {
		return fail(err)
	}
	st.To = m.Info()
	if !Newer(st.To, Current) {
		return fail(fmt.Errorf("%s no es más nueva que la instalada (%s)", st.To, Current))
	}
	// El panel los descarga como archivos normales (0644); ya verificados y en la carpeta de root, se pueden
	// ejecutar. Solo root escribe allí, así que entre la verificación y la ejecución no cambian.
	for _, p := range bins {
		if err := os.Chmod(p, 0o700); err != nil {
			return fail(err)
		}
	}
	if got, err := probe(bins[ArchAsset()]); err != nil {
		return fail(err)
	} else if got.Version != m.Version || got.Build != m.Build {
		return fail(fmt.Errorf("el binario dice ser %s, no %s", got, st.To))
	}
	st.Set("verify", "ok", "Firma Ed25519 válida · SHA-256 coincide")

	st.Set("backup", "running", "Deteniendo el panel")
	WriteStatus(dataDir, st)
	if err := systemctl("stop", config.Unit); err != nil {
		return fail(err)
	}
	id, err := snapshot(dataDir, Current)
	if err != nil {
		systemctl("start", config.Unit)
		return fail(err)
	}
	st.Set("backup", "ok", id)

	st.Set("install", "running", "")
	WriteStatus(dataDir, st)
	rollback := func(cause error) error {
		restore(dataDir, id)
		systemctl("restart", config.Unit)
		return fail(fmt.Errorf("%v. Se volvió a %s", cause, Current))
	}
	if err := copyFile(bins[ArchAsset()], config.BinPath, 0o755); err != nil {
		return rollback(err)
	}
	for key, p := range bins {
		if key != ArchAsset() {
			os.MkdirAll(config.ArchDir, 0o755)
			copyFile(p, filepath.Join(config.ArchDir, "ultraconsole-"+key), 0o755)
		}
	}
	st.Set("install", "ok", "")

	st.Set("restart", "running", "")
	WriteStatus(dataDir, st)
	// El binario nuevo reescribe sus servicios (como «ultraconsole update») y reinicia el panel.
	if out, err := exec.Command(config.BinPath, "update").CombinedOutput(); err != nil {
		return rollback(fmt.Errorf("la actualización de servicios falló: %s", strings.TrimSpace(string(out))))
	}
	if err := waitActive(); err != nil {
		return rollback(err)
	}
	st.Set("restart", "ok", "")
	st.Done, st.OK, st.Finished = true, true, now()
	WriteStatus(dataDir, st)
	appendHistory(dataDir, Entry{ID: st.ID, Kind: "update", From: st.From, To: st.To, OK: true, By: by, At: now(), Backup: id, Manifest: m})
	os.RemoveAll(staged)
	pruneBackups(dataDir)
	return nil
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
