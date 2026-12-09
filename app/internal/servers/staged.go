package servers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Cambios de plugins en espera. Reemplazar, desactivar o borrar el .jar de un plugin cargado mientras el
// servidor corre puede romperlo: Java sigue leyendo clases y recursos de ese archivo (NoClassDefFoundError,
// "zip file closed"). Así que con el servidor encendido esos cambios se anotan en .ultraconsole/staged/ops.json
// y se aplican con el servidor apagado: el servicio corre `ultraconsole apply-staged` antes de cada arranque
// (también en los reinicios automáticos de systemd), y el panel los aplica si ve el servidor apagado.
// Instalar un plugin nuevo o activar uno desactivado no toca nada cargado y se hace al momento.

type stagedOp struct {
	Op      string `json:"op"`              // rename, remove, place
	Path    string `json:"path"`            // relativo a la carpeta del servidor, siempre dentro de plugins/
	To      string `json:"to,omitempty"`    // rename, place: destino (plugins/…)
	Src     string `json:"src,omitempty"`   // place: nombre del archivo en .ultraconsole/staged/
	Trash   string `json:"trash,omitempty"` // remove: nombre en la papelera del panel
	Plugin  string `json:"plugin"`          // id del plugin (nombre del .jar sin .disabled)
	Kind    string `json:"kind"`            // disable, delete, update
	Version string `json:"version,omitempty"`
}

var stageMu sync.Mutex

func stagedDir(dir string) string { return filepath.Join(dir, metaDir, "staged") }
func stagedFile(dir string) string {
	return filepath.Join(stagedDir(dir), "ops.json")
}

func readStaged(dir string) []stagedOp {
	var ops []stagedOp
	if b, err := os.ReadFile(stagedFile(dir)); err == nil {
		json.Unmarshal(b, &ops)
	}
	return ops
}

func writeStaged(dir string, ops []stagedOp) error {
	if len(ops) == 0 {
		os.Remove(stagedFile(dir))
		return nil
	}
	if err := os.MkdirAll(stagedDir(dir), 0o750); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(ops, "", "  ")
	tmp := stagedFile(dir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, stagedFile(dir))
}

// stage agrega operaciones de un plugin y quita las que tenía antes (con sus archivos).
func stage(dir, plugin string, add ...stagedOp) error {
	stageMu.Lock()
	defer stageMu.Unlock()
	ops := dropPlugin(dir, readStaged(dir), plugin)
	return writeStaged(dir, append(ops, add...))
}

func dropPlugin(dir string, ops []stagedOp, plugin string) []stagedOp {
	var keep []stagedOp
	for _, o := range ops {
		if plugin == "" || o.Plugin == plugin {
			if o.Src != "" {
				os.Remove(filepath.Join(stagedDir(dir), filepath.Base(o.Src)))
			}
			continue
		}
		keep = append(keep, o)
	}
	return keep
}

// Unstage quita lo que estaba esperando de un plugin ("" = todos).
func unstage(dir, plugin string) error {
	stageMu.Lock()
	defer stageMu.Unlock()
	return writeStaged(dir, dropPlugin(dir, readStaged(dir), plugin))
}

// inPlugins valida una ruta de ops.json: tiene que quedar dentro de plugins/ (el archivo lo puede tocar
// cualquiera con acceso a la carpeta, incluido un plugin).
func inPlugins(dir, rel string) (string, bool) {
	r, ok := cleanRel(rel)
	if !ok || !strings.HasPrefix(r, "plugins/") || strings.Count(r, "/") != 1 {
		return "", false
	}
	return filepath.Join(dir, filepath.FromSlash(r)), true
}

// ApplyStaged aplica lo pendiente. Solo se llama con el servidor apagado.
func ApplyStaged(dir, trashDir string) error {
	stageMu.Lock()
	defer stageMu.Unlock()
	ops := readStaged(dir)
	if len(ops) == 0 {
		return nil
	}
	var errs []error
	for _, o := range ops {
		src, ok := inPlugins(dir, o.Path)
		if !ok && o.Op != "place" {
			errs = append(errs, fmt.Errorf("ruta no válida: %s", o.Path))
			continue
		}
		switch o.Op {
		case "rename":
			dst, ok := inPlugins(dir, o.To)
			if !ok || !exists(src) || exists(dst) {
				continue
			}
			if err := os.Rename(src, dst); err != nil {
				errs = append(errs, err)
			}
		case "remove":
			if !exists(src) {
				continue
			}
			name := filepath.Base(o.Trash)
			if trashDir == "" || name == "" || name == "." {
				errs = append(errs, errors.New("falta la papelera"))
				continue
			}
			os.MkdirAll(trashDir, 0o750)
			if err := moveFile(src, filepath.Join(trashDir, name)); err != nil {
				errs = append(errs, err)
			}
		case "place":
			dst, ok := inPlugins(dir, o.To)
			from := filepath.Join(stagedDir(dir), filepath.Base(o.Src))
			if !ok || !exists(from) {
				continue
			}
			if exists(dst) {
				base := strings.TrimSuffix(dst, ".jar")
				for i := 2; exists(dst); i++ {
					dst = fmt.Sprintf("%s-%d.jar", base, i)
				}
			}
			if err := os.Rename(from, dst); err != nil {
				errs = append(errs, err)
			}
		}
	}
	os.Remove(stagedFile(dir))
	return errors.Join(errs...)
}

func (m *Manager) applyStaged(s *Server) error {
	return ApplyStaged(s.Dir, m.trashDir(s.ID))
}
