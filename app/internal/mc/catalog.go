package mc

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Software que el panel sabe instalar.
const (
	Paper      = "paper"
	Purpur     = "purpur"
	Folia      = "folia"
	Spigot     = "spigot"
	Velocity   = "velocity"
	BungeeCord = "bungeecord"
)

// Origen de un jar de Spigot.
const (
	SourceBuildTools = "buildtools" // se compila en la máquina con la herramienta oficial
	SourceMirror     = "mirror"     // jar ya compilado de getbukkit.org
)

var Names = map[string]string{Paper: "Paper", Purpur: "Purpur", Folia: "Folia", Spigot: "Spigot", Velocity: "Velocity", BungeeCord: "BungeeCord"}

func IsProxy(sw string) bool { return sw == Velocity || sw == BungeeCord }

// Version es una versión instalable.
type Version struct {
	ID           string   `json:"id"`
	Java         int      `json:"java"`
	Build        string   `json:"build,omitempty"`
	Experimental bool     `json:"experimental,omitempty"`
	Supported    bool     `json:"supported,omitempty"`
	Sources      []string `json:"sources,omitempty"`
}

// Artifact es el archivo concreto a bajar para una versión.
type Artifact struct {
	File  string
	URL   string
	Sum   Sum
	Size  int64
	Build string
	// Java con el que corre (y con el que se compila, si es BuildTools).
	Java  int
	Flags []string
	// BuildTools: URL apunta a BuildTools.jar y hay que compilar `Version`.
	BuildTools bool
	Version    string
}

// Catalog consulta las fuentes de cada software y guarda las respuestas un rato.
type Catalog struct {
	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at  time.Time
	val any
}

func NewCatalog() *Catalog { return &Catalog{cache: map[string]cached{}} }

const cacheTTL = 10 * time.Minute

func remember[T any](c *Catalog, key string, load func() (T, error)) (T, error) {
	return rememberFor(c, key, cacheTTL, load)
}

// rememberFor es remember con otra duración: lo de GitHub se guarda más, porque su API sin cuenta tiene límite.
func rememberFor[T any](c *Catalog, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && time.Since(e.at) < ttl {
		c.mu.Unlock()
		return e.val.(T), nil
	}
	c.mu.Unlock()
	v, err := load()
	if err != nil {
		return v, err
	}
	c.mu.Lock()
	c.cache[key] = cached{time.Now(), v}
	c.mu.Unlock()
	return v, nil
}

/* ---------- Versiones ---------- */

func (c *Catalog) Versions(ctx context.Context, sw string) ([]Version, error) {
	switch sw {
	case Paper, Folia, Velocity:
		return c.fillVersions(ctx, sw)
	case Purpur:
		return c.purpurVersions(ctx)
	case Spigot:
		return c.spigotVersions(ctx)
	case BungeeCord:
		// Solo para mostrar la versión: se lee de github.com, sin gastar la API (se usa al descargar).
		tag, err := c.githubTag(ctx, "SpigotMC/BungeeCord")
		if err != nil {
			return nil, err
		}
		return []Version{{ID: strings.TrimPrefix(tag, "build/"), Java: 21, Supported: true}}, nil
	}
	return nil, fmt.Errorf("software desconocido: %s", sw)
}

var unstable = regexp.MustCompile(`(?i)(-rc|-pre|snapshot|^\d+w\d+)`)

type fillVersion struct {
	Version struct {
		ID      string `json:"id"`
		Support struct {
			Status string `json:"status"`
		} `json:"support"`
		Java struct {
			Version struct {
				Minimum int `json:"minimum"`
			} `json:"version"`
			Flags struct {
				Recommended []string `json:"recommended"`
			} `json:"flags"`
		} `json:"java"`
	} `json:"version"`
	Builds []int `json:"builds"`
}

func (c *Catalog) fillRaw(ctx context.Context, project string) ([]fillVersion, error) {
	return remember(c, "fill:"+project, func() ([]fillVersion, error) {
		var r struct {
			Versions []fillVersion `json:"versions"`
		}
		err := getJSON(ctx, "https://fill.papermc.io/v3/projects/"+project+"/versions", &r)
		return r.Versions, err
	})
}

