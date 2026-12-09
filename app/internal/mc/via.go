package mc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Plugin es un plugin a bajar de Modrinth.
type Plugin struct {
	ID      string `json:"id"` // vv, vb, vr
	Name    string `json:"name"`
	Version string `json:"version"`
	Why     string `json:"why"`
	File    string `json:"-"`
	URL     string `json:"-"`
	Sum     Sum    `json:"-"`
	Size    int64  `json:"-"`
}

type modrinthVersion struct {
	VersionNumber string   `json:"version_number"`
	VersionType   string   `json:"version_type"`
	GameVersions  []string `json:"game_versions"`
	Files         []struct {
		URL      string `json:"url"`
		Filename string `json:"filename"`
		Primary  bool   `json:"primary"`
		Size     int64  `json:"size"`
		Hashes   struct {
			SHA512 string `json:"sha512"`
		} `json:"hashes"`
	} `json:"files"`
}

// loadersFor son los cargadores de Modrinth con los que corre un plugin en ese software.
func loadersFor(sw string) []string {
	switch sw {
	case Folia:
		return []string{"folia"}
	case Spigot:
		// Los plugins de Via publican un solo jar para Bukkit, Spigot y Paper, etiquetado como "paper".
		return []string{"paper", "spigot", "bukkit"}
	case Velocity:
		return []string{"velocity"}
	}
	return []string{"paper", "spigot", "bukkit"}
}

// ModrinthLatest busca la última versión estable de un proyecto para ese software y versión de Minecraft.
// Con below > 0 solo vale una versión cuyo número mayor sea menor (la línea que corre en un Java más viejo).
// ViaTop: la línea de Minecraft más nueva que admite alguna compilación publicada de ViaVersion (también las de
// prueba). Las versiones nuevas de Minecraft tardan unos días en llegar.
func (c *Catalog) ViaTop(ctx context.Context, sw string) (string, error) {
	type top struct{ v string }
	t, err := remember(c, "viatop:"+sw, func() (*top, error) {
		loaders, _ := json.Marshal(loadersFor(sw))
		var vs []modrinthVersion
		if err := getJSON(ctx, "https://api.modrinth.com/v2/project/viaversion/version?loaders="+url.QueryEscape(string(loaders)), &vs); err != nil {
			return nil, err
		}
		best := ""
		for i, v := range vs {
			if i >= 10 {
				break
			}
			for _, g := range v.GameVersions {
				if f := Family(g); f != "" && (best == "" || CompareVersions(f, best) > 0) {
					best = f
				}
			}
		}
		return &top{best}, nil
	})
	if err != nil {
		return "", err
	}
	return t.v, nil
}

func (c *Catalog) ModrinthLatest(ctx context.Context, project, sw, mcVersion string, below int) (*Plugin, error) {
	return remember(c, fmt.Sprintf("modrinth:%s:%s:%s:%d", project, sw, mcVersion, below), func() (*Plugin, error) {
		loaders, _ := json.Marshal(loadersFor(sw))
		u := fmt.Sprintf("https://api.modrinth.com/v2/project/%s/version?loaders=%s", project, url.QueryEscape(string(loaders)))
		// Sin versión de Minecraft: los plugins de Via no marcan todas las versiones de servidor en las que corren.
		if mcVersion != "" {
			games, _ := json.Marshal([]string{mcVersion})
			u += "&game_versions=" + url.QueryEscape(string(games))
		}
		var vs []modrinthVersion
		if err := getJSON(ctx, u, &vs); err != nil {
			return nil, err
		}
		fits := func(v modrinthVersion) bool {
			if below <= 0 {
				return true
			}
			p := numParts(v.VersionNumber)
			return len(p) > 0 && p[0] < below
		}
		var pick *modrinthVersion
		for i := range vs {
			if vs[i].VersionType == "release" && fits(vs[i]) {
				pick = &vs[i]
				break
			}
		}
		if pick == nil {
			for i := range vs {
				if fits(vs[i]) {
					pick = &vs[i]
					break
				}
			}
		}
		if pick == nil {
			return nil, fmt.Errorf("%s no tiene versión para %s %s", project, Names[sw], mcVersion)
		}
		for _, f := range pick.Files {
			if f.Primary || len(pick.Files) == 1 {
				return &Plugin{Version: pick.VersionNumber, File: f.Filename, URL: f.URL, Sum: Sum{"sha512", f.Hashes.SHA512}, Size: f.Size}, nil
			}
		}
		return nil, fmt.Errorf("%s %s no trae archivo", project, pick.VersionNumber)
	})
}

