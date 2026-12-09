package servers

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ultraconsole/internal/mc"
)

// Actualizaciones de plugins. Primero Modrinth por la huella (sha1) del .jar: si el archivo salió de ahí,
// la coincidencia es exacta y ya viene filtrada por versión de Minecraft y plataforma. Lo que no está en
// Modrinth se busca por nombre exacto en Hangar y luego en SpigotMC (Spiget). Los resultados se guardan
// en data_dir/cache/plugin-updates/<servidor>.json y valen mientras el .jar no cambie.

type storedUpdate struct {
	Size   int64         `json:"size"`
	Mod    int64         `json:"mod"`
	Update *PluginUpdate `json:"update,omitempty"`
}

type updateCache struct {
	Checked int64                   `json:"checked"`
	Items   map[string]storedUpdate `json:"items"`
}

var updMu sync.Mutex

func (m *Manager) updatesFile(id string) string {
	return filepath.Join(m.Cfg.DataDir, "cache", "plugin-updates", id+".json")
}

func (m *Manager) loadPluginUpdates(id string) updateCache {
	updMu.Lock()
	defer updMu.Unlock()
	c := updateCache{Items: map[string]storedUpdate{}}
	if b, err := os.ReadFile(m.updatesFile(id)); err == nil {
		json.Unmarshal(b, &c)
	}
	if c.Items == nil {
		c.Items = map[string]storedUpdate{}
	}
	return c
}

func (m *Manager) savePluginUpdates(id string, c updateCache) {
	updMu.Lock()
	defer updMu.Unlock()
	p := m.updatesFile(id)
	os.MkdirAll(filepath.Dir(p), 0o750)
	b, _ := json.MarshalIndent(c, "", "  ")
	os.WriteFile(p+".tmp", b, 0o640)
	os.Rename(p+".tmp", p)
}

var apiClient = &http.Client{Timeout: 20 * time.Second}

func apiJSON(ctx context.Context, method, u string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", mc.UserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := apiClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return res.StatusCode, nil
	}
	return 200, json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out)
}

// pluginNewer: ¿latest es más nueva que cur? Con números se comparan; si no se pueden leer, basta con que sean distintas.
func pluginNewer(latest, cur string) bool {
	norm := func(v string) string { return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V") }
	a, b := norm(latest), norm(cur)
	if a == "" || strings.EqualFold(a, b) {
		return false
	}
	if len(verNums(a)) > 0 && len(verNums(b)) > 0 {
		return mc.CompareVersions(a, b) > 0
	}
	return true
}

func verNums(v string) []int {
	var out []int
	n, digits := 0, false
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9':
			n, digits = n*10+int(r-'0'), true
		case r == '.' && digits:
			out = append(out, n)
			n, digits = 0, false
		default:
			if digits {
				out = append(out, n)
			}
			return out
		}
	}
	if digits {
		out = append(out, n)
	}
	return out
}

func sha1File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type mrVersion struct {
	ID            string `json:"id"`
	ProjectID     string `json:"project_id"`
	VersionNumber string `json:"version_number"`
	Files         []struct {
		URL      string            `json:"url"`
		Filename string            `json:"filename"`
		Primary  bool              `json:"primary"`
		Hashes   map[string]string `json:"hashes"`
	} `json:"files"`
}

func mrLoaders(platform string) []string {
	switch platform {
	case "velocity":
		return []string{"velocity"}
	case "bungee":
		return []string{"bungeecord", "waterfall"}
	}
	return []string{"paper", "purpur", "spigot", "bukkit", "folia"}
}

// CheckPluginUpdates busca versiones nuevas en segundo plano. Si ya hay una búsqueda en curso, devuelve esa.
func (m *Manager) CheckPluginUpdates(ctx context.Context, id, by string) (*Job, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r := m.Jobs.Running(id, "plugins-check"); len(r) > 0 {
		return m.Jobs.Get(r[0].ID), nil
	}
	pv, err := m.Plugins(ctx, id)
	if err != nil {
		return nil, err
	}
	if !pv.Supported {
		return nil, bad("plugins", "%s", pv.Reason)
	}
	job := m.Jobs.New("plugins-check", id, "Buscando actualizaciones")
	job.Plan(
		Stage{Key: "modrinth", Label: "Modrinth"},
		Stage{Key: "hangar", Label: "Hangar"},
		Stage{Key: "spigot", Label: "SpigotMC"},
	)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		n, err := m.runUpdateCheck(ctx, job, s, pv)
		if err != nil {
			job.Fail(err)
			return
		}
		m.Audit(by, "plugin.check", s.Name, fmt.Sprintf("%d con versión nueva", n))
		job.Finish(map[string]any{"updates": n})
	}()
	return job, nil
}

