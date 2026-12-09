package mc

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
)

// NBT: lo justo para leer level.dat y playerdata (comprimidos con gzip) sin depender de nada.
// Los compuestos quedan como map[string]any, las listas como []any y los números con su tipo de Go.

const maxNBT = 64 << 20

// ReadNBTFile lee un archivo NBT (gzip, zlib o sin comprimir) y devuelve su compuesto raíz.
func ReadNBTFile(path string) (map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReader(io.LimitReader(f, maxNBT))
	head, _ := br.Peek(2)
	var r io.Reader = br
	switch {
	case len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b:
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	case len(head) == 2 && head[0] == 0x78:
		z, err := zlib.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		r = z
	}
	b, err := io.ReadAll(io.LimitReader(r, maxNBT))
	if err != nil {
		return nil, err
	}
	return ParseNBT(b)
}

func ParseNBT(b []byte) (map[string]any, error) {
	d := &nbtDec{r: bytes.NewReader(b)}
	t, err := d.u8()
	if err != nil {
		return nil, err
	}
	if t != 10 {
		return nil, errors.New("nbt: la raíz no es un compuesto")
	}
	if _, err := d.str(); err != nil {
		return nil, err
	}
	v, err := d.payload(10, 0)
	if err != nil {
		return nil, err
	}
	return v.(map[string]any), nil
}

type nbtDec struct{ r *bytes.Reader }

func (d *nbtDec) u8() (byte, error) { return d.r.ReadByte() }
func (d *nbtDec) n(k int) ([]byte, error) {
	if k < 0 || k > d.r.Len() {
		return nil, errors.New("nbt: tamaño no válido")
	}
	b := make([]byte, k)
	_, err := io.ReadFull(d.r, b)
	return b, err
}
func (d *nbtDec) i16() (int16, error) {
	b, err := d.n(2)
	if err != nil {
		return 0, err
	}
	return int16(binary.BigEndian.Uint16(b)), nil
}
func (d *nbtDec) i32() (int32, error) {
	b, err := d.n(4)
	if err != nil {
		return 0, err
	}
	return int32(binary.BigEndian.Uint32(b)), nil
}
func (d *nbtDec) i64() (int64, error) {
	b, err := d.n(8)
	if err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b)), nil
}
func (d *nbtDec) str() (string, error) {
	l, err := d.i16()
	if err != nil {
		return "", err
	}
	b, err := d.n(int(uint16(l)))
	return string(b), err
}

func (d *nbtDec) payload(t byte, depth int) (any, error) {
	if depth > 512 {
		return nil, errors.New("nbt: demasiado anidado")
	}
	switch t {
	case 1:
		b, err := d.u8()
		return int8(b), err
	case 2:
		return d.i16()
	case 3:
		return d.i32()
	case 4:
		return d.i64()
	case 5:
		v, err := d.i32()
		return math.Float32frombits(uint32(v)), err
	case 6:
		v, err := d.i64()
		return math.Float64frombits(uint64(v)), err
	case 7:
		l, err := d.i32()
		if err != nil {
			return nil, err
		}
		return d.n(int(l))
	case 8:
		return d.str()
	case 9:
		et, err := d.u8()
		if err != nil {
			return nil, err
		}
		l, err := d.i32()
		if err != nil || l < 0 || int(l) > d.r.Len()+1 {
			return nil, errors.New("nbt: lista no válida")
		}
		out := make([]any, 0, l)
		for i := 0; i < int(l); i++ {
			v, err := d.payload(et, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 10:
		m := map[string]any{}
		for {
			ct, err := d.u8()
			if err != nil {
				return nil, err
			}
			if ct == 0 {
				return m, nil
			}
			name, err := d.str()
			if err != nil {
				return nil, err
			}
			v, err := d.payload(ct, depth+1)
			if err != nil {
				return nil, err
			}
			m[name] = v
		}
	case 11, 12:
		l, err := d.i32()
		if err != nil || l < 0 {
			return nil, errors.New("nbt: arreglo no válido")
		}
		size := 4
		if t == 12 {
			size = 8
		}
		b, err := d.n(int(l) * size)
		if err != nil {
			return nil, err
		}
		out := make([]int64, l)
		for i := range out {
			if size == 4 {
				out[i] = int64(int32(binary.BigEndian.Uint32(b[i*4:])))
			} else {
				out[i] = int64(binary.BigEndian.Uint64(b[i*8:]))
			}
		}
		return out, nil
	}
	return nil, errors.New("nbt: tipo desconocido")
}

/* Acceso cómodo a lo leído. */

// NBTPath baja por compuestos: NBTPath(root, "Data", "WorldGenSettings", "seed").
func NBTPath(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// NBTInt convierte cualquier número NBT a int64.
func NBTInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case float32:
		return int64(x), true
	case float64:
		return int64(x), true
	}
	return 0, false
}

// NBTFloat convierte cualquier número NBT a float64.
func NBTFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float32:
		return float64(x), true
	case float64:
		return x, true
	}
	if n, ok := NBTInt(v); ok {
		return float64(n), true
	}
	return 0, false
}