// Via y Java (wiki de ViaVersion, «Java Requirements»): ViaVersion, ViaBackwards y ViaRewind piden Java 17 o más.
// Para servidores que corren con un Java más viejo, ViaVersion publica compilaciones rebajadas a Java 8 en su
// Jenkins; solo se rehacen en cada lanzamiento y no tienen soporte oficial.
const ViaNeedsJava = 17

// JavaChoices son los Java que se pueden instalar para un servidor.
var JavaChoices = []int{8, 11, 16, 17, 21, 25}

// viaJava8Jobs: trabajos de ci.viaversion.com con las compilaciones para Java 8.
var viaJava8Jobs = map[string]string{"vv": "ViaVersion-Java8", "vb": "ViaBackwards-Java8", "vr": "ViaRewind-Java8"}

// ViaJava8Latest busca la última compilación para Java 8 de un plugin de Via. Jenkins no publica suma de
// verificación: se descarga por HTTPS del sitio oficial y se comprueba que el jar sea un plugin.
func (c *Catalog) ViaJava8Latest(ctx context.Context, id string) (*Plugin, error) {
	job := viaJava8Jobs[id]
	return remember(c, "via-j8:"+job, func() (*Plugin, error) {
		var r struct {
			Build struct {
				URL       string `json:"url"`
				Artifacts []struct {
					FileName     string `json:"fileName"`
					RelativePath string `json:"relativePath"`
				} `json:"artifacts"`
			} `json:"lastSuccessfulBuild"`
		}
		u := "https://ci.viaversion.com/job/" + job + "/api/json?tree=lastSuccessfulBuild%5Burl,artifacts%5BfileName,relativePath%5D%5D"
		if err := getJSON(ctx, u, &r); err != nil {
			return nil, err
		}
		for _, a := range r.Build.Artifacts {
			if strings.HasSuffix(a.FileName, ".jar") && !strings.Contains(a.FileName, "sources") && strings.HasPrefix(r.Build.URL, "https://ci.viaversion.com/") {
				v := strings.TrimSuffix(strings.TrimSuffix(a.FileName, ".jar"), "-downgraded")
				if i := strings.IndexByte(v, '-'); i >= 0 {
					v = v[i+1:]
				}
				return &Plugin{Version: v + " (Java 8)", File: a.FileName, URL: r.Build.URL + "artifact/" + a.RelativePath}, nil
			}
		}
		return nil, fmt.Errorf("%s no tiene una compilación para Java 8", job)
	})
}

// HangarLatest busca la última versión publicada de un plugin en Hangar (PaperMC) para Paper.
func (c *Catalog) HangarLatest(ctx context.Context, owner, slug string) (*Plugin, error) {
	return remember(c, "hangar:"+owner+"/"+slug, func() (*Plugin, error) {
		base := "https://hangar.papermc.io/api/v1/projects/" + url.PathEscape(owner) + "/" + url.PathEscape(slug)
		ver, err := getText(ctx, base+"/latestrelease")
		if err != nil {
			return nil, err
		}
		ver = strings.TrimSpace(ver)
		var r struct {
			Downloads map[string]struct {
				FileInfo struct {
					Name   string `json:"name"`
					Size   int64  `json:"sizeBytes"`
					SHA256 string `json:"sha256Hash"`
				} `json:"fileInfo"`
				DownloadURL string `json:"downloadUrl"`
			} `json:"downloads"`
		}
		if err := getJSON(ctx, base+"/versions/"+url.PathEscape(ver), &r); err != nil {
			return nil, err
		}
		d, ok := r.Downloads["PAPER"]
		if !ok || d.DownloadURL == "" {
			return nil, fmt.Errorf("%s %s no trae descarga para Paper", slug, ver)
		}
		return &Plugin{Version: ver, File: d.FileInfo.Name, URL: d.DownloadURL, Sum: Sum{"sha256", d.FileInfo.SHA256}, Size: d.FileInfo.Size}, nil
	})
}

