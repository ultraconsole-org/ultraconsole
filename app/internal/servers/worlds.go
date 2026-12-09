package servers

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"ultraconsole/internal/mc"
)

// Mundos de un servidor tal como están en disco.
//
// Cómo se detectan:
//   - Toda carpeta con level.dat dentro de la carpeta de mundos (la del servidor, o settings.world-container de bukkit.yml).
//   - Cada carpeta puede tener varias dimensiones: la raíz (region/), DIM-1 (Nether), DIM1 (End)
//     y dimensions/<espacio>/<nombre> (dimensiones de datapacks y el formato nuevo).
//   - Paper/Spigot separan world, world_nether y world_the_end; el vanilla guarda todo dentro de world.
//   - El Nether y el End del vanilla no existen hasta que alguien entra por un portal: se muestran como "sin generar".
//   - Cargado: los tres del nivel principal cuando el servidor está encendido; otros solo si Multiverse los lista.

type WorldBorder struct {
	Size float64 `json:"size"`
	X    float64 `json:"x"`
	Z    float64 `json:"z"`
}

type WorldInfo struct {
	ID         string            `json:"id"`     // ruta relativa a la carpeta del servidor de la dimensión
	Folder     string            `json:"folder"` // carpeta con level.dat (relativa)
	Name       string            `json:"name"`
	Dim        string            `json:"dim"` // overworld, the_nether, the_end, custom
	Key        string            `json:"key"` // para `execute in`
	Main       bool              `json:"main"`
	Loaded     string            `json:"loaded"` // main, plugin, no
	Generated  bool              `json:"generated"`
	SizeB      int64             `json:"size"`
	Chunks     int               `json:"chunks"`
	Seed       string            `json:"seed,omitempty"`
	Spawn      []int             `json:"spawn,omitempty"`
	Difficulty string            `json:"difficulty,omitempty"`
	Rules      map[string]string `json:"rules"`
	Border     *WorldBorder      `json:"border,omitempty"`
	Saved      int64             `json:"saved,omitempty"` // ms
	Players    int               `json:"players"`
}

type WorldsView struct {
	Level    string      `json:"level"`
	View     int         `json:"viewDistance"`
	Worlds   []WorldInfo `json:"worlds"`
	Multiver bool        `json:"multiverse"`
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

// regionStats cuenta los chunks generados leyendo la tabla de 4 KB al inicio de cada .mca.
func regionStats(dir string) (chunks int, found bool) {
	ents, _ := os.ReadDir(filepath.Join(dir, "region"))
	head := make([]byte, 4096)
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".mca") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, "region", e.Name()))
		if err != nil {
			continue
		}
		n, _ := io.ReadFull(f, head)
		f.Close()
		found = true
		for i := 0; i+4 <= n; i += 4 {
			if binary.BigEndian.Uint32(head[i:]) != 0 {
				chunks++
			}
		}
	}
	return
}

// dimSize suma lo que pesa una dimensión; en la raíz no cuenta las otras dimensiones que viven dentro.
func dimSize(dir string, root bool) int64 {
	var total int64
	deadline := time.Now().Add(3 * time.Second)
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || time.Now().After(deadline) {
			return filepath.SkipDir
		}
		if d.IsDir() && root && p != dir {
			n := d.Name()
			if filepath.Dir(p) == dir && (n == "DIM-1" || n == "DIM1" || n == "dimensions") {
				return filepath.SkipDir
			}
		}
		if !d.IsDir() {
			if i, err := d.Info(); err == nil {
				total += i.Size()
			}
		}
		return nil
	})
	return total
}