func (c *Catalog) fillVersions(ctx context.Context, project string) ([]Version, error) {
	raw, err := c.fillRaw(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []Version
	for _, v := range raw {
		if len(v.Builds) == 0 {
			continue
		}
		max := 0
		for _, b := range v.Builds {
			if b > max {
				max = b
			}
		}
		out = append(out, Version{
			ID:           v.Version.ID,
			Java:         atLeast8(v.Version.Java.Version.Minimum),
			Build:        strconv.Itoa(max),
			Experimental: unstable.MatchString(v.Version.ID),
			Supported:    v.Version.Support.Status == "SUPPORTED",
		})
	}
	return out, nil
}

func atLeast8(n int) int {
	if n < 8 {
		return 8
	}
	return n
}

// paperJava usa la tabla de Paper (que publica el Java mínimo por versión) para otros software de la misma versión.
func (c *Catalog) paperJava(ctx context.Context) map[string]fillVersion {
	raw, _ := c.fillRaw(ctx, Paper)
	m := map[string]fillVersion{}
	for _, v := range raw {
		m[v.Version.ID] = v
	}
	return m
}

func (c *Catalog) purpurVersions(ctx context.Context) ([]Version, error) {
	ids, err := remember(c, "purpur", func() ([]string, error) {
		var r struct {
			Versions []string `json:"versions"`
		}
		err := getJSON(ctx, "https://api.purpurmc.org/v2/purpur", &r)
		return r.Versions, err
	})
	if err != nil {
		return nil, err
	}
	pj := c.paperJava(ctx)
	out := make([]Version, 0, len(ids))
	for _, id := range ids {
		j := JavaGuess(id)
		if p, ok := pj[id]; ok {
			j = atLeast8(p.Version.Java.Version.Minimum)
		}
		out = append(out, Version{ID: id, Java: j, Experimental: unstable.MatchString(id)})
	}
	SortVersions(out)
	if len(out) > 0 {
		out[0].Supported = true
	}
	return out, nil
}

type bukkitJar struct {
	Version     string `json:"version"`
	FileName    string `json:"fileName"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"downloadUrl"`
}

func (c *Catalog) mirrorJars(ctx context.Context) ([]bukkitJar, error) {
	return remember(c, "getbukkit", func() ([]bukkitJar, error) {
		var r []bukkitJar
		err := getJSON(ctx, "https://getbukkit.org/api/jars/spigot", &r)
		return r, err
	})
}

var hubHref = regexp.MustCompile(`href="([0-9][0-9a-z.\-]*)\.json"`)

func (c *Catalog) buildToolsVersions(ctx context.Context) ([]string, error) {
	return remember(c, "hub", func() ([]string, error) {
		body, err := getText(ctx, "https://hub.spigotmc.org/versions/")
		if err != nil {
			return nil, err
		}
		var out []string
		for _, m := range hubHref.FindAllStringSubmatch(body, -1) {
			// Solo versiones de Minecraft (1.x o 26.x), no números de build sueltos.
			if strings.Contains(m[1], ".") {
				out = append(out, m[1])
			}
		}
		return out, nil
	})
}

func (c *Catalog) spigotVersions(ctx context.Context) ([]Version, error) {
	bt, errBT := c.buildToolsVersions(ctx)
	mirror, errM := c.mirrorJars(ctx)
	if errBT != nil && errM != nil {
		return nil, errBT
	}
	pj := c.paperJava(ctx)
	byID := map[string]*Version{}
	add := func(id, src string) {
		v := byID[id]
		if v == nil {
			j := JavaGuess(id)
			if p, ok := pj[id]; ok {
				j = atLeast8(p.Version.Java.Version.Minimum)
			}
			v = &Version{ID: id, Java: j, Experimental: unstable.MatchString(id)}
			byID[id] = v
		}
		v.Sources = append(v.Sources, src)
	}
	for _, id := range bt {
		add(id, SourceBuildTools)
	}
	for _, j := range mirror {
		add(j.Version, SourceMirror)
	}
	out := make([]Version, 0, len(byID))
	for _, v := range byID {
		out = append(out, *v)
	}
	SortVersions(out)
	if len(out) > 0 {
		out[0].Supported = true
	}
	return out, nil
}

/* ---------- Resolver una versión a un archivo ---------- */

// Resolve dice qué archivo bajar. `source` solo cuenta para Spigot.
func (c *Catalog) Resolve(ctx context.Context, sw, version, source string) (*Artifact, error) {
	switch sw {
	case Paper, Folia, Velocity:
		return c.resolveFill(ctx, sw, version)
	case Purpur:
		return c.resolvePurpur(ctx, version)
	case Spigot:
		if source == SourceMirror {
			return c.resolveMirror(ctx, version)
		}
		return c.resolveBuildTools(ctx, version)
	case BungeeCord:
		r, err := c.githubRelease(ctx, "SpigotMC/BungeeCord")
		if err != nil {
			return nil, err
		}
		a := r.asset("BungeeCord.jar")
		if a == nil {
			return nil, fmt.Errorf("la última versión de BungeeCord no trae BungeeCord.jar")
		}
		return &Artifact{File: "BungeeCord.jar", URL: a.URL, Sum: a.sum(), Size: a.Size, Build: strings.TrimPrefix(r.Tag, "build/"), Java: 21, Flags: ProxyFlags, Version: strings.TrimPrefix(r.Tag, "build/")}, nil
	}
	return nil, fmt.Errorf("software desconocido: %s", sw)
}

func (c *Catalog) resolveFill(ctx context.Context, project, version string) (*Artifact, error) {
	var b struct {
		ID        int    `json:"id"`
		Channel   string `json:"channel"`
		Downloads map[string]struct {
			Name      string `json:"name"`
			Checksums struct {
				SHA256 string `json:"sha256"`
			} `json:"checksums"`
			Size int64  `json:"size"`
			URL  string `json:"url"`
		} `json:"downloads"`
	}
	u := fmt.Sprintf("https://fill.papermc.io/v3/projects/%s/versions/%s/builds/latest", project, url.PathEscape(version))
	if err := getJSON(ctx, u, &b); err != nil {
		if notFound(err) {
			return nil, fmt.Errorf("%s %s no tiene builds publicados", Names[project], version)
		}
		return nil, err
	}
	d, ok := b.Downloads["server:default"]
	if !ok {
		return nil, fmt.Errorf("%s %s no publica el jar del servidor", Names[project], version)
	}
	a := &Artifact{File: d.Name, URL: d.URL, Sum: Sum{"sha256", d.Checksums.SHA256}, Size: d.Size, Build: strconv.Itoa(b.ID), Version: version}
	raw, _ := c.fillRaw(ctx, project)
	for _, v := range raw {
		if v.Version.ID == version {
			a.Java = atLeast8(v.Version.Java.Version.Minimum)
			a.Flags = v.Version.Java.Flags.Recommended
		}
	}
	if a.Java == 0 {
		a.Java = JavaGuess(version)
	}
	if IsProxy(project) {
		a.Flags = ProxyFlags
	} else if len(a.Flags) == 0 {
		a.Flags = AikarFlags
	}
	return a, nil
}

func (c *Catalog) resolvePurpur(ctx context.Context, version string) (*Artifact, error) {
	var r struct {
		Build string `json:"build"`
		MD5   string `json:"md5"`
	}
	if err := getJSON(ctx, "https://api.purpurmc.org/v2/purpur/"+url.PathEscape(version)+"/latest", &r); err != nil {
		return nil, err
	}
	a := &Artifact{
		File:    fmt.Sprintf("purpur-%s-%s.jar", version, r.Build),
		URL:     fmt.Sprintf("https://api.purpurmc.org/v2/purpur/%s/%s/download", url.PathEscape(version), url.PathEscape(r.Build)),
		Build:   r.Build,
		Version: version,
	}
	if r.MD5 != "" {
		a.Sum = Sum{"md5", r.MD5}
	}
	a.Java, a.Flags = c.javaAndFlags(ctx, version)
	return a, nil
}

// javaAndFlags toma de Paper el Java y las flags de esa versión de Minecraft; si Paper no la tiene, pregunta a Mojang.
func (c *Catalog) javaAndFlags(ctx context.Context, version string) (int, []string) {
	if p, ok := c.paperJava(ctx)[version]; ok {
		flags := p.Version.Java.Flags.Recommended
		if len(flags) == 0 {
			flags = AikarFlags
		}
		return atLeast8(p.Version.Java.Version.Minimum), flags
	}
	if j, err := c.MojangJava(ctx, version); err == nil {
		return j, AikarFlags
	}
	return JavaGuess(version), AikarFlags
}

func (c *Catalog) resolveMirror(ctx context.Context, version string) (*Artifact, error) {
	jars, err := c.mirrorJars(ctx)
	if err != nil {
		return nil, err
	}
	for _, j := range jars {
		if j.Version == version {
			u := j.DownloadURL
			if strings.HasPrefix(u, "/") {
				u = "https://getbukkit.org" + u
			}
			a := &Artifact{File: j.FileName, URL: u, Size: j.Size, Version: version}
			if j.SHA256 != "" {
				a.Sum = Sum{"sha256", j.SHA256}
			}
			a.Java, a.Flags = c.javaAndFlags(ctx, version)
			return a, nil
		}
	}
	return nil, fmt.Errorf("getbukkit.org no tiene Spigot %s", version)
}

func (c *Catalog) resolveBuildTools(ctx context.Context, version string) (*Artifact, error) {
	var hub struct {
		Name         string `json:"name"`
		JavaVersions []int  `json:"javaVersions"`
	}
	if err := getJSON(ctx, "https://hub.spigotmc.org/versions/"+url.PathEscape(version)+".json", &hub); err != nil {
		if notFound(err) {
			return nil, fmt.Errorf("BuildTools no compila Spigot %s", version)
		}
		return nil, err
	}
	r, err := c.githubRelease(ctx, "SpigotMC/BuildTools")
	if err != nil {
		return nil, err
	}
	bt := r.asset("BuildTools.jar")
	if bt == nil {
		return nil, fmt.Errorf("la última versión de BuildTools no trae BuildTools.jar")
	}
	// javaVersions son versiones de archivo de clase: 52 = Java 8, 61 = Java 17, 65 = Java 21, 69 = Java 25.
	// Se compila y se corre con la más baja que acepta: es la que Spigot da por buena para esa versión.
	j := 8
	if len(hub.JavaVersions) > 0 {
		j = atLeast8(hub.JavaVersions[0] - 44)
	}
	_, flags := c.javaAndFlags(ctx, version)
	return &Artifact{File: "BuildTools.jar", URL: bt.URL, Sum: bt.sum(), Size: bt.Size, Build: hub.Name, Java: j, Flags: flags, BuildTools: true, Version: version}, nil
}

/* ---------- GitHub ---------- */

type ghRelease struct {
	Tag    string    `json:"tag_name"`
	Assets []ghAsset `json:"assets"`
	// Sin la API (límite de 60 consultas por hora): la versión se lee de github.com y los archivos se
	// arman con su dirección de descarga.
	repo string
	web  bool
}

// ghKnown: sumas de archivos de GitHub ya verificados, para cuando la API no responde y no da la suya.
var ghKnown = map[string]Sum{
	"lucko/BungeeGuard@v1.4.0/BungeeGuard.jar": {"sha256", "f2f3a3df266b0d3cc241f67bf87d6cdb6f12ecd0d556bd8e07a5e58dcf7e1d47"},
}

type ghAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
	URL    string `json:"browser_download_url"`
}