// ViaPlan decide qué plugins de Via hacen falta para que entren clientes de `lo` a `hi` (líneas como 1.7 o 26.1)
// a un servidor `version` que corre con Java `java` (0: el que le toca a esa versión). Según ViaVersion:
//   - clientes más nuevos que el servidor: ViaVersion (funciona en servidores desde 1.8);
//   - más viejos, hasta 1.9: ViaVersion + ViaBackwards;
//   - 1.7 y 1.8: además ViaRewind (que pide ViaVersion y ViaBackwards), y en Paper o Spigot
//     ViaRewind Legacy Support, que corrige escaleras, nenúfares, sonidos y otros detalles para esos clientes.
func (c *Catalog) ViaPlan(ctx context.Context, sw, version, lo, hi string, java int) ([]Plugin, error) {
	if IsProxy(sw) {
		return nil, nil
	}
	if java <= 0 {
		java, _ = c.JavaFor(ctx, sw, version)
	}
	fams, err := c.Families(ctx)
	if err != nil {
		return nil, err
	}
	// Clientes 1.7: los deja entrar ViaRewind, aunque no haya servidores 1.7 que crear.
	fams = append([]string{"1.7"}, fams...)
	s := Family(version)
	idx := func(f string) int {
		for i, x := range fams {
			if x == f {
				return i
			}
		}
		return -1
	}
	si, li, hi2 := idx(s), idx(lo), idx(hi)
	if si < 0 {
		// Versión preliminar más nueva que la última publicada: se toma como la última.
		si = len(fams) - 1
	}
	if li < 0 || li > si {
		li = si
	}
	if hi2 < si {
		hi2 = si
	}
	if hi2 == si && li == si {
		return nil, nil
	}
	newer, older := hi2 > si, li < si
	rewind := older && CompareVersions(fams[li], "1.8") <= 0
	var plan []Plugin
	why := "La necesitan ViaBackwards y ViaRewind"
	if newer {
		why = fmt.Sprintf("Clientes %s a %s", fams[si+1], fams[hi2])
	}
	plan = append(plan, Plugin{ID: "vv", Name: "ViaVersion", Why: why})
	if older {
		why := "La necesita ViaRewind"
		if top := fams[si-1]; CompareVersions(top, "1.9") >= 0 {
			from := fams[li]
			if CompareVersions(from, "1.9") < 0 {
				from = "1.9"
			}
			why = fmt.Sprintf("Clientes %s a %s", from, top)
		}
		plan = append(plan, Plugin{ID: "vb", Name: "ViaBackwards", Why: why})
	}
	if rewind {
		top := "1.8"
		if CompareVersions(fams[si-1], "1.8") < 0 {
			top = "1.7"
		}
		why := fmt.Sprintf("Clientes %s a %s", fams[li], top)
		if fams[li] == top {
			why = "Clientes " + top
		}
		plan = append(plan, Plugin{ID: "vr", Name: "ViaRewind", Why: why})
		if sw == Paper || sw == Purpur || sw == Spigot {
			plan = append(plan, Plugin{ID: "vrls", Name: "ViaRewind Legacy Support", Why: "Corrige escaleras, nenúfares, sonidos y pociones para clientes 1.7 y 1.8"})
		}
	}
	slug := map[string]string{"vv": "viaversion", "vb": "viabackwards", "vr": "viarewind"}
	for i := range plan {
		var p *Plugin
		var err error
		switch {
		case plan[i].ID == "vrls":
			p, err = c.HangarLatest(ctx, "ViaVersion", "ViaRewindLegacySupport")
		case java < ViaNeedsJava:
			p, err = c.ViaJava8Latest(ctx, plan[i].ID)
		default:
			p, err = c.ModrinthLatest(ctx, slug[plan[i].ID], sw, "", 0)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", plan[i].Name, err)
		}
		plan[i].Version, plan[i].File, plan[i].URL, plan[i].Sum, plan[i].Size = p.Version, p.File, p.URL, p.Sum, p.Size
	}
	return plan, nil
}

// GuardNeedsProtocolLib: BungeeGuard lee el saludo con Paper desde 1.9.4; en Spigot, o en versiones
// anteriores, necesita ProtocolLib o apaga el servidor.
func GuardNeedsProtocolLib(sw, version string) bool {
	switch sw {
	case Paper, Purpur, Folia:
		return CompareVersions(version, "1.9.4") < 0
	}
	return true
}

// ProtocolLibFor da la versión de ProtocolLib que corre con ese Java: la 5 pide Java 17, la 4.8 corre en Java 8.
// Fijas y con suma, bajadas de github.com (sin la API).
func ProtocolLibFor(java int) *Plugin {
	v, hex := "4.8.0", "95d73b881b5184bbc9629b8b1a6828f0996b754bcaa37197f2d478031cce1683"
	if java >= 17 {
		v, hex = "5.4.0", "ee2e7ab9b5386f2d103081c4d108e61b1035df2ca692b53d6e2409fb1f5caccf"
	}
	return &Plugin{ID: "pl", Name: "ProtocolLib", Version: v, File: "ProtocolLib.jar",
		URL: "https://github.com/dmulloy2/ProtocolLib/releases/download/" + v + "/ProtocolLib.jar", Sum: Sum{"sha256", hex}}
}