func multiverseWorlds(dir string) (map[string]bool, bool) {
	out := map[string]bool{}
	found := false
	for _, f := range []string{"plugins/Multiverse-Core/worlds.yml", "plugins/Multiverse-Core/worlds2.yml"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		found = true
		// Claves de segundo nivel (bajo "worlds:") o de primer nivel en el formato nuevo.
		for _, l := range strings.Split(string(b), "\n") {
			t := strings.TrimRight(l, " \r")
			if !strings.HasSuffix(t, ":") || strings.HasPrefix(strings.TrimSpace(t), "#") {
				continue
			}
			ind := len(t) - len(strings.TrimLeft(t, " "))
			if ind <= 2 {
				k := strings.Trim(strings.TrimSpace(strings.TrimSuffix(t, ":")), `"'`)
				if k != "worlds" && k != "" {
					out[k] = true
				}
			}
		}
	}
	return out, found
}

var diffNames = map[int64]string{0: "peaceful", 1: "easy", 2: "normal", 3: "hard"}

// readLevel saca de level.dat la semilla, el spawn, la dificultad, las reglas y el borde (formatos viejos y nuevos).
func readLevel(w *WorldInfo, folder string) {
	path := filepath.Join(folder, "level.dat")
	if st, err := os.Stat(path); err == nil {
		w.Saved = st.ModTime().UnixMilli()
	}
	root, err := mc.ReadNBTFile(path)
	if err != nil {
		return
	}
	data, _ := root["Data"].(map[string]any)
	if data == nil {
		return
	}
	if v, ok := mc.NBTInt(mc.NBTPath(data, "WorldGenSettings", "seed")); ok {
		w.Seed = fmt.Sprint(v)
	} else if v, ok := mc.NBTInt(data["RandomSeed"]); ok {
		w.Seed = fmt.Sprint(v)
	}
	x, okx := mc.NBTInt(data["SpawnX"])
	y, _ := mc.NBTInt(data["SpawnY"])
	z, okz := mc.NBTInt(data["SpawnZ"])
	if okx && okz {
		w.Spawn = []int{int(x), int(y), int(z)}
	} else if pos, ok := mc.NBTPath(data, "spawn", "pos").([]int64); ok && len(pos) == 3 {
		w.Spawn = []int{int(pos[0]), int(pos[1]), int(pos[2])}
	}
	if v, ok := mc.NBTInt(data["Difficulty"]); ok {
		w.Difficulty = diffNames[v]
	} else if s, ok := mc.NBTPath(data, "difficulty_settings", "difficulty").(string); ok {
		w.Difficulty = s
	}
	for _, k := range []string{"GameRules", "game_rules", "gamerules"} {
		if rules, ok := data[k].(map[string]any); ok {
			for rk, rv := range rules {
				switch v := rv.(type) {
				case string:
					w.Rules[strings.TrimPrefix(rk, "minecraft:")] = v
				case int8:
					w.Rules[strings.TrimPrefix(rk, "minecraft:")] = fmt.Sprint(v != 0)
				default:
					if n, ok := mc.NBTInt(v); ok {
						w.Rules[strings.TrimPrefix(rk, "minecraft:")] = fmt.Sprint(n)
					}
				}
			}
			break
		}
	}
	if size, ok := mc.NBTFloat(data["BorderSize"]); ok {
		bx, _ := mc.NBTFloat(data["BorderCenterX"])
		bz, _ := mc.NBTFloat(data["BorderCenterZ"])
		w.Border = &WorldBorder{Size: size, X: bx, Z: bz}
	} else if b, ok := data["world_border"].(map[string]any); ok {
		size, _ := mc.NBTFloat(b["size"])
		bx, _ := mc.NBTFloat(b["center_x"])
		bz, _ := mc.NBTFloat(b["center_z"])
		w.Border = &WorldBorder{Size: size, X: bx, Z: bz}
	}
}

