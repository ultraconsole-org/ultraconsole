package mc

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// Status es la respuesta de un servidor a la lista de servidores del juego.
type Status struct {
	Online  int      `json:"online"`
	Max     int      `json:"max"`
	Players []string `json:"players,omitempty"`
	Version string   `json:"version"`
	Ms      int      `json:"ms"`
}

func writeVarInt(w *bytes.Buffer, v int) {
	u := uint32(v)
	for {
		if u&^0x7F == 0 {
			w.WriteByte(byte(u))
			return
		}
		w.WriteByte(byte(u&0x7F | 0x80))
		u >>= 7
	}
}

func readVarInt(r io.ByteReader) (int, error) {
	var n uint32
	for i := 0; i < 5; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		n |= uint32(b&0x7F) << (7 * i)
		if b&0x80 == 0 {
			return int(int32(n)), nil
		}
	}
	return 0, errors.New("varint demasiado largo")
}

func packet(id int, body []byte) []byte {
	var p bytes.Buffer
	writeVarInt(&p, id)
	p.Write(body)
	var out bytes.Buffer
	writeVarInt(&out, p.Len())
	out.Write(p.Bytes())
	return out.Bytes()
}

// Ping pregunta a un servidor (o proxy) cuántos jugadores tiene, como hace la lista de servidores del juego.
func Ping(host string, port int, timeout time.Duration) (*Status, error) {
	start := time.Now()
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))

	var hs bytes.Buffer
	writeVarInt(&hs, -1)
	writeVarInt(&hs, len(host))
	hs.WriteString(host)
	binary.Write(&hs, binary.BigEndian, uint16(port))
	writeVarInt(&hs, 1)
	if _, err := c.Write(append(packet(0, hs.Bytes()), packet(0, nil)...)); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	if _, err := readVarInt(r); err != nil {
		return nil, err
	}
	if id, err := readVarInt(r); err != nil || id != 0 {
		return nil, fmt.Errorf("respuesta inesperada")
	}
	n, err := readVarInt(r)
	if err != nil || n <= 0 || n > 1<<20 {
		return nil, fmt.Errorf("respuesta inválida")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	var resp struct {
		Version struct {
			Name string `json:"name"`
		} `json:"version"`
		Players struct {
			Online int `json:"online"`
			Max    int `json:"max"`
			Sample []struct {
				Name string `json:"name"`
			} `json:"sample"`
		} `json:"players"`
	}
	if err := json.Unmarshal(buf, &resp); err != nil {
		return nil, err
	}
	s := &Status{Online: resp.Players.Online, Max: resp.Players.Max, Version: resp.Version.Name, Ms: int(time.Since(start).Milliseconds())}
	for _, p := range resp.Players.Sample {
		s.Players = append(s.Players, p.Name)
	}
	return s, nil
}

// RCON manda un comando a un servidor con RCON activado. Sirve para avisar a los jugadores
// de un servidor que corre fuera del panel antes de detenerlo.
func RCON(host string, port int, password, command string, timeout time.Duration) (string, error) {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	send := func(id, typ int32, body string) error {
		var b bytes.Buffer
		binary.Write(&b, binary.LittleEndian, int32(10+len(body)))
		binary.Write(&b, binary.LittleEndian, id)
		binary.Write(&b, binary.LittleEndian, typ)
		b.WriteString(body)
		b.Write([]byte{0, 0})
		_, err := c.Write(b.Bytes())
		return err
	}
	recv := func() (int32, string, error) {
		var n, id, typ int32
		if err := binary.Read(c, binary.LittleEndian, &n); err != nil {
			return 0, "", err
		}
		if n < 10 || n > 1<<16 {
			return 0, "", errors.New("paquete RCON inválido")
		}
		binary.Read(c, binary.LittleEndian, &id)
		binary.Read(c, binary.LittleEndian, &typ)
		body := make([]byte, n-8)
		if _, err := io.ReadFull(c, body); err != nil {
			return 0, "", err
		}
		return id, string(bytes.TrimRight(body, "\x00")), nil
	}
	if err := send(1, 3, password); err != nil {
		return "", err
	}
	id, _, err := recv()
	if err != nil {
		return "", err
	}
	if id == -1 {
		return "", errors.New("la contraseña de RCON no es correcta")
	}
	if err := send(2, 2, command); err != nil {
		return "", err
	}
	_, out, err := recv()
	return out, err
}
