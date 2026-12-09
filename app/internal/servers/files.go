package servers

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Archivos del servidor. Todo pasa por os.Root, que abre cada ruta relativa a la carpeta del servidor
// y no deja salir de ella ni con "..", ni con rutas absolutas, ni siguiendo enlaces simbólicos que apunten
// afuera. Además se esconden y se bloquean .git (historial ajeno que puede traer secretos) y .ultraconsole
// (la entrada de la consola, los cambios de plugins en espera y la papelera).
// La interfaz nunca recibe el contenido como HTML: el editor trabaja con texto y las descargas van como adjunto.

const (
	maxEditBytes   = 2 << 20 // lo que se abre en el editor
	maxUploadBytes = 1 << 30
	fileTrashDays  = 7
)

type FileEntry struct {
	Name  string `json:"name"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	Mod   int64  `json:"mod"`
	Items int    `json:"items,omitempty"` // carpetas: cuántos elementos tiene
	Link  bool   `json:"link,omitempty"`
	Text  bool   `json:"text,omitempty"` // se puede abrir en el editor
}

type FileList struct {
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
	Pending []string    `json:"pending"` // guardados desde el panel después del último arranque
	Online  bool        `json:"online"`
}

type FileText struct {
	Path   string   `json:"path"`
	Text   string   `json:"text,omitempty"`
	Hash   string   `json:"hash"`
	Size   int64    `json:"size"`
	Mod    int64    `json:"mod"`
	Binary bool     `json:"binary,omitempty"`
	TooBig bool     `json:"tooBig,omitempty"`
	Notes  []Effect `json:"notes,omitempty"` // qué hay que saber antes de editarlo
}

// Effect es lo que provoca un cambio: si pide reiniciar, si otro módulo del panel lo usa, si se aplicó solo.
type Effect struct {
	Level  string `json:"level"` // restart, applied, warn, info
	Module string `json:"module,omitempty"`
	To     string `json:"to,omitempty"` // página del panel
	Text   string `json:"text"`
	Cmd    string `json:"cmd,omitempty"` // comando de consola que lo aplica sin reiniciar
}

var hiddenNames = map[string]bool{".git": true, metaDir: true}

// cleanFilePath normaliza lo que manda la interfaz a una ruta relativa ("" = la raíz) y rechaza lo que
// no debe tocarse. os.Root vuelve a comprobarlo al abrir; esto es para dar un error claro y esconder .git.
func cleanFilePath(p string) (string, error) {
	if strings.ContainsRune(p, 0) || strings.ContainsRune(p, '\\') || len(p) > 4096 {
		return "", bad("path", "Ruta no válida.")
	}
	c := path.Clean("/" + p)
	c = strings.TrimPrefix(c, "/")
	if c == "." {
		c = ""
	}
	for _, seg := range strings.Split(c, "/") {
		if seg == ".." {
			return "", bad("path", "Ruta no válida.")
		}
		if hiddenNames[strings.ToLower(seg)] {
			return "", bad("path", "Esa carpeta no se puede abrir desde el panel.")
		}
	}
	return c, nil
}

func validName(n string) error {
	switch {
	case n == "" || n == "." || n == "..":
		return bad("name", "Escribe un nombre.")
	case len(n) > 255:
		return bad("name", "El nombre es demasiado largo.")
	case strings.ContainsAny(n, "/\\\x00"):
		return bad("name", "El nombre no puede tener / ni \\.")
	case hiddenNames[strings.ToLower(n)]:
		return bad("name", "Ese nombre está reservado.")
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return bad("name", "El nombre tiene caracteres no válidos.")
		}
	}
	return nil
}

func (m *Manager) fileRoot(ctx context.Context, id string) (*Server, *os.Root, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	r, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, nil, fmt.Errorf("no se pudo abrir la carpeta del servidor: %w", err)
	}
	return s, r, nil
}

func rootErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return bad("path", "Ese archivo ya no existe.")
	case errors.Is(err, fs.ErrPermission):
		return bad("path", "El panel no tiene permiso sobre ese archivo.")
	case strings.Contains(err.Error(), "escapes from parent"), strings.Contains(err.Error(), "path escapes"):
		return bad("path", "Esa ruta sale de la carpeta del servidor.")
	}
	return err
}

// looksText: sin bytes nulos y UTF-8 válido (sin contar un carácter cortado al final de la muestra).
func looksText(b []byte) bool {
	if len(b) > 8192 {
		b = b[:8192]
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	for i := 0; i < 3 && len(b) > 0 && !utf8.Valid(b); i++ {
		b = b[:len(b)-1]
	}
	return utf8.Valid(b)
}

var textExt = map[string]bool{
	".properties": true, ".yml": true, ".yaml": true, ".json": true, ".json5": true, ".toml": true, ".txt": true, ".conf": true,
	".cfg": true, ".ini": true, ".log": true, ".md": true, ".sh": true, ".bat": true, ".cmd": true, ".mcmeta": true, ".mcfunction": true,
	".csv": true, ".xml": true, ".lang": true, ".sk": true, ".js": true, ".html": true, ".css": true, ".env": true, ".secret": true,
}

func isTextName(n string) bool {
	e := strings.ToLower(filepath.Ext(n))
	return textExt[e] || e == "" && !strings.Contains(n, ".")
}

func (m *Manager) ListFiles(ctx context.Context, id, p string) (*FileList, error) {
	rel, err := cleanFilePath(p)
	if err != nil {
		return nil, err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dirName := rel
	if dirName == "" {
		dirName = "."
	}
	st, err := root.Stat(dirName)
	if err != nil {
		return nil, rootErr(err)
	}
	if !st.IsDir() {
		return nil, bad("path", "Eso no es una carpeta.")
	}
	f, err := root.Open(dirName)
	if err != nil {
		return nil, rootErr(err)
	}
	ents, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return nil, rootErr(err)
	}
	out := &FileList{Path: rel, Entries: []FileEntry{}, Pending: []string{}}
	for _, e := range ents {
		n := e.Name()
		if hiddenNames[strings.ToLower(n)] {
			continue
		}
		child := path.Join(dirName, n)
		fe := FileEntry{Name: n}
		info, err := root.Lstat(child)
		if err != nil {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			fe.Link = true
			// Se sigue solo si queda dentro de la carpeta; si no, aparece pero no se puede abrir.
			if t, err := root.Stat(child); err == nil {
				info = t
			}
		}
		fe.Mod = info.ModTime().UnixMilli()
		switch {
		case info.IsDir():
			fe.Dir = true
			if d, err := root.Open(child); err == nil {
				names, _ := d.Readdirnames(-1)
				d.Close()
				for _, x := range names {
					if !hiddenNames[strings.ToLower(x)] {
						fe.Items++
					}
				}
			}
		case info.Mode().IsRegular():
			fe.Size = info.Size()
			fe.Text = info.Size() <= maxEditBytes && isTextName(n)
		default:
			continue // tuberías, dispositivos, sockets: no se muestran
		}
		out.Entries = append(out.Entries, fe)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	v, _ := m.View(ctx, id)
	if v != nil {
		out.Online = v.State != "offline"
		out.Pending = m.pendingFiles(s.ID, v.Since, v.State)
		if out.Online {
			for _, o := range readStaged(s.Dir) {
				if !slices.Contains(out.Pending, o.Path) {
					out.Pending = append(out.Pending, o.Path)
				}
			}
		}
	}
	return out, nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (m *Manager) ReadFile(ctx context.Context, id, p string, hashOnly bool) (*FileText, error) {
	rel, err := cleanFilePath(p)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, bad("path", "Elige un archivo.")
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	st, err := root.Stat(rel)
	if err != nil {
		return nil, rootErr(err)
	}
	if !st.Mode().IsRegular() {
		return nil, bad("path", "Eso no es un archivo.")
	}
	out := &FileText{Path: rel, Size: st.Size(), Mod: st.ModTime().UnixMilli()}
	if st.Size() > maxEditBytes {
		out.TooBig = true
		return out, nil
	}
	b, err := root.ReadFile(rel)
	if err != nil {
		return nil, rootErr(err)
	}
	out.Hash = sum(b)
	if hashOnly {
		return out, nil
	}
	if !looksText(b) {
		out.Binary = true
		return out, nil
	}
	out.Text = string(b)
	out.Notes = m.fileNotes(ctx, s, rel)
	// Si cambió fuera del panel desde la última versión guardada, queda anotado en el historial.
	m.historyTrack(s, rel, b)
	return out, nil
}

type WriteReq struct {
	Path  string `json:"path"`
	Text  string `json:"text"`
	Base  string `json:"base"`  // hash de lo que se abrió; si el archivo cambió en el disco, no se pisa
	Force bool   `json:"force"` // pisar igual
	New   bool   `json:"new"`   // crear vacío (falla si existe)
}

type WriteRes struct {
	Hash    string   `json:"hash"`
	Mod     int64    `json:"mod"`
	Effects []Effect `json:"effects"`
}

var ErrConflict = &UserError{"conflict", "El archivo cambió en el disco mientras lo editabas."}

func (m *Manager) WriteFile(ctx context.Context, id string, req WriteReq, by, byName string) (*WriteRes, error) {
	rel, err := cleanFilePath(req.Path)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, bad("path", "Elige un archivo.")
	}
	if err := validName(path.Base(rel)); err != nil {
		return nil, err
	}
	if len(req.Text) > maxEditBytes {
		return nil, bad("text", "El archivo pasa de 2 MB; edítalo fuera del panel.")
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	v, _ := m.View(ctx, id)
	online := v != nil && v.State != "offline"
	if err := m.guardWrite(s, rel, online, false); err != nil {
		return nil, err
	}
	var old []byte
	st, statErr := root.Stat(rel)
	switch {
	case statErr == nil && req.New:
		return nil, bad("path", "Ya existe %s.", path.Base(rel))
	case statErr == nil && !st.Mode().IsRegular():
		return nil, bad("path", "Eso no es un archivo.")
	case statErr == nil:
		old, err = root.ReadFile(rel)
		if err != nil {
			return nil, rootErr(err)
		}
		if !req.Force && req.Base != "" && sum(old) != req.Base {
			return nil, ErrConflict
		}
	case !errors.Is(statErr, fs.ErrNotExist):
		return nil, rootErr(statErr)
	}
	mode := fs.FileMode(0o640)
	if st != nil {
		mode = st.Mode().Perm()
	}
	if old != nil {
		m.historyTrack(s, rel, old) // lo que había, por si venía de fuera del panel
	}
	if err := atomicWrite(root, rel, []byte(req.Text), mode); err != nil {
		return nil, rootErr(err)
	}
	nst, _ := root.Stat(rel)
	res := &WriteRes{Hash: sum([]byte(req.Text)), Effects: []Effect{}}
	if nst != nil {
		res.Mod = nst.ModTime().UnixMilli()
	}
	if req.New {
		m.Audit(by, "file.create", s.Name, rel)
		return res, nil
	}
	m.historyCommit(s, rel, []byte(req.Text), byName, "Editado en el panel")
	res.Effects = m.applyEffects(ctx, s, rel, string(old), req.Text, online)
	m.noteChange(s.ID, rel, res.Effects)
	m.Audit(by, "file.write", s.Name, rel)
	return res, nil
}

// atomicWrite escribe a un temporal en la misma carpeta y lo renombra: nunca queda un archivo a medias.
func atomicWrite(root *os.Root, rel string, b []byte, mode fs.FileMode) error {
	tmp := path.Join(path.Dir(rel), "."+path.Base(rel)+".uc-"+newID())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		root.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		root.Remove(tmp)
		return err
	}
	f.Close()
	if err := root.Rename(tmp, rel); err != nil {
		root.Remove(tmp)
		return err
	}
	return nil
}

// guardWrite frena lo que con el servidor encendido lo rompe: el jar del servidor y los mundos. Los .jar de
// plugins no se frenan: borrarlos, renombrarlos o reemplazarlos pasa por lo mismo que Plugins, que deja en
// espera hasta el reinicio lo que toca a un plugin cargado.
func (m *Manager) guardWrite(s *Server, rel string, online, removing bool) error {
	if s.Jar != "" && strings.EqualFold(rel, s.Jar) {
		if online {
			return bad("path", "Es el programa del servidor y está en uso. Apaga el servidor para cambiarlo.")
		}
		return nil
	}
	if online && s.Kind == "server" {
		base := worldBase(s.Dir)
		r, _ := filepath.Rel(s.Dir, base)
		r = filepath.ToSlash(r)
		if r == "." {
			r = ""
		}
		first := rel
		if r != "" {
			if !strings.HasPrefix(rel, r+"/") {
				return nil
			}
			first = strings.TrimPrefix(rel, r+"/")
		}
		top := strings.SplitN(first, "/", 2)[0]
		if top != "" && exists(filepath.Join(base, top, "level.dat")) && (removing || strings.Contains(first, "/")) {
			return bad("path", "El mundo %s está en uso. Apaga el servidor para cambiar sus archivos.", top)
		}
	}
	return nil
}

/* ---------- Carpetas, renombrar, borrar ---------- */

// pluginJarPath reconoce plugins/<x>.jar y plugins/<x>.jar.disabled y devuelve el id del plugin en Plugins
// (el nombre del .jar sin .disabled) y si está desactivado.
func pluginJarPath(rel string) (id string, off bool, ok bool) {
	if !strings.HasPrefix(rel, "plugins/") || strings.Count(rel, "/") != 1 {
		return "", false, false
	}
	low, name := strings.ToLower(rel), path.Base(rel)
	switch {
	case strings.HasSuffix(low, ".jar"):
		return name, false, true
	case strings.HasSuffix(low, ".jar.disabled"):
		return name[:len(name)-len(".disabled")], true, true
	}
	return "", false, false
}

func pluginFx(level, text string) Effect {
	return Effect{Level: level, Module: "Plugins", To: "/plugins", Text: text}
}

func (m *Manager) MakeDir(ctx context.Context, id, p, by string) error {
	rel, err := cleanFilePath(p)
	if err != nil {
		return err
	}
	if rel == "" {
		return bad("path", "Escribe un nombre.")
	}
	if err := validName(path.Base(rel)); err != nil {
		return err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(rel); err == nil {
		return bad("path", "Ya existe %s.", path.Base(rel))
	}
	if err := root.Mkdir(rel, 0o750); err != nil {
		return rootErr(err)
	}
	m.Audit(by, "file.mkdir", s.Name, rel)
	return nil
}

func (m *Manager) RenameFile(ctx context.Context, id, from, to, by string) ([]Effect, error) {
	a, err := cleanFilePath(from)
	if err != nil {
		return nil, err
	}
	b, err := cleanFilePath(to)
	if err != nil {
		return nil, err
	}
	if a == "" || b == "" {
		return nil, bad("path", "Ruta no válida.")
	}
	if err := validName(path.Base(b)); err != nil {
		return nil, err
	}
	if b == a || strings.HasPrefix(b+"/", a+"/") {
		return nil, bad("path", "No se puede mover una carpeta dentro de sí misma.")
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	v, _ := m.View(ctx, id)
	online := v != nil && v.State != "offline"
	if err := m.guardWrite(s, a, online, true); err != nil {
		return nil, err
	}
	if err := m.guardWrite(s, b, online, true); err != nil {
		return nil, err
	}
	if _, err := root.Lstat(a); err != nil {
		return nil, rootErr(err)
	}
	if _, err := root.Lstat(b); err == nil {
		return nil, bad("path", "Ya existe %s.", path.Base(b))
	}
	fx := []Effect{}
	pa, aOff, aJar := pluginJarPath(a)
	pb, bOff, bJar := pluginJarPath(b)
	if aJar {
		// Agregar o quitar .disabled es activar o desactivar, igual que el interruptor de Plugins.
		if bJar && pa == pb && aOff != bOff {
			if err := m.TogglePlugin(ctx, id, pa, !bOff, by); err != nil {
				return nil, err
			}
			switch {
			case bOff && hasStaged(s.Dir, pa):
				fx = append(fx, pluginFx("restart", fmt.Sprintf("%s está cargado: se desactiva al reiniciar. Mientras tanto el archivo conserva su nombre.", pa)))
			case !bOff && online:
				fx = append(fx, pluginFx("restart", fmt.Sprintf("%s se carga al reiniciar.", pa)))
			}
			m.noteChange(s.ID, a, fx)
			return fx, nil
		}
		// Renombrar o mover el .jar de un plugin cargado espera al reinicio, como en Plugins.
		if !aOff && online && m.pluginLoaded(ctx, s, pa) {
			if !strings.HasPrefix(strings.ToLower(b), "plugins/") || strings.Count(b, "/") != 1 {
				return nil, bad("path", "%s está cargado: solo se puede renombrar dentro de plugins/ hasta que reinicies. Para sacarlo de ahí, apaga el servidor.", pa)
			}
			kind := "rename"
			if !bJar || bOff {
				kind = "disable"
			}
			if err := stage(s.Dir, pa, stagedOp{Op: "rename", Path: a, To: b, Plugin: pa, Kind: kind}); err != nil {
				return nil, err
			}
			fx = append(fx, pluginFx("restart", fmt.Sprintf("%s está cargado: pasa a llamarse %s al reiniciar.", pa, path.Base(b))))
			m.noteChange(s.ID, a, fx)
			m.Audit(by, "file.rename", s.Name, a+" → "+b+" (al reiniciar)")
			return fx, nil
		}
	}
	if err := root.Rename(a, b); err != nil {
		return nil, rootErr(err)
	}
	switch {
	case !online:
	case bJar && !bOff && !(aJar && !aOff):
		fx = append(fx, pluginFx("restart", fmt.Sprintf("%s se carga al reiniciar.", path.Base(b))))
	}
	m.noteChange(s.ID, b, fx)
	m.historyRename(s, a, b)
	m.Audit(by, "file.rename", s.Name, a+" → "+b)
	return fx, nil
}

func trashRel(name string) string {
	return path.Join(metaDir, "trash", "files", name)
}

// DeleteFile mueve a la papelera de la carpeta del servidor (.ultraconsole/trash/files/<id>/): renombrar
// dentro del mismo disco es instantáneo aunque sea un mundo entero. Al lado queda la ruta original. Se guarda 7 días.
type DeleteRes struct {
	Trash   string   `json:"trash"` // para deshacer: papelera de archivos, "plugin:<papelera>" o "plugin-staged:<id>"
	Effects []Effect `json:"effects"`
}

func (m *Manager) DeleteFile(ctx context.Context, id, p, by string) (*DeleteRes, error) {
	rel, err := cleanFilePath(p)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, bad("path", "No se puede borrar la carpeta del servidor.")
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	v, _ := m.View(ctx, id)
	online := v != nil && v.State != "offline"
	if err := m.guardWrite(s, rel, online, true); err != nil {
		return nil, err
	}
	if _, err := root.Lstat(rel); err != nil {
		return nil, rootErr(err)
	}
	// El .jar de un plugin se borra como en Plugins: si está cargado, al reiniciar; si no, a la papelera del panel.
	if plugin, _, ok := pluginJarPath(rel); ok {
		t, staged, err := m.DeletePlugin(ctx, id, plugin, by)
		if err != nil {
			return nil, err
		}
		if staged {
			fx := []Effect{pluginFx("restart", fmt.Sprintf("%s está cargado: se elimina al reiniciar el servidor.", plugin))}
			m.noteChange(s.ID, rel, fx)
			return &DeleteRes{Trash: "plugin-staged:" + plugin, Effects: fx}, nil
		}
		return &DeleteRes{Trash: "plugin:" + t, Effects: []Effect{}}, nil
	}
	name := fmt.Sprintf("%d-%s", time.Now().UnixMilli(), newID())
	if err := root.MkdirAll(trashRel(name), 0o750); err != nil {
		return nil, rootErr(err)
	}
	if err := root.WriteFile(path.Join(trashRel(name), ".path"), []byte(rel), 0o640); err != nil {
		return nil, rootErr(err)
	}
	if err := root.Rename(rel, path.Join(trashRel(name), path.Base(rel))); err != nil {
		root.RemoveAll(trashRel(name))
		return nil, rootErr(err)
	}
	m.cleanFileTrash(root)
	m.Audit(by, "file.delete", s.Name, rel)
	fx := []Effect{}
	if online && strings.EqualFold(rel, "plugins") {
		fx = append(fx, pluginFx("restart", "Los plugins cargados siguen funcionando hasta reiniciar; después ya no se cargan."))
		m.noteChange(s.ID, rel, fx)
	}
	return &DeleteRes{Trash: name, Effects: fx}, nil
}

func (m *Manager) cleanFileTrash(root *os.Root) {
	d, err := root.Open(path.Join(metaDir, "trash", "files"))
	if err != nil {
		return
	}
	ents, _ := d.ReadDir(-1)
	d.Close()
	for _, e := range ents {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > fileTrashDays*24*time.Hour {
			root.RemoveAll(trashRel(e.Name()))
		}
	}
}

// RestoreFile devuelve algo de la papelera a donde estaba.
func (m *Manager) RestoreFile(ctx context.Context, id, trash, by string) (string, error) {
	if plugin, ok := strings.CutPrefix(trash, "plugin-staged:"); ok {
		if err := m.UnstagePlugin(ctx, id, plugin, by); err != nil {
			return "", err
		}
		m.noteChange(id, "plugins/"+plugin, nil)
		return "plugins/" + plugin, nil
	}
	if t, ok := strings.CutPrefix(trash, "plugin:"); ok {
		if err := m.RestorePlugin(ctx, id, t, by); err != nil {
			return "", err
		}
		if i := strings.IndexByte(t, '-'); i > 0 {
			t = t[i+1:]
		}
		return "plugins/" + t, nil
	}
	if trash == "" || trash != path.Base(trash) || strings.HasPrefix(trash, ".") {
		return "", bad("trash", "Eso no está en la papelera.")
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return "", err
	}
	defer root.Close()
	raw, err := root.ReadFile(path.Join(trashRel(trash), ".path"))
	if err != nil {
		return "", bad("trash", "Eso ya no está en la papelera.")
	}
	rel, err := cleanFilePath(string(raw))
	if err != nil || rel == "" {
		return "", bad("trash", "Eso no está en la papelera.")
	}
	if _, err := root.Lstat(rel); err == nil {
		return "", bad("path", "Ya hay algo en %s.", rel)
	}
	if dir := path.Dir(rel); dir != "." {
		root.MkdirAll(dir, 0o750)
	}
	if err := root.Rename(path.Join(trashRel(trash), path.Base(rel)), rel); err != nil {
		return "", rootErr(err)
	}
	root.RemoveAll(trashRel(trash))
	m.Audit(by, "file.restore", s.Name, rel)
	return rel, nil
}

/* ---------- Subir y descargar ---------- */

// UploadFile guarda lo que llega en dir/name. Los .jar de plugins pasan por Plugins (validación y espera al reinicio).
func (m *Manager) UploadFile(ctx context.Context, id, dir, name string, overwrite bool, body io.Reader, by string) (*WriteRes, error) {
	d, err := cleanFilePath(dir)
	if err != nil {
		return nil, err
	}
	if err := validName(name); err != nil {
		return nil, err
	}
	rel := path.Join(d, name)
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	v, _ := m.View(ctx, id)
	online := v != nil && v.State != "offline"
	low := strings.ToLower(rel)
	pluginJar := strings.HasPrefix(low, "plugins/") && strings.Count(low, "/") == 1 && strings.HasSuffix(low, ".jar")
	if !pluginJar {
		if err := m.guardWrite(s, rel, online, false); err != nil {
			return nil, err
		}
	}
	if st, err := root.Stat(d); err != nil || !st.IsDir() {
		return nil, bad("path", "Esa carpeta ya no existe.")
	}
	if st, err := root.Lstat(rel); err == nil {
		if st.IsDir() {
			return nil, bad("path", "Ya hay una carpeta %s.", name)
		}
		if !overwrite && !pluginJar {
			return nil, &UserError{"exists", fmt.Sprintf("Ya existe %s.", name)}
		}
	}
	tmpRel := path.Join(d, "."+name+".uc-"+newID())
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, rootErr(err)
	}
	n, err := io.Copy(f, io.LimitReader(body, maxUploadBytes+1))
	f.Close()
	if err == nil && n > maxUploadBytes {
		err = bad("file", "El archivo pasa de 1 GB.")
	}
	if err != nil {
		root.Remove(tmpRel)
		return nil, err
	}
	res := &WriteRes{Effects: []Effect{}}
	if pluginJar {
		// Igual que subirlo en Plugins: tiene que ser un plugin de verdad; si reemplaza a uno cargado, espera.
		abs := filepath.Join(s.Dir, filepath.FromSlash(tmpRel))
		ir, err := m.installJar(ctx, s, abs, name, false)
		root.Remove(tmpRel)
		if err != nil {
			return nil, err
		}
		txt := fmt.Sprintf("%s %s instalado; se carga al reiniciar.", ir.Name, ir.Version)
		if ir.Staged {
			txt = fmt.Sprintf("%s %s reemplaza a la %s al reiniciar.", ir.Name, ir.Version, ir.Replaced)
		} else if !online {
			txt = fmt.Sprintf("%s %s instalado.", ir.Name, ir.Version)
		}
		res.Effects = append(res.Effects, Effect{Level: "restart", Module: "Plugins", To: "/plugins", Text: txt})
		m.Audit(by, "plugin.install", s.Name, ir.ID)
		return res, nil
	}
	if err := root.Rename(tmpRel, rel); err != nil {
		root.Remove(tmpRel)
		return nil, rootErr(err)
	}
	if st, err := root.Stat(rel); err == nil {
		res.Mod = st.ModTime().UnixMilli()
	}
	res.Effects = m.applyEffects(ctx, s, rel, "", "", online)
	m.noteChange(s.ID, rel, res.Effects)
	m.Audit(by, "file.upload", s.Name, rel)
	return res, nil
}

// OpenDownload abre un archivo para descargar, o arma un .zip si es una carpeta (sin .git ni .ultraconsole).
func (m *Manager) OpenDownload(ctx context.Context, id, p string) (name string, size int64, write func(io.Writer) error, err error) {
	rel, err := cleanFilePath(p)
	if err != nil {
		return "", 0, nil, err
	}
	s, root, err := m.fileRoot(ctx, id)
	if err != nil {
		return "", 0, nil, err
	}
	target := rel
	if target == "" {
		target = "."
	}
	st, err := root.Stat(target)
	if err != nil {
		root.Close()
		return "", 0, nil, rootErr(err)
	}
	base := path.Base(rel)
	if rel == "" {
		base = filepath.Base(s.Dir)
	}
	if st.Mode().IsRegular() {
		return base, st.Size(), func(w io.Writer) error {
			defer root.Close()
			f, err := root.Open(target)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(w, f)
			return err
		}, nil
	}
	if !st.IsDir() {
		root.Close()
		return "", 0, nil, bad("path", "Eso no se puede descargar.")
	}
	return base + ".zip", -1, func(w io.Writer) error {
		defer root.Close()
		zw := zip.NewWriter(w)
		fsys := root.FS()
		err := fs.WalkDir(fsys, target, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if hiddenNames[strings.ToLower(d.Name())] && p != target {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil // enlaces, tuberías: fuera
			}
			r := strings.TrimPrefix(strings.TrimPrefix(p, target), "/")
			if target == "." {
				r = p
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			h, _ := zip.FileInfoHeader(info)
			h.Name = path.Join(base, r)
			h.Method = zip.Deflate
			hw, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			f, err := fsys.Open(p)
			if err != nil {
				return nil
			}
			_, err = io.Copy(hw, f)
			f.Close()
			return err
		})
		if err != nil {
			zw.Close()
			return err
		}
		return zw.Close()
	}, nil
}

/* ---------- Qué provoca cada cambio ---------- */

func propsMap(t string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(strings.ReplaceAll(t, "\r\n", "\n"), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == '!' {
			continue
		}
		i := strings.IndexAny(l, "=:")
		if i < 0 {
			out[l] = ""
			continue
		}
		out[strings.TrimSpace(l[:i])] = strings.TrimSpace(l[i+1:])
	}
	return out
}

var propModules = map[string][2]string{
	"level-name":          {"Mundos", "/mundos"},
	"level-seed":          {"Mundos", "/mundos"},
	"level-type":          {"Mundos", "/mundos"},
	"view-distance":       {"Mundos", "/mundos"},
	"simulation-distance": {"Mundos", "/mundos"},
	"difficulty":          {"Mundos", "/mundos"},
	"allow-nether":        {"Mundos", "/mundos"},
	"white-list":          {"Jugadores", "/jugadores"},
	"enforce-whitelist":   {"Jugadores", "/jugadores"},
	"max-players":         {"Jugadores", "/jugadores"},
	"online-mode":         {"Red", "/red"},
	"server-port":         {"Red", "/red"},
	"enable-rcon":         {"Consola", "/consola"},
}

// fileNotes: lo que conviene saber al abrir el archivo.
func (m *Manager) fileNotes(ctx context.Context, s *Server, rel string) []Effect {
	var out []Effect
	low := strings.ToLower(rel)
	switch {
	case low == "ops.json" || low == "banned-players.json" || low == "banned-ips.json" || low == "whitelist.json":
		out = append(out, Effect{Level: "info", Module: "Jugadores", To: "/jugadores", Text: "El servidor lo tiene en memoria y lo reescribe al guardar: si está encendido, conviene cambiarlo desde Jugadores."})
	case low == "velocity.toml" || (s.Kind == "proxy" && low == "config.yml"):
		out = append(out, Effect{Level: "info", Module: "Red", To: "/red", Text: "La lista de servidores la arma el panel desde Red; lo que cambies en [servers] aquí se pisa la próxima vez que cambies algo en Red."})
	}
	return out
}

func (m *Manager) applyEffects(ctx context.Context, s *Server, rel, old, cur string, online bool) []Effect {
	out := []Effect{}
	low := strings.ToLower(rel)
	when := "Se aplica al reiniciar."
	lvl := "restart"
	if !online {
		when, lvl = "Se aplica al encender.", "info"
	}
	add := func(e Effect) { out = append(out, e) }
	switch {
	case low == "server.properties":
		a, b := propsMap(old), propsMap(cur)
		var changed []string
		mods := map[string]bool{}
		for k, v := range b {
			if a[k] != v {
				changed = append(changed, k)
			}
		}
		for k := range a {
			if _, ok := b[k]; !ok {
				changed = append(changed, k)
			}
		}
		sort.Strings(changed)
		for _, k := range changed {
			if md, ok := propModules[k]; ok && !mods[md[0]] {
				mods[md[0]] = true
				add(Effect{Level: "info", Module: md[0], To: md[1], Text: fmt.Sprintf("%s lo usa: %s se ve allí.", md[0], strings.Join(filterMod(changed, md[0]), ", "))})
			}
		}
		if p, err := strconv.Atoi(b["server-port"]); err == nil && a["server-port"] != b["server-port"] && p > 0 && p < 65536 {
			s.Port = p
			if err := m.Reg.Save(ctx, s); err == nil {
				add(Effect{Level: "applied", Module: "Red", To: "/red", Text: fmt.Sprintf("El panel ahora usa el puerto %d para este servidor.", p)})
			}
			for _, px := range m.proxiesOf(ctx, s.ID) {
				add(Effect{Level: "warn", Module: "Red", To: "/red", Text: fmt.Sprintf("%s apunta al puerto viejo: quita y vuelve a agregar este servidor en Red.", px)})
			}
		}
		if len(changed) > 0 {
			add(Effect{Level: lvl, Text: when})
		}
	case low == "whitelist.json":
		if online {
			if err := Send(s.Dir, "whitelist reload"); err == nil {
				add(Effect{Level: "applied", Module: "Jugadores", To: "/jugadores", Text: "Se aplicó con whitelist reload."})
				break
			}
		}
		add(Effect{Level: lvl, Module: "Jugadores", To: "/jugadores", Text: when})
	case low == "ops.json" || low == "banned-players.json" || low == "banned-ips.json":
		add(Effect{Level: lvl, Module: "Jugadores", To: "/jugadores", Text: when + " Si el servidor guarda antes, puede pisar el cambio."})
	case low == "velocity.toml":
		a, b := tomlBind(old), tomlBind(cur)
		if b != 0 && a != b {
			s.Port = b
			if err := m.Reg.Save(ctx, s); err == nil {
				add(Effect{Level: "applied", Module: "Red", To: "/red", Text: fmt.Sprintf("El panel ahora usa el puerto %d para este proxy.", b)})
			}
		}
		if online {
			add(Effect{Level: "restart", Text: "Velocity puede recargarlo sin reiniciar (el puerto sí necesita reinicio).", Cmd: "velocity reload"})
		} else {
			add(Effect{Level: "info", Text: "Se aplica al encender."})
		}
	case s.Kind == "proxy" && low == "config.yml":
		add(Effect{Level: lvl, Module: "Red", To: "/red", Text: when})
	case low == "bukkit.yml":
		if strings.Contains(old, "world-container") || strings.Contains(cur, "world-container") {
			add(Effect{Level: "info", Module: "Mundos", To: "/mundos", Text: "world-container cambia dónde busca los mundos Mundos y Respaldos."})
		}
		add(Effect{Level: lvl, Text: when})
	case low == "spigot.yml" || strings.HasPrefix(low, "config/paper-global") || low == "paper.yml":
		if strings.Contains(cur, "bungeecord") || strings.Contains(cur, "velocity") {
			add(Effect{Level: "info", Module: "Red", To: "/red", Text: "El reenvío del proxy (bungeecord / velocity) lo usa la página Red."})
		}
		add(Effect{Level: lvl, Text: when})
	case low == "eula.txt":
		add(Effect{Level: lvl, Text: when})
	case strings.HasPrefix(low, "plugins/"):
		// Archivos de plugins: muchos tienen su propio comando de recarga y no todo lo que hay ahí es
		// configuración. Solo un .jar obliga a reiniciar, y eso se avisa al subirlo, renombrarlo o pegarlo.
	case strings.HasPrefix(low, "config/") || strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml") || strings.HasSuffix(low, ".toml") || strings.HasSuffix(low, ".properties") || strings.HasSuffix(low, ".json") || strings.HasSuffix(low, ".conf"):
		add(Effect{Level: lvl, Text: when})
	}
	return out
}

func filterMod(keys []string, mod string) []string {
	var out []string
	for _, k := range keys {
		if propModules[k][0] == mod {
			out = append(out, k)
		}
	}
	return out
}

func tomlBind(t string) int {
	for _, l := range strings.Split(t, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "bind") {
			continue
		}
		_, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if i := strings.LastIndexByte(v, ':'); i >= 0 {
			if p, err := strconv.Atoi(v[i+1:]); err == nil {
				return p
			}
		}
	}
	return 0
}

func (m *Manager) proxiesOf(ctx context.Context, id string) []string {
	list, _ := m.Reg.List(ctx)
	var out []string
	for _, x := range list {
		if x.Kind != "proxy" {
			continue
		}
		if n, ok := readNet(x.Meta); ok {
			b, _ := json.Marshal(n)
			if strings.Contains(string(b), `"`+id+`"`) {
				out = append(out, x.Name)
			}
		}
	}
	return out
}

/* ---------- Cambios que esperan reinicio ---------- */

func (m *Manager) noteChange(id, rel string, effects []Effect) {
	need := false
	for _, e := range effects {
		if e.Level == "restart" {
			need = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fileChanges == nil {
		m.fileChanges = map[string]map[string]int64{}
	}
	if m.fileChanges[id] == nil {
		m.fileChanges[id] = map[string]int64{}
	}
	if need {
		m.fileChanges[id][rel] = time.Now().UnixMilli()
	} else {
		delete(m.fileChanges[id], rel)
	}
}

func (m *Manager) pendingFiles(id string, since int64, state string) []string {
	out := []string{}
	if state == "offline" {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for p, at := range m.fileChanges[id] {
		if at > since {
			out = append(out, p)
		} else {
			delete(m.fileChanges[id], p)
		}
	}
	sort.Strings(out)
	return out
}