func (m *Manager) Worlds(ctx context.Context, id string) (*WorldsView, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Kind != "server" {
		return nil, bad("kind", "Un proxy no tiene mundos.")
	}
	v, _ := m.View(ctx, id)
	online := v != nil && v.State == "online"
	p, _ := mc.ReadProps(filepath.Join(s.Dir, "server.properties"))
	level, view := "world", 10
	if p != nil {
		level = p.Value("level-name", "world")
		fmt.Sscan(p.Value("view-distance", "10"), &view)
	}
	base := worldBase(s.Dir)
	rel := func(abs string) string {
		r, err := filepath.Rel(s.Dir, abs)
		if err != nil {
			return abs
		}
		return filepath.ToSlash(r)
	}
	mv, hasMV := multiverseWorlds(s.Dir)
	bukkit := isDir(filepath.Join(base, level+"_nether")) || isDir(filepath.Join(base, level+"_the_end")) || exists(filepath.Join(s.Dir, "bukkit.yml"))

	// Jugadores conectados por dimensión, según lo último que guardó el servidor.
	perDim := map[string]int{}
	if online && v != nil && len(v.Names) > 0 {
		if pv, err := m.Players(ctx, id); err == nil {
			for _, pl := range pv.Players {
				for _, n := range v.Names {
					if strings.EqualFold(n, pl.Name) && pl.Dim != "" {
						perDim[pl.Dim]++
					}
				}
			}
		}
	}

	out := &WorldsView{Level: level, View: view, Worlds: []WorldInfo{}, Multiver: hasMV}
	add := func(w WorldInfo, dimDir string, root bool) {
		w.ID = rel(dimDir)
		if w.Rules == nil {
			w.Rules = map[string]string{}
		}
		w.Rules = copyRules(w.Rules)
		readDimData(&w, dimDir)
		w.Chunks, w.Generated = regionStats(dimDir)
		if isDir(dimDir) {
			w.SizeB = dimSize(dimDir, root)
		}
		w.Players = perDim[w.Key]
		out.Worlds = append(out.Worlds, w)
	}

	ents, _ := os.ReadDir(base)
	var folders []string
	for _, e := range ents {
		if e.IsDir() && exists(filepath.Join(base, e.Name(), "level.dat")) {
			folders = append(folders, e.Name())
		}
	}
	// Primero el nivel principal y sus dimensiones; luego el resto por nombre.
	rank := func(n string) int {
		switch n {
		case level:
			return 0
		case level + "_nether":
			return 1
		case level + "_the_end":
			return 2
		}
		return 3
	}
	sort.Slice(folders, func(i, j int) bool {
		if rank(folders[i]) != rank(folders[j]) {
			return rank(folders[i]) < rank(folders[j])
		}
		return folders[i] < folders[j]
	})
	if !exists(filepath.Join(base, level, "level.dat")) {
		// Todavía no arrancó nunca: el mundo principal aparece sin generar.
		add(WorldInfo{Folder: rel(filepath.Join(base, level)), Name: level, Dim: "overworld", Key: "minecraft:overworld", Main: true, Loaded: loadedIf(online, "main")}, filepath.Join(base, level), true)
	}

	for _, f := range folders {
		folder := filepath.Join(base, f)
		isMain := f == level || (bukkit && (f == level+"_nether" || f == level+"_the_end"))
		loaded := "no"
		if isMain {
			loaded = loadedIf(online, "main")
		} else if mv[f] {
			loaded = loadedIf(online, "plugin")
		}
		key := "minecraft:" + strings.ToLower(f)
		lw := WorldInfo{Folder: rel(folder), Main: isMain, Loaded: loaded, Rules: map[string]string{}}
		readLevel(&lw, folder)

		hasRoot := isDir(filepath.Join(folder, "region")) || isDir(filepath.Join(folder, "entities"))
		nether, end := filepath.Join(folder, "DIM-1"), filepath.Join(folder, "DIM1")
		hasNether, hasEnd := isDir(nether), isDir(end)

		switch {
		case f == level:
			w := lw
			w.Name, w.Dim, w.Key = f, "overworld", "minecraft:overworld"
			add(w, folder, true)
			if !bukkit {
				// Vanilla (formato viejo): el Nether y el End viven dentro del mundo y solo se muestran si ya existen.
				if hasNether {
					w := lw
					w.Name, w.Dim, w.Key = f+" · Nether", "the_nether", "minecraft:the_nether"
					add(w, nether, false)
				}
				if hasEnd {
					w := lw
					w.Name, w.Dim, w.Key = f+" · End", "the_end", "minecraft:the_end"
					add(w, end, false)
				}
			}
		case bukkit && f == level+"_nether":
			w := lw
			w.Name, w.Dim, w.Key = f, "the_nether", "minecraft:the_nether"
			add(w, nether, false)
		case bukkit && f == level+"_the_end":
			w := lw
			w.Name, w.Dim, w.Key = f, "the_end", "minecraft:the_end"
			add(w, end, false)
		default:
			// Mundo extra (Multiverse u otro): su tipo sale de dónde tiene las regiones.
			w := lw
			w.Name, w.Key = f, key
			switch {
			case hasRoot || (!hasNether && !hasEnd):
				w.Dim = "overworld"
				add(w, folder, true)
			case hasNether:
				w.Dim = "the_nether"
				add(w, nether, false)
			default:
				w.Dim = "the_end"
				add(w, end, false)
			}
		}
		// Dimensiones de datapacks (y el formato de carpetas nuevo): dimensions/<espacio>/<nombre>.
		nss, _ := os.ReadDir(filepath.Join(folder, "dimensions"))
		for _, ns := range nss {
			if !ns.IsDir() {
				continue
			}
			ds, _ := os.ReadDir(filepath.Join(folder, "dimensions", ns.Name()))
			for _, d := range ds {
				if !d.IsDir() {
					continue
				}
				k := ns.Name() + ":" + d.Name()
				dim := "custom"
				switch k {
				case "minecraft:overworld":
					dim = "overworld"
				case "minecraft:the_nether":
					dim = "the_nether"
				case "minecraft:the_end":
					dim = "the_end"
				}
				// Si el formato nuevo ya trae la dimensión que se agregó arriba, se reemplaza por la real.
				dd := filepath.Join(folder, "dimensions", ns.Name(), d.Name())
				replaced := false
				for i := range out.Worlds {
					// La entrada de la raíz de un mundo extra (minecraft:<carpeta>) es su overworld en el formato nuevo:
					// se reemplaza por dimensions/minecraft/overworld en vez de aparecer dos veces.
					rootOf := k == "minecraft:overworld" && out.Worlds[i].ID == lw.Folder && out.Worlds[i].Dim == "overworld"
					if out.Worlds[i].Folder == lw.Folder && (out.Worlds[i].Key == k || rootOf) {
						w := out.Worlds[i]
						out.Worlds = append(out.Worlds[:i], out.Worlds[i+1:]...)
						add(w, dd, false)
						replaced = true
						break
					}
				}
				if !replaced {
					w := lw
					label := map[string]string{"the_nether": "Nether", "the_end": "End"}[d.Name()]
					if label == "" || ns.Name() != "minecraft" {
						label = d.Name()
					}
					w.Name, w.Dim, w.Key = f+" · "+label, dim, k
					add(w, dd, false)
				}
			}
		}
	}
	m.overlayPending(s, out)
	return out, nil
}