func (m *Manager) runUpdateCheck(ctx context.Context, job *Job, s *Server, pv *PluginsView) (int, error) {
	type item struct {
		p    PluginInfo
		sha1 string
		done bool
		upd  *PluginUpdate
	}
	var items []*item
	for _, p := range pv.Plugins {
		if p.Kind == "unknown" || p.Name == "" {
			continue
		}
		h, err := sha1File(filepath.Join(pluginsDir(s), p.File))
		if err != nil {
			continue
		}
		items = append(items, &item{p: p, sha1: h})
	}

	// Modrinth, por huella.
	job.Begin("modrinth", "")
	hashes := []string{}
	for _, it := range items {
		hashes = append(hashes, it.sha1)
	}
	found := 0
	if len(hashes) > 0 {
		var cur map[string]mrVersion
		code, err := apiJSON(ctx, "POST", "https://api.modrinth.com/v2/version_files", map[string]any{"hashes": hashes, "algorithm": "sha1"}, &cur)
		if err == nil && code == 200 && len(cur) > 0 {
			body := map[string]any{"hashes": keys(cur), "algorithm": "sha1", "loaders": mrLoaders(pv.Platform)}
			if pv.Platform == "bukkit" && s.Version != "" {
				body["game_versions"] = []string{s.Version}
			}
			var latest map[string]mrVersion
			code, err = apiJSON(ctx, "POST", "https://api.modrinth.com/v2/version_files/update", body, &latest)
			if err != nil || code != 200 {
				latest = nil
			}
			for _, it := range items {
				c, ok := cur[it.sha1]
				if !ok {
					continue
				}
				it.done = true
				found++
				l, ok := latest[it.sha1]
				if !ok || l.ID == c.ID || len(l.Files) == 0 {
					continue
				}
				f := l.Files[0]
				for _, x := range l.Files {
					if x.Primary {
						f = x
					}
				}
				u := &PluginUpdate{Version: l.VersionNumber, Source: "Modrinth", Page: "https://modrinth.com/project/" + l.ProjectID, Download: f.URL != "", URL: f.URL, File: f.Filename}
				if h := f.Hashes["sha512"]; h != "" {
					u.SumAlgo, u.SumHex = "sha512", h
				}
				it.upd = u
			}
		}
		if err != nil {
			job.Skip("modrinth", "No respondió")
		} else {
			job.OK("modrinth", fmt.Sprintf("%d de %d", found, len(items)))
		}
	} else {
		job.Skip("modrinth", "Sin plugins")
	}

	// Hangar, por nombre exacto.
	job.Begin("hangar", "")
	hp := map[string]string{"bukkit": "PAPER", "velocity": "VELOCITY", "bungee": "WATERFALL"}[pv.Platform]
	hFound, left := 0, 0
	for _, it := range items {
		if !it.done {
			left++
		}
	}
	i := 0
	for _, it := range items {
		if it.done || ctx.Err() != nil {
			continue
		}
		i++
		job.Detail("hangar", fmt.Sprintf("%d de %d", i, left), frac(int64(i), int64(left)))
		if u, ok := hangarLatest(ctx, it.p.Name, hp, s.Version); ok {
			it.done = true
			hFound++
			if u != nil && pluginNewer(u.Version, it.p.Version) {
				it.upd = u
			}
		}
	}
	job.OK("hangar", fmt.Sprintf("%d encontrados", hFound))

	// SpigotMC (Spiget), por nombre exacto. Velocity no publica ahí.
	job.Begin("spigot", "")
	if pv.Platform == "velocity" {
		job.Skip("spigot", "No aplica a Velocity")
	} else {
		sFound, left := 0, 0
		for _, it := range items {
			if !it.done {
				left++
			}
		}
		i := 0
		for _, it := range items {
			if it.done || ctx.Err() != nil {
				continue
			}
			i++
			job.Detail("spigot", fmt.Sprintf("%d de %d", i, left), frac(int64(i), int64(left)))
			if u, ok := spigetLatest(ctx, it.p.Name); ok {
				it.done = true
				sFound++
				if u != nil && pluginNewer(u.Version, it.p.Version) {
					it.upd = u
				}
			}
		}
		job.OK("spigot", fmt.Sprintf("%d encontrados", sFound))
	}

	c := updateCache{Checked: time.Now().UnixMilli(), Items: map[string]storedUpdate{}}
	n := 0
	for _, it := range items {
		c.Items[it.p.ID] = storedUpdate{Size: it.p.Size, Mod: it.p.Modified, Update: it.upd}
		if it.upd != nil {
			n++
		}
	}
	m.savePluginUpdates(s.ID, c)
	return n, nil
}

