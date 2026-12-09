package servers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Cabezas de jugadores: se busca la skin en Mojang por nombre, se recorta la cara (con la capa del sombrero)
// y se guarda en data_dir/cache/heads. Los nombres sin cuenta premium (servidores offline) se recuerdan
// unas horas para no preguntar en cada carga; la interfaz muestra su avatar de siempre.

var (
	headName = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	headMu   sync.Mutex
	headWait = map[string]*sync.Mutex{}
	headHTTP = &http.Client{Timeout: 8 * time.Second}
)

const (
	headTTL   = 24 * time.Hour
	headNoTTL = 6 * time.Hour
)

// ErrNoHead: ese nombre no tiene skin en Mojang.
var ErrNoHead = fmt.Errorf("sin skin")

func (m *Manager) Head(ctx context.Context, name string) ([]byte, error) {
	if !headName.MatchString(name) {
		return nil, ErrNoHead
	}
	key := strings.ToLower(name)
	dir := filepath.Join(m.Cfg.DataDir, "cache", "heads")
	file := filepath.Join(dir, key+".png")
	none := filepath.Join(dir, key+".none")
	fresh := func(p string, ttl time.Duration) bool {
		st, err := os.Stat(p)
		return err == nil && time.Since(st.ModTime()) < ttl
	}
	if fresh(file, headTTL) {
		return os.ReadFile(file)
	}
	if fresh(none, headNoTTL) {
		return nil, ErrNoHead
	}
	// Una sola búsqueda a la vez por nombre.
	headMu.Lock()
	lk := headWait[key]
	if lk == nil {
		lk = &sync.Mutex{}
		headWait[key] = lk
	}
	headMu.Unlock()
	lk.Lock()
	defer lk.Unlock()
	if fresh(file, headTTL) {
		return os.ReadFile(file)
	}
	os.MkdirAll(dir, 0o750)
	out, err := fetchHead(ctx, name)
	if err == ErrNoHead {
		os.WriteFile(none, nil, 0o640)
		return nil, err
	}
	if err != nil {
		// Sin red: si hay una copia vieja, sirve.
		if b, e := os.ReadFile(file); e == nil {
			return b, nil
		}
		return nil, err
	}
	os.Remove(none)
	os.WriteFile(file, out, 0o640)
	return out, nil
}

func headGet(ctx context.Context, url string, v any) (int, []byte, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "UltraConsole")
	res, err := headHTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return res.StatusCode, nil, err
	}
	if v != nil && res.StatusCode == 200 {
		err = json.Unmarshal(b, v)
	}
	return res.StatusCode, b, err
}

func fetchHead(ctx context.Context, name string) ([]byte, error) {
	var prof struct {
		ID string `json:"id"`
	}
	code, _, err := headGet(ctx, "https://api.mojang.com/users/profiles/minecraft/"+name, &prof)
	if err != nil {
		return nil, err
	}
	if code == 204 || code == 404 || prof.ID == "" {
		return nil, ErrNoHead
	}
	if code != 200 {
		return nil, fmt.Errorf("mojang respondió %d", code)
	}
	var sess struct {
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"properties"`
	}
	code, _, err = headGet(ctx, "https://sessionserver.mojang.com/session/minecraft/profile/"+prof.ID, &sess)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, fmt.Errorf("mojang respondió %d", code)
	}
	var skinURL string
	for _, p := range sess.Properties {
		if p.Name != "textures" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(p.Value)
		if err != nil {
			continue
		}
		var t struct {
			Textures struct {
				Skin struct {
					URL string `json:"url"`
				} `json:"SKIN"`
			} `json:"textures"`
		}
		if json.Unmarshal(raw, &t) == nil {
			skinURL = t.Textures.Skin.URL
		}
	}
	if skinURL == "" {
		return nil, ErrNoHead // skin por defecto
	}
	skinURL = strings.Replace(skinURL, "http://", "https://", 1)
	code, raw, err := headGet(ctx, skinURL, nil)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, fmt.Errorf("skin: %d", code)
	}
	skin, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return renderHead(skin)
}

// renderHead recorta la cara (8,8) y le pone encima el sombrero (40,8), escalado a 64×64 sin suavizar.
func renderHead(skin image.Image) ([]byte, error) {
	b := skin.Bounds()
	if b.Dx() < 64 || b.Dy() < 32 {
		return nil, ErrNoHead
	}
	sc := b.Dx() / 64 // skins HD
	face := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	pick := func(ox, oy, x, y int) color.Color {
		return skin.At(b.Min.X+(ox+x)*sc, b.Min.Y+(oy+y)*sc)
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			c := color.NRGBAModel.Convert(pick(8, 8, x, y)).(color.NRGBA)
			c.A = 255
			face.SetNRGBA(x, y, c)
		}
	}
	hat := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			hat.Set(x, y, pick(40, 8, x, y))
		}
	}
	draw.Draw(face, face.Bounds(), hat, image.Point{}, draw.Over)
	const k = 8
	out := image.NewNRGBA(image.Rect(0, 0, 8*k, 8*k))
	for y := 0; y < 8*k; y++ {
		for x := 0; x < 8*k; x++ {
			out.SetNRGBA(x, y, face.NRGBAAt(x/k, y/k))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