func (a *ghAsset) sum() Sum {
	if algo, hex, ok := strings.Cut(a.Digest, ":"); ok {
		return Sum{algo, hex}
	}
	return Sum{}
}

func (r *ghRelease) asset(name string) *ghAsset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	if r.web {
		a := &ghAsset{Name: name, URL: "https://github.com/" + r.repo + "/releases/download/" + r.Tag + "/" + name}
		if s, ok := ghKnown[r.repo+"@"+r.Tag+"/"+name]; ok {
			a.Digest = s.Algo + ":" + s.Hex
		}
		return a
	}
	return nil
}

// githubTag es la etiqueta de la última versión, leída de github.com (sin la API) y, si falla, de la API.
func (c *Catalog) githubTag(ctx context.Context, repo string) (string, error) {
	return rememberFor(c, "ghtag:"+repo, 6*time.Hour, func() (string, error) {
		if tag, err := githubLatestTag(ctx, repo); err == nil {
			return tag, nil
		}
		r, err := c.githubRelease(ctx, repo)
		if err != nil {
			return "", err
		}
		return r.Tag, nil
	})
}

// githubRelease pide la última versión a la API (trae la suma de cada archivo). Solo se usa al descargar,
// y se guarda 6 horas; si la API no responde se arma desde github.com.
func (c *Catalog) githubRelease(ctx context.Context, repo string) (*ghRelease, error) {
	return rememberFor(c, "gh:"+repo, 6*time.Hour, func() (*ghRelease, error) {
		var r ghRelease
		err := getJSON(ctx, "https://api.github.com/repos/"+repo+"/releases/latest", &r)
		if err == nil {
			r.repo = repo
			return &r, nil
		}
		// La API sin cuenta permite 60 consultas por hora por IP; github.com dice la última versión sin ese límite.
		tag, werr := githubLatestTag(ctx, repo)
		if werr != nil {
			return nil, err
		}
		return &ghRelease{Tag: tag, repo: repo, web: true}, nil
	})
}

