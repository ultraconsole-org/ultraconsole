package mc

import (
	"os"
	"path/filepath"
	"strings"
)

// Props es un server.properties que conserva el orden, los comentarios y las claves que no se tocan.
type Props struct {
	lines []string
}

func ParseProps(text string) *Props {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	p := &Props{}
	if text != "" {
		p.lines = strings.Split(text, "\n")
	}
	return p
}

func ReadProps(path string) (*Props, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseProps(string(b)), nil
}

func splitProp(line string) (key, val string, ok bool) {
	t := strings.TrimSpace(line)
	if t == "" || t[0] == '#' || t[0] == '!' {
		return "", "", false
	}
	i := strings.IndexAny(t, "=:")
	if i < 0 {
		return t, "", true
	}
	return strings.TrimSpace(t[:i]), strings.TrimSpace(t[i+1:]), true
}

func (p *Props) Get(key string) (string, bool) {
	for _, l := range p.lines {
		if k, v, ok := splitProp(l); ok && k == key {
			return unescapeProp(v), true
		}
	}
	return "", false
}

func (p *Props) Value(key, def string) string {
	if v, ok := p.Get(key); ok {
		return v
	}
	return def
}

func (p *Props) Set(key, val string) {
	line := key + "=" + escapeProp(val)
	for i, l := range p.lines {
		if k, _, ok := splitProp(l); ok && k == key {
			p.lines[i] = line
			return
		}
	}
	p.lines = append(p.lines, line)
}

func (p *Props) String() string { return strings.Join(p.lines, "\n") + "\n" }

func (p *Props) Write(path string) error { return writeAtomic(path, []byte(p.String()), 0o640) }

func escapeProp(v string) string {
	return strings.NewReplacer("\\", "\\\\", "\n", "\\n", ":", "\\:", "=", "\\=").Replace(v)
}

func unescapeProp(v string) string {
	return strings.NewReplacer("\\\\", "\\", "\\n", "\n", "\\:", ":", "\\=", "=", "\\ ", " ").Replace(v)
}

// writeAtomic escribe a un temporal y lo renombra: si el proceso muere a mitad, el archivo anterior sigue intacto.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp := path + ".uc-tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// WriteFile es writeAtomic para otros paquetes.
func WriteFile(path string, data []byte) error { return writeAtomic(path, data, 0o640) }