func loadedIf(online bool, how string) string {
	if online {
		return how
	}
	return "no"
}

/* ---------- Acciones ---------- */

// worldDir valida la ruta que manda la interfaz: tiene que ser uno de los mundos detectados.
func (m *Manager) worldEntry(ctx context.Context, s *Server, id string) (*WorldInfo, error) {
	wv, err := m.Worlds(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	for i := range wv.Worlds {
		if wv.Worlds[i].ID == id {
			return &wv.Worlds[i], nil
		}
	}
	return nil, bad("world", "Ese mundo no existe.")
}

// flushSaves: con el servidor encendido se pausa el guardado y se fuerza a disco antes de copiar.
func (m *Manager) flushSaves(s *Server, online bool) func() {
	if !online {
		return func() {}
	}
	return m.holdSaves(s)
}

func zipDir(w io.Writer, src, prefix string) error {
	z := zip.NewWriter(w)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		r, _ := filepath.Rel(src, p)
		if d.IsDir() || d.Name() == "session.lock" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		info, _ := d.Info()
		h, _ := zip.FileInfoHeader(info)
		h.Name = prefix + "/" + filepath.ToSlash(r)
		h.Method = zip.Deflate
		wr, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = io.Copy(wr, f)
		return err
	})
	if err != nil {
		z.Close()
		return err
	}
	return z.Close()
}