func keys[V any](mp map[string]V) []string {
	out := make([]string, 0, len(mp))
	for k := range mp {
		out = append(out, k)
	}
	return out
}

// inRange: "1.20.4", "1.20-1.21.4" o "1.21.x" contra la versión del servidor.
func inRange(list []string, v string) bool {
	if len(list) == 0 || v == "" {
		return true
	}
	for _, r := range list {
		r = strings.TrimSpace(r)
		if a, b, ok := strings.Cut(r, "-"); ok && len(verNums(a)) > 0 && len(verNums(b)) > 0 {
			if mc.CompareVersions(v, a) >= 0 && mc.CompareVersions(v, b) <= 0 {
				return true
			}
			continue
		}
		r = strings.TrimSuffix(strings.TrimSuffix(r, ".x"), ".*")
		if r == v || strings.HasPrefix(v, r+".") {
			return true
		}
	}
	return false
}

// hangarLatest: ok = el proyecto existe en Hangar (aunque no haya versión para este servidor).
func hangarLatest(ctx context.Context, name, platform, mcVer string) (*PluginUpdate, bool) {
	var res struct {
		Result []struct {
			Name      string `json:"name"`
			Namespace struct {
				Owner string `json:"owner"`
				Slug  string `json:"slug"`
			} `json:"namespace"`
		} `json:"result"`
	}
	code, err := apiJSON(ctx, "GET", "https://hangar.papermc.io/api/v1/projects?limit=10&q="+url.QueryEscape(name), nil, &res)
	if err != nil || code != 200 {
		return nil, false
	}
	owner, slug := "", ""
	for _, p := range res.Result {
		if strings.EqualFold(p.Name, name) {
			owner, slug = p.Namespace.Owner, p.Namespace.Slug
			break
		}
	}
	if slug == "" {
		return nil, false
	}
	var vs struct {
		Result []struct {
			Name      string `json:"name"`
			Downloads map[string]struct {
				DownloadURL string `json:"downloadUrl"`
				ExternalURL string `json:"externalUrl"`
				FileInfo    *struct {
					Name       string `json:"name"`
					Sha256Hash string `json:"sha256Hash"`
				} `json:"fileInfo"`
			} `json:"downloads"`
			PlatformDependencies map[string][]string `json:"platformDependencies"`
		} `json:"result"`
	}
	q := "/versions?limit=10&offset=0&channel=Release&platform=" + platform
	code, err = apiJSON(ctx, "GET", "https://hangar.papermc.io/api/v1/projects/"+url.PathEscape(slug)+q, nil, &vs)
	if err != nil || code != 200 {
		code, err = apiJSON(ctx, "GET", "https://hangar.papermc.io/api/v1/projects/"+url.PathEscape(owner)+"/"+url.PathEscape(slug)+q, nil, &vs)
		if err != nil || code != 200 {
			return nil, true
		}
	}
	page := "https://hangar.papermc.io/" + owner + "/" + slug
	for _, v := range vs.Result {
		if platform == "PAPER" && !inRange(v.PlatformDependencies[platform], mcVer) {
			continue
		}
		d, ok := v.Downloads[platform]
		if !ok {
			continue
		}
		u := &PluginUpdate{Version: v.Name, Source: "Hangar", Page: page}
		if d.DownloadURL != "" {
			u.Download, u.URL = true, d.DownloadURL
			if d.FileInfo != nil {
				u.File = d.FileInfo.Name
				if d.FileInfo.Sha256Hash != "" {
					u.SumAlgo, u.SumHex = "sha256", d.FileInfo.Sha256Hash
				}
			}
		}
		return u, true
	}
	return nil, true
}

