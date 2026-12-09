package mc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Cambios puntuales en level.dat. El lector de nbt.go simplifica tipos (listas vacías, arreglos), así que
// reescribir el archivo desde ese mapa podría dañarlo. Aquí se trabaja sobre los bytes: se ubica la etiqueta
// a cambiar y se reemplaza solo ese tramo; el resto del archivo queda idéntico.

type nbtSpan struct {
	t       byte
	name    string
	start   int // inicio de la etiqueta (byte de tipo)
	payload int // inicio del contenido
	end     int // fin de la etiqueta
}

func nbtSkip(b []byte, off int, t byte, depth int) (int, error) {
	if depth > 512 {
		return 0, errors.New("nbt: demasiado anidado")
	}
	need := func(n int) error {
		if n < 0 || off+n > len(b) {
			return errors.New("nbt: archivo cortado")
		}
		return nil
	}
	u32 := func() (int, error) {
		if err := need(4); err != nil {
			return 0, err
		}
		v := int(int32(binary.BigEndian.Uint32(b[off:])))
		off += 4
		if v < 0 {
			return 0, errors.New("nbt: largo negativo")
		}
		return v, nil
	}
	switch t {
	case 1:
		return off + 1, need(1)
	case 2:
		return off + 2, need(2)
	case 3, 5:
		return off + 4, need(4)
	case 4, 6:
		return off + 8, need(8)
	case 7:
		n, err := u32()
		if err != nil {
			return 0, err
		}
		return off + n, need(n)
	case 8:
		if err := need(2); err != nil {
			return 0, err
		}
		n := int(binary.BigEndian.Uint16(b[off:]))
		off += 2
		return off + n, need(n)
	case 9:
		if err := need(1); err != nil {
			return 0, err
		}
		et := b[off]
		off++
		n, err := u32()
		if err != nil {
			return 0, err
		}
		for i := 0; i < n; i++ {
			if off, err = nbtSkip(b, off, et, depth+1); err != nil {
				return 0, err
			}
		}
		return off, nil
	case 10:
		_, endAt, err := nbtChildren(b, off, depth+1)
		if err != nil {
			return 0, err
		}
		return endAt + 1, nil
	case 11, 12:
		n, err := u32()
		if err != nil {
			return 0, err
		}
		size := 4
		if t == 12 {
			size = 8
		}
		return off + n*size, need(n * size)
	}
	return 0, errors.New("nbt: tipo desconocido")
}

// nbtChildren recorre un compuesto cuyo contenido empieza en off. Devuelve sus etiquetas y la posición del
// byte de cierre (TAG_End).
func nbtChildren(b []byte, off, depth int) ([]nbtSpan, int, error) {
	var out []nbtSpan
	for {
		if off >= len(b) {
			return nil, 0, errors.New("nbt: compuesto sin cerrar")
		}
		t := b[off]
		if t == 0 {
			return out, off, nil
		}
		if off+3 > len(b) {
			return nil, 0, errors.New("nbt: archivo cortado")
		}
		nl := int(binary.BigEndian.Uint16(b[off+1:]))
		if off+3+nl > len(b) {
			return nil, 0, errors.New("nbt: archivo cortado")
		}
		sp := nbtSpan{t: t, name: string(b[off+3 : off+3+nl]), start: off, payload: off + 3 + nl}
		end, err := nbtSkip(b, sp.payload, t, depth)
		if err != nil {
			return nil, 0, err
		}
		sp.end = end
		out = append(out, sp)
		off = end
	}
}

func nbtName(buf *bytes.Buffer, t byte, name string) {
	buf.WriteByte(t)
	binary.Write(buf, binary.BigEndian, uint16(len(name)))
	buf.WriteString(name)
}

func nbtStringList(name string, items []string) []byte {
	var buf bytes.Buffer
	nbtName(&buf, 9, name)
	buf.WriteByte(8)
	binary.Write(&buf, binary.BigEndian, int32(len(items)))
	for _, s := range items {
		binary.Write(&buf, binary.BigEndian, uint16(len(s)))
		buf.WriteString(s)
	}
	return buf.Bytes()
}

// SetDataPacks cambia Data.DataPacks.Enabled y Disabled de un level.dat ya descomprimido.
func SetDataPacks(raw []byte, enabled, disabled []string) ([]byte, error) {
	if len(raw) < 3 || raw[0] != 10 {
		return nil, errors.New("nbt: la raíz no es un compuesto")
	}
	rootPayload := 3 + int(binary.BigEndian.Uint16(raw[1:]))
	kids, _, err := nbtChildren(raw, rootPayload, 0)
	if err != nil {
		return nil, err
	}
	var data *nbtSpan
	for i := range kids {
		if kids[i].name == "Data" && kids[i].t == 10 {
			data = &kids[i]
		}
	}
	if data == nil {
		return nil, errors.New("level.dat no tiene la sección Data")
	}
	dkids, dEnd, err := nbtChildren(raw, data.payload, 1)
	if err != nil {
		return nil, err
	}
	var payload bytes.Buffer
	var dp *nbtSpan
	for i := range dkids {
		if dkids[i].name == "DataPacks" && dkids[i].t == 10 {
			dp = &dkids[i]
		}
	}
	if dp != nil {
		pkids, _, err := nbtChildren(raw, dp.payload, 2)
		if err != nil {
			return nil, err
		}
		for _, k := range pkids {
			if k.name != "Enabled" && k.name != "Disabled" {
				payload.Write(raw[k.start:k.end])
			}
		}
	}
	payload.Write(nbtStringList("Enabled", enabled))
	payload.Write(nbtStringList("Disabled", disabled))
	payload.WriteByte(0)

	var out bytes.Buffer
	if dp != nil {
		out.Write(raw[:dp.payload])
		out.Write(payload.Bytes())
		out.Write(raw[dp.end:])
	} else {
		out.Write(raw[:dEnd])
		nbtName(&out, 10, "DataPacks")
		out.Write(payload.Bytes())
		out.Write(raw[dEnd:])
	}
	return out.Bytes(), nil
}

// ReadNBTRaw devuelve el contenido descomprimido de un archivo NBT con gzip.
func ReadNBTRaw(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(io.LimitReader(f, maxNBT))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	return io.ReadAll(io.LimitReader(gz, maxNBT))
}

// WriteNBTRaw guarda con gzip sin dejar el archivo a medias: escribe a un temporal y lo cambia de nombre.
// Lo que había queda como <archivo>_old, igual que hace Minecraft.
func WriteNBTRaw(path string, raw []byte) error {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".uc-tmp")
	if err := os.WriteFile(tmp, buf.Bytes(), 0o640); err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil {
		os.WriteFile(path+"_old", old, 0o640)
	}
	return os.Rename(tmp, path)
}