// WorldZip prepara la descarga de la carpeta del mundo (con todas sus dimensiones): da el nombre y quién escribe el zip.
func (m *Manager) WorldZip(ctx context.Context, id, world string) (string, func(io.Writer) error, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return "", nil, err
	}
	e, err := m.worldEntry(ctx, s, world)
	if err != nil {
		return "", nil, err
	}
	folder := filepath.Join(s.Dir, filepath.FromSlash(e.Folder))
	v, _ := m.View(ctx, id)
	online := v != nil && v.State == "online"
	return filepath.Base(folder), func(w io.Writer) error {
		done := m.flushSaves(s, online)
		defer done()
		return zipDir(w, folder, filepath.Base(folder))
	}, nil
}

func (m *Manager) backupDir(id string) string { return filepath.Join(m.Cfg.DataDir, "backups", id) }

// BackupWorld guarda un zip del mundo en data_dir/backups/<servidor>/.
func (m *Manager) BackupWorld(ctx context.Context, id, world, by string) (string, int64, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return "", 0, err
	}
	e, err := m.worldEntry(ctx, s, world)
	if err != nil {
		return "", 0, err
	}
	return m.backupFolder(ctx, s, filepath.Join(s.Dir, filepath.FromSlash(e.Folder)), by)
}

func (m *Manager) backupFolder(ctx context.Context, s *Server, folder, by string) (string, int64, error) {
	dir := m.backupDir(s.ID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, err
	}
	name := fmt.Sprintf("%s-%s.zip", filepath.Base(folder), time.Now().Format("2006-01-02_15-04-05"))
	p := filepath.Join(dir, name)
	f, err := os.OpenFile(p+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return "", 0, err
	}
	v, _ := m.View(ctx, s.ID)
	done := m.flushSaves(s, v != nil && v.State == "online")
	err = zipDir(f, folder, filepath.Base(folder))
	done()
	f.Close()
	if err != nil {
		os.Remove(p + ".part")
		return "", 0, err
	}
	if err := os.Rename(p+".part", p); err != nil {
		return "", 0, err
	}
	st, _ := os.Stat(p)
	m.Audit(by, "world.backup", s.Name, name)
	return p, st.Size(), nil
}

// RegenerateWorld respalda, apaga, borra el terreno de esa dimensión (region, entities, poi) y vuelve a encender.
// level.dat se queda: la semilla es la misma, el terreno vuelve a como se generó.
func (m *Manager) RegenerateWorld(ctx context.Context, id, world, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Control != "manage" {
		return ErrObserved
	}
	e, err := m.worldEntry(ctx, s, world)
	if err != nil {
		return err
	}
	m.setBusy(id, true)
	go func() {
		defer m.setBusy(id, false)
		defer m.exclusive(id, func() {})()
		ctx := context.Background()
		if _, _, err := m.backupFolder(ctx, s, filepath.Join(s.Dir, filepath.FromSlash(e.Folder)), by); err != nil {
			m.Log.Warn("regenerar: respaldo", "servidor", s.Name, "error", err)
			return
		}
		v, _ := m.View(ctx, id)
		wasOn := v != nil && v.State != "offline"
		if wasOn {
			m.Units.Stop(ctx, id)
			for i := 0; i < 120; i++ {
				time.Sleep(time.Second)
				if v, _ := m.View(ctx, id); v != nil && v.State == "offline" {
					break
				}
			}
		}
		dim := filepath.Join(s.Dir, filepath.FromSlash(e.ID))
		for _, sub := range []string{"region", "entities", "poi"} {
			os.RemoveAll(filepath.Join(dim, sub))
		}
		m.Audit(by, "world.regenerate", s.Name, e.Name)
		if wasOn {
			m.Units.Start(ctx, id)
		}
	}()
	return nil
}