// githubLatestTag lee la etiqueta de la última versión de la redirección de github.com/<repo>/releases/latest.
func githubLatestTag(ctx context.Context, repo string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "HEAD", "https://github.com/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	cl := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(req)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	loc := res.Header.Get("Location")
	_, tag, ok := strings.Cut(loc, "/releases/tag/")
	if !ok || tag == "" || strings.ContainsAny(tag, "/?#") {
		return "", fmt.Errorf("github.com no dio la última versión de %s", repo)
	}
	return tag, nil
}

/* ---------- Mojang ---------- */

type mojangManifest struct {
	Latest struct {
		Release string `json:"release"`
	} `json:"latest"`
	Versions []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"versions"`
}

func (c *Catalog) manifest(ctx context.Context) (*mojangManifest, error) {
	return remember(c, "mojang", func() (*mojangManifest, error) {
		var m mojangManifest
		err := getJSON(ctx, "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", &m)
		return &m, err
	})
}

// MojangJava es la versión de Java con la que Mojang publica esa versión de Minecraft.
func (c *Catalog) MojangJava(ctx context.Context, version string) (int, error) {
	return remember(c, "mojang:"+version, func() (int, error) {
		m, err := c.manifest(ctx)
		if err != nil {
			return 0, err
		}
		for _, v := range m.Versions {
			if v.ID == version {
				var d struct {
					JavaVersion struct {
						MajorVersion int `json:"majorVersion"`
					} `json:"javaVersion"`
				}
				if err := getJSON(ctx, v.URL, &d); err != nil {
					return 0, err
				}
				return atLeast8(d.JavaVersion.MajorVersion), nil
			}
		}
		return 0, fmt.Errorf("Mojang no conoce la versión %s", version)
	})
}

// Families son las líneas de versiones de cliente publicadas, de la más vieja a la más nueva: 1.8 … 1.21, 26.1, 26.2…
func (c *Catalog) Families(ctx context.Context) ([]string, error) {
	m, err := c.manifest(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, v := range m.Versions {
		if v.Type != "release" {
			continue
		}
		f := Family(v.ID)
		if f == "" || seen[f] || CompareVersions(f, "1.8") < 0 {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return CompareVersions(out[i], out[j]) < 0 })
	return out, nil
}

/* ---------- Números de versión ---------- */

// Family es la línea a la que pertenece una versión: 1.21.4 → 1.21, 26.1.2 → 26.1.
func Family(v string) string {
	p := numParts(v)
	if len(p) < 2 {
		return ""
	}
	return fmt.Sprintf("%d.%d", p[0], p[1])
}

func numParts(v string) []int {
	head := v
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		head = v[:i]
	}
	var out []int
	for _, s := range strings.Split(head, ".") {
		n, err := strconv.Atoi(s)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

// CompareVersions ordena 1.8 < 1.21.4 < 26.1 < 26.1.1. Las preliminares (-rc, -pre) van antes que la final.
func CompareVersions(a, b string) int {
	pa, pb := numParts(a), numParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := 0, 0
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	ua, ub := strings.ContainsAny(a, "-"), strings.ContainsAny(b, "-")
	switch {
	case ua && !ub:
		return -1
	case !ua && ub:
		return 1
	}
	return strings.Compare(a, b)
}

// SortVersions deja la más nueva primero.
func SortVersions(vs []Version) {
	sort.SliceStable(vs, func(i, j int) bool { return CompareVersions(vs[i].ID, vs[j].ID) > 0 })
}

// JavaGuess es la regla de Mojang cuando no hay a quién preguntar.
func JavaGuess(v string) int {
	p := numParts(v)
	if len(p) < 2 {
		return 21
	}
	if p[0] >= 26 {
		return 25
	}
	minor, patch := p[1], 0
	if len(p) > 2 {
		patch = p[2]
	}
	switch {
	case minor > 20 || (minor == 20 && patch >= 5):
		return 21
	case minor >= 18:
		return 17
	case minor == 17:
		return 16
	}
	return 8
}

// Flags de Aikar: la configuración del recolector de memoria que usa casi toda la comunidad.
var AikarFlags = []string{
	"-XX:+UseG1GC", "-XX:+ParallelRefProcEnabled", "-XX:MaxGCPauseMillis=200", "-XX:+UnlockExperimentalVMOptions",
	"-XX:+DisableExplicitGC", "-XX:+AlwaysPreTouch", "-XX:G1NewSizePercent=30", "-XX:G1MaxNewSizePercent=40",
	"-XX:G1HeapRegionSize=8M", "-XX:G1ReservePercent=20", "-XX:G1HeapWastePercent=5", "-XX:G1MixedGCCountTarget=4",
	"-XX:InitiatingHeapOccupancyPercent=15", "-XX:G1MixedGCLiveThresholdPercent=90", "-XX:G1RSetUpdatingPauseTimePercent=5",
	"-XX:SurvivorRatio=32", "-XX:+PerfDisableSharedMem", "-XX:MaxTenuringThreshold=1",
}

// Flags recomendadas por Velocity para proxies.
var ProxyFlags = []string{"-XX:+UseG1GC", "-XX:G1HeapRegionSize=4M", "-XX:+UnlockExperimentalVMOptions", "-XX:+ParallelRefProcEnabled", "-XX:+AlwaysPreTouch", "-XX:MaxInlineLevel=15"}

// BungeeGuard es el plugin que firma el reenvío de BungeeCord. El mismo jar va en el proxy y en cada servidor.
func (c *Catalog) BungeeGuard(ctx context.Context) (*Plugin, error) {
	r, err := c.githubRelease(ctx, "lucko/BungeeGuard")
	if err != nil {
		return nil, err
	}
	a := r.asset("BungeeGuard.jar")
	if a == nil {
		return nil, fmt.Errorf("la última versión de BungeeGuard no trae BungeeGuard.jar")
	}
	return &Plugin{ID: "bg", Name: "BungeeGuard", Version: strings.TrimPrefix(r.Tag, "v"), File: "BungeeGuard.jar", URL: a.URL, Sum: a.sum(), Size: a.Size}, nil
}

// JavaFor es el Java con el que corre una versión ya instalada (para servidores que se conectan).
func (c *Catalog) JavaFor(ctx context.Context, sw, version string) (int, []string) {
	if IsProxy(sw) {
		if sw == Velocity {
			raw, _ := c.fillRaw(ctx, Velocity)
			for _, v := range raw {
				if v.Version.ID == version || strings.HasPrefix(version, v.Version.ID) {
					return atLeast8(v.Version.Java.Version.Minimum), ProxyFlags
				}
			}
			if strings.HasPrefix(version, "4.") {
				return 25, ProxyFlags
			}
		}
		return 21, ProxyFlags
	}
	if version == "" {
		return 21, AikarFlags
	}
	return c.javaAndFlags(ctx, version)
}

// Latest es la versión más nueva publicada de un software para la misma línea (1.21 → 1.21.11), o "".
func (c *Catalog) Latest(ctx context.Context, sw, version string) (string, string) {
	vs, err := c.Versions(ctx, sw)
	if err != nil {
		return "", ""
	}
	fam := Family(version)
	for _, v := range vs {
		if v.Experimental {
			continue
		}
		if IsProxy(sw) || Family(v.ID) == fam {
			return v.ID, v.Build
		}
	}
	return "", ""
}

// MojangServer da la dirección y el SHA-1 del server.jar oficial de esa versión.
func (c *Catalog) MojangServer(ctx context.Context, version string) (string, Sum, error) {
	m, err := c.manifest(ctx)
	if err != nil {
		return "", Sum{}, err
	}
	for _, v := range m.Versions {
		if v.ID == version {
			var d struct {
				Downloads struct {
					Server struct {
						URL  string `json:"url"`
						Sha1 string `json:"sha1"`
					} `json:"server"`
				} `json:"downloads"`
			}
			if err := getJSON(ctx, v.URL, &d); err != nil {
				return "", Sum{}, err
			}
			if d.Downloads.Server.URL == "" {
				return "", Sum{}, fmt.Errorf("Mojang no publica servidor para %s", version)
			}
			return d.Downloads.Server.URL, Sum{"sha1", d.Downloads.Server.Sha1}, nil
		}
	}
	return "", Sum{}, fmt.Errorf("Mojang no conoce la versión %s", version)
}

// PaperclipVanilla: los Paper viejos (hasta 1.12) bajan el jar original de una dirección de Amazon que ya
// no existe. Se deja en cache/mojang_<versión>.jar, donde Paperclip lo busca antes de descargarlo.
func (c *Catalog) PaperclipVanilla(ctx context.Context, jar, dir string) error {
	z, err := zip.OpenReader(jar)
	if err != nil {
		return nil
	}
	defer z.Close()
	var p struct {
		SourceURL    string `json:"sourceUrl"`
		OriginalHash string `json:"originalHash"`
		Version      string `json:"version"`
	}
	f, err := z.Open("patch.json")
	if err != nil {
		return nil // Paperclip nuevo: baja de Mojang por su cuenta
	}
	err = json.NewDecoder(f).Decode(&p)
	f.Close()
	if err != nil || !strings.Contains(p.SourceURL, "s3.amazonaws.com") || p.Version == "" || strings.ContainsAny(p.Version, `/\`) {
		return nil
	}
	src, sum, err := c.MojangServer(ctx, p.Version)
	if err != nil {
		return err
	}
	dest := filepath.Join(dir, "cache", "mojang_"+p.Version+".jar")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := Download(ctx, src, dest, sum, nil); err != nil {
		return err
	}
	// Paperclip comprueba su propia suma (SHA-256); si no coincide lo vuelve a bajar y falla igual.
	if p.OriginalHash != "" {
		got, err := fileSHA256(dest)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, p.OriginalHash) {
			os.Remove(dest)
			return fmt.Errorf("el jar original de %s no es el que espera Paper", p.Version)
		}
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