func spigetLatest(ctx context.Context, name string) (*PluginUpdate, bool) {
	var res []struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Premium  bool   `json:"premium"`
		External bool   `json:"external"`
		File     struct {
			Type string `json:"type"`
		} `json:"file"`
	}
	code, err := apiJSON(ctx, "GET", "https://api.spiget.org/v2/search/resources/"+url.PathEscape(name)+"?field=name&size=10&fields=id,name,premium,external,file", nil, &res)
	if err != nil || code != 200 {
		return nil, false
	}
	for _, r := range res {
		if !strings.EqualFold(strings.TrimSpace(r.Name), name) {
			continue
		}
		var v struct {
			Name string `json:"name"`
		}
		code, err := apiJSON(ctx, "GET", fmt.Sprintf("https://api.spiget.org/v2/resources/%d/versions/latest", r.ID), nil, &v)
		if err != nil || code != 200 || v.Name == "" {
			return nil, true
		}
		u := &PluginUpdate{Version: v.Name, Source: "SpigotMC", Page: fmt.Sprintf("https://www.spigotmc.org/resources/%d/", r.ID)}
		if !r.Premium && !r.External && r.File.Type == ".jar" {
			u.Download, u.URL = true, fmt.Sprintf("https://api.spiget.org/v2/resources/%d/download", r.ID)
		}
		return u, true
	}
	return nil, false
}

// UpdatePlugin baja la versión nueva, comprueba que sea el mismo plugin y reemplaza el .jar (el viejo va a la papelera).
func (m *Manager) UpdatePlugin(ctx context.Context, id, plugin, by string) (*Job, error) {
	s, err := m.Reg.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	pv, err := m.Plugins(ctx, id)
	if err != nil {
		return nil, err
	}
	var cur *PluginInfo
	for i := range pv.Plugins {
		if pv.Plugins[i].ID == plugin {
			cur = &pv.Plugins[i]
		}
	}
	if cur == nil {
		return nil, bad("plugin", "Ese plugin ya no está en la carpeta.")
	}
	st, ok := m.loadPluginUpdates(id).Items[plugin]
	if !ok || st.Update == nil || st.Size != cur.Size || st.Mod != cur.Modified {
		return nil, bad("plugin", "No hay una versión nueva guardada para %s; vuelve a buscar actualizaciones.", cur.Name)
	}
	u := st.Update
	if !u.Download || u.URL == "" {
		return nil, bad("plugin", "%s %s no se puede bajar automáticamente; descárgalo desde %s.", cur.Name, u.Version, u.Source)
	}
	job := m.Jobs.New("plugin-update", id, fmt.Sprintf("Actualizando %s a %s", cur.Name, u.Version))
	job.Plan(Stage{Key: "download", Label: "Descargar de " + u.Source}, Stage{Key: "install", Label: "Reemplazar el .jar"})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		job.Begin("download", "")
		tmpDir := filepath.Join(m.Cfg.UploadDir(), ".tmp")
		os.MkdirAll(tmpDir, 0o750)
		tmp := filepath.Join(tmpDir, newID()+".jar")
		defer os.Remove(tmp)
		err := mc.Download(ctx, u.URL, tmp, mc.Sum{Algo: u.SumAlgo, Hex: u.SumHex}, func(done, total int64) { job.Detail("download", MB(done, total), frac(done, total)) })
		if err != nil {
			job.Fail(err)
			return
		}
		job.OK("download", "")
		job.Begin("install", "")
		meta, err := parseJarMeta(tmp)
		if err != nil {
			job.Fail(fmt.Errorf("lo que se descargó no es un plugin: %w", err))
			return
		}
		if !strings.EqualFold(meta.Name, cur.Name) {
			job.Fail(fmt.Errorf("lo que se descargó es %s, no %s; no se instaló", meta.Name, cur.Name))
			return
		}
		name := u.File
		if name == "" {
			name = meta.Name + "-" + meta.Version + ".jar"
		}
		res, err := m.installJar(ctx, s, tmp, name, false)
		if err != nil {
			job.Fail(err)
			return
		}
		if res.Staged {
			job.OK("install", "Entra al reiniciar")
		} else {
			job.OK("install", res.ID)
		}
		m.Audit(by, "plugin.update", s.Name, fmt.Sprintf("%s %s → %s", cur.Name, cur.Version, meta.Version))
		job.Finish(map[string]any{"id": res.ID, "version": meta.Version, "trash": res.Trash, "staged": res.Staged})
	}()
	return job, nil
}