// ImportWorld descomprime un .zip subido como carpeta nueva junto a los demás mundos.
func (m *Manager) ImportWorld(ctx context.Context, id, upload, name, by string) (string, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\.:`) || len(name) > 48 {
		return "", bad("name", "Usa letras, números, - o _ para el nombre de la carpeta.")
	}
	dest := filepath.Join(worldBase(s.Dir), name)
	if _, err := os.Stat(dest); err == nil {
		return "", bad("name", "Ya hay una carpeta llamada %s.", name)
	}
	src, err := m.uploadPath(upload, ".zip")
	if err != nil {
		return "", bad("upload", "No se encontró el archivo subido.")
	}
	if _, err := extractWorld(src, dest); err != nil {
		os.RemoveAll(dest)
		return "", err
	}
	os.Remove(src)
	m.Audit(by, "world.import", s.Name, name)
	return name, nil
}

// SetProperty cambia una clave de server.properties que el panel deja tocar desde Mundos.
func (m *Manager) SetProperty(ctx context.Context, id, key, val, by string) error {
	allowed := map[string]bool{"view-distance": true, "simulation-distance": true, "difficulty": true, "white-list": true, "enforce-whitelist": true}
	if !allowed[key] || strings.ContainsAny(val, "\r\n") {
		return bad("key", "Esa opción no se puede cambiar desde aquí.")
	}
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	path := filepath.Join(s.Dir, "server.properties")
	p, err := mc.ReadProps(path)
	if err != nil {
		return err
	}
	p.Set(key, val)
	if err := p.Write(path); err != nil {
		return err
	}
	m.Audit(by, "server.property", s.Name, key+"="+val)
	return nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func copyRules(r map[string]string) map[string]string {
	out := make(map[string]string, len(r))
	for k, v := range r {
		out[k] = v
	}
	return out
}

// readDimData: desde 26.x cada dimensión guarda aparte sus reglas, su borde y la semilla
// (dimensions/<espacio>/<nombre>/data/minecraft/*.dat, todo bajo el compuesto "data").
func readDimData(w *WorldInfo, dimDir string) {
	base := filepath.Join(dimDir, "data", "minecraft")
	if root, err := mc.ReadNBTFile(filepath.Join(base, "game_rules.dat")); err == nil {
		if data, ok := root["data"].(map[string]any); ok {
			w.Rules = map[string]string{}
			for rk, rv := range data {
				k := strings.TrimPrefix(rk, "minecraft:")
				switch v := rv.(type) {
				case string:
					w.Rules[k] = v
				case int8:
					w.Rules[k] = fmt.Sprint(v != 0)
				default:
					if n, ok := mc.NBTInt(v); ok {
						w.Rules[k] = fmt.Sprint(n)
					}
				}
			}
		}
	}
	if root, err := mc.ReadNBTFile(filepath.Join(base, "world_border.dat")); err == nil {
		if data, ok := root["data"].(map[string]any); ok {
			size, _ := mc.NBTFloat(data["size"])
			x, _ := mc.NBTFloat(data["center_x"])
			z, _ := mc.NBTFloat(data["center_z"])
			if size > 0 {
				w.Border = &WorldBorder{Size: size, X: x, Z: z}
			}
		}
	}
	if root, err := mc.ReadNBTFile(filepath.Join(base, "world_gen_settings.dat")); err == nil {
		if v, ok := mc.NBTInt(mc.NBTPath(root, "data", "seed")); ok {
			w.Seed = fmt.Sprint(v)
		}
	}
}

/* ---------- Cambios en vivo ----------
   Minecraft aplica las reglas, el borde, la dificultad y el spawn al momento, pero no los escribe a disco
   hasta el siguiente guardado. Mientras tanto el panel recuerda lo que se pidió y lo muestra encima de lo leído;
   cuando el archivo es más nuevo que el cambio, manda el archivo. */

type pendingVal struct {
	V  any   `json:"v"`
	At int64 `json:"at"`
}

// worldPending: entrada (ID del mundo) → campo ("rule:<nombre>", "border", "difficulty", "spawn") → valor.
func worldPending(meta json.RawMessage) map[string]map[string]pendingVal {
	var m struct {
		P map[string]map[string]pendingVal `json:"worldPending"`
	}
	json.Unmarshal(meta, &m)
	if m.P == nil {
		return map[string]map[string]pendingVal{}
	}
	return m.P
}

func mtimeMs(p string) int64 {
	if st, err := os.Stat(p); err == nil {
		return st.ModTime().UnixMilli()
	}
	return 0
}

// sourceOf: archivo de donde sale cada campo (formato 26.x primero, luego level.dat).
func sourceOf(dir string, w *WorldInfo, field string) string {
	dim := filepath.Join(dir, filepath.FromSlash(w.ID), "data", "minecraft")
	level := filepath.Join(dir, filepath.FromSlash(w.Folder), "level.dat")
	switch {
	case strings.HasPrefix(field, "rule:") && exists(filepath.Join(dim, "game_rules.dat")):
		return filepath.Join(dim, "game_rules.dat")
	case field == "border" && exists(filepath.Join(dim, "world_border.dat")):
		return filepath.Join(dim, "world_border.dat")
	}
	return level
}

func (m *Manager) overlayPending(s *Server, out *WorldsView) {
	pend := worldPending(s.Meta)
	for i := range out.Worlds {
		w := &out.Worlds[i]
		for field, pv := range pend[w.ID] {
			if mtimeMs(sourceOf(s.Dir, w, field)) > pv.At {
				continue // el servidor ya guardó: lo del archivo es lo real
			}
			switch {
			case strings.HasPrefix(field, "rule:"):
				w.Rules[strings.TrimPrefix(field, "rule:")] = fmt.Sprint(pv.V)
			case field == "difficulty":
				w.Difficulty = fmt.Sprint(pv.V)
			case field == "border":
				if b, ok := pv.V.(map[string]any); ok {
					bd := WorldBorder{}
					bd.Size, _ = b["size"].(float64)
					bd.X, _ = b["x"].(float64)
					bd.Z, _ = b["z"].(float64)
					w.Border = &bd
				}
			case field == "spawn":
				if a, ok := pv.V.([]any); ok && len(a) == 3 {
					sp := make([]int, 3)
					for j, c := range a {
						f, _ := c.(float64)
						sp[j] = int(f)
					}
					w.Spawn = sp
				}
			}
		}
	}
}

type WorldApply struct {
	World      string       `json:"world"`
	Rule       string       `json:"rule"`
	Value      string       `json:"value"`
	Border     *WorldBorder `json:"border"`
	Secs       int          `json:"secs"`
	Difficulty string       `json:"difficulty"`
	Spawn      []int        `json:"spawn"`
}

var ruleName = regexp.MustCompile(`^[a-z0-9_:]{1,64}$|^[a-zA-Z]{1,64}$`)
var ruleValue = regexp.MustCompile(`^(true|false|-?\d{1,10})$`)

// ApplyWorld manda el cambio a la consola y lo anota hasta que el servidor lo guarde.
func (m *Manager) ApplyWorld(ctx context.Context, id string, req WorldApply, by string) error {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Control != "manage" {
		return ErrObserved
	}
	if v, _ := m.View(ctx, id); v == nil || v.State != "online" {
		return bad("state", "El servidor está apagado")
	}
	e, err := m.worldEntry(ctx, s, req.World)
	if err != nil {
		return err
	}
	in := func(cmd string) string {
		if e.Key == "minecraft:overworld" {
			return cmd
		}
		return "execute in " + e.Key + " run " + cmd
	}
	var cmds []string
	fields := map[string]pendingVal{}
	now := time.Now().UnixMilli()
	switch {
	case req.Rule != "":
		if !ruleName.MatchString(req.Rule) || !ruleValue.MatchString(req.Value) {
			return bad("rule", "Regla o valor no válido.")
		}
		cmds = append(cmds, in("gamerule "+req.Rule+" "+req.Value))
		var v any = req.Value
		fields["rule:"+req.Rule] = pendingVal{V: v, At: now}
	case req.Border != nil:
		b := req.Border
		if b.Size < 1 || b.Size > 59999968 {
			return bad("border", "Tamaño de borde no válido.")
		}
		cmds = append(cmds, in(fmt.Sprintf("worldborder center %d %d", int(b.X), int(b.Z))))
		if req.Secs < 0 || req.Secs > 30*24*3600 {
			return bad("secs", "La transición puede durar hasta 30 días.")
		}
		set := fmt.Sprintf("worldborder set %d", int(b.Size))
		if req.Secs > 0 {
			set += fmt.Sprintf(" %d", req.Secs)
		}
		cmds = append(cmds, in(set))
		fields["border"] = pendingVal{V: map[string]any{"size": b.Size, "x": b.X, "z": b.Z}, At: now}
	case req.Difficulty != "":
		if _, ok := map[string]bool{"peaceful": true, "easy": true, "normal": true, "hard": true}[req.Difficulty]; !ok {
			return bad("difficulty", "Dificultad no válida.")
		}
		cmds = append(cmds, "difficulty "+req.Difficulty)
		fields["difficulty"] = pendingVal{V: req.Difficulty, At: now}
	case len(req.Spawn) == 3:
		cmds = append(cmds, in(fmt.Sprintf("setworldspawn %d %d %d", req.Spawn[0], req.Spawn[1], req.Spawn[2])))
		fields["spawn"] = pendingVal{V: []any{float64(req.Spawn[0]), float64(req.Spawn[1]), float64(req.Spawn[2])}, At: now}
	default:
		return bad("world", "No hay nada que aplicar.")
	}
	for _, c := range cmds {
		if err := Send(s.Dir, c); err != nil {
			return err
		}
	}
	// Se guarda en el registro (se relee para no pisar otro cambio hecho mientras tanto).
	cur, err := m.Reg.Get(ctx, id)
	if err != nil {
		return err
	}
	pend := worldPending(cur.Meta)
	if pend[e.ID] == nil {
		pend[e.ID] = map[string]pendingVal{}
	}
	for k, v := range fields {
		pend[e.ID][k] = v
	}
	// Se limpia lo que el servidor ya guardó.
	if wv, err := m.Worlds(ctx, id); err == nil {
		byID := map[string]*WorldInfo{}
		for i := range wv.Worlds {
			byID[wv.Worlds[i].ID] = &wv.Worlds[i]
		}
		for wid, fs := range pend {
			w := byID[wid]
			for k, v := range fs {
				if w == nil || mtimeMs(sourceOf(s.Dir, w, k)) > v.At {
					delete(fs, k)
				}
			}
			if len(fs) == 0 {
				delete(pend, wid)
			}
		}
	}
	cur.Meta = MergeMeta(cur.Meta, map[string]any{"worldPending": pend})
	if err := m.Reg.Save(ctx, cur); err != nil {
		return err
	}
	m.Audit(by, "world.apply", s.Name, strings.Join(cmds, " · "))
	return nil
}
