package mc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ProxyAdvanced son los ajustes del proxy que no forman parte de la red: puerto, compresión y protocolo PROXY.
type ProxyAdvanced struct {
	Port        int  `json:"port"`
	Compression int  `json:"compression"`
	HAProxy     bool `json:"haproxy"`
}

// tomlIn lee una clave dentro de [section] ("" = nivel superior).
func tomlIn(text, section, key string) (string, bool) {
	cur := ""
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			cur = strings.Trim(t, "[]")
			continue
		}
		if cur != section {
			continue
		}
		if k, v, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == key {
			v = strings.TrimSpace(v)
			if i := strings.Index(v, " #"); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
			return strings.Trim(v, `"`), true
		}
	}
	return "", false
}

// setTomlIn cambia una clave dentro de [section]; si no está, la agrega al final de la sección.
func setTomlIn(text, section, key, value string) string {
	lines := strings.Split(text, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "["+section+"]" {
			start = i
			break
		}
	}
	if start < 0 {
		return strings.TrimRight(text, "\n") + "\n\n[" + section + "]\n" + key + " = " + value + "\n"
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "[") {
			end = i
			break
		}
		if k, _, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = key + " = " + value
			return strings.Join(lines, "\n")
		}
	}
	ins := end
	for ins > start+1 && strings.TrimSpace(lines[ins-1]) == "" {
		ins--
	}
	out := append([]string{}, lines[:ins]...)
	out = append(out, key+" = "+value)
	out = append(out, lines[ins:]...)
	return strings.Join(out, "\n")
}

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func mapSet(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, scalar(key), v)
}

func bungeeListener(doc *yaml.Node) *yaml.Node {
	if doc == nil || len(doc.Content) == 0 {
		return nil
	}
	l := mapGet(doc.Content[0], "listeners")
	if l == nil || l.Kind != yaml.SequenceNode || len(l.Content) == 0 {
		return nil
	}
	return l.Content[0]
}

// ReadProxyAdvanced lee los ajustes de velocity.toml o config.yml de BungeeCord.
func ReadProxyAdvanced(dir, software string) (ProxyAdvanced, error) {
	out := ProxyAdvanced{Compression: 256}
	if software == Velocity {
		b, err := os.ReadFile(filepath.Join(dir, "velocity.toml"))
		if err != nil {
			return out, err
		}
		text := string(b)
		if v, ok := tomlIn(text, "", "bind"); ok {
			if _, p, ok := strings.Cut(v, ":"); ok {
				out.Port, _ = strconv.Atoi(p)
			}
		}
		if v, ok := tomlIn(text, "advanced", "compression-threshold"); ok {
			out.Compression, _ = strconv.Atoi(v)
		}
		if v, ok := tomlIn(text, "advanced", "haproxy-protocol"); ok {
			out.HAProxy = v == "true"
		}
		return out, nil
	}
	doc, err := loadYAML(filepath.Join(dir, "config.yml"))
	if err != nil {
		return out, err
	}
	if len(doc.Content) > 0 {
		if n := mapGet(doc.Content[0], "network_compression_threshold"); n != nil {
			out.Compression, _ = strconv.Atoi(n.Value)
		}
	}
	if l := bungeeListener(doc); l != nil {
		if n := mapGet(l, "host"); n != nil {
			if _, p, ok := strings.Cut(n.Value, ":"); ok {
				out.Port, _ = strconv.Atoi(p)
			}
		}
		if n := mapGet(l, "proxy_protocol"); n != nil {
			out.HAProxy = n.Value == "true"
		}
	}
	return out, nil
}

// WriteProxyAdvanced guarda los ajustes sin tocar el resto del archivo.
func WriteProxyAdvanced(dir, software string, a ProxyAdvanced) error {
	if software == Velocity {
		path := filepath.Join(dir, "velocity.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := setTomlTop(string(b), "bind", tomlString(fmt.Sprintf("0.0.0.0:%d", a.Port)))
		text = setTomlIn(text, "advanced", "compression-threshold", strconv.Itoa(a.Compression))
		text = setTomlIn(text, "advanced", "haproxy-protocol", strconv.FormatBool(a.HAProxy))
		return writeAtomic(path, []byte(text), 0o640)
	}
	path := filepath.Join(dir, "config.yml")
	doc, err := loadYAML(path)
	if err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return fmt.Errorf("config.yml está vacío")
	}
	mapSet(doc.Content[0], "network_compression_threshold", scalar(a.Compression))
	l := bungeeListener(doc)
	if l == nil {
		return fmt.Errorf("config.yml no tiene listeners")
	}
	mapSet(l, "host", scalar(fmt.Sprintf("0.0.0.0:%d", a.Port)))
	mapSet(l, "query_port", scalar(a.Port))
	mapSet(l, "proxy_protocol", scalar(a.HAProxy))
	return saveYAML(path, doc)
}
