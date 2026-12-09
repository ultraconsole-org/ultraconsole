package account

import (
	"net/netip"
	"strings"
)

// Client es quién hace la petición: se guarda en sesiones y accesos para poder reconocerlos.
type Client struct {
	IP    string
	Agent string
}

// Device resume el User-Agent en algo legible, como "Chrome · Windows".
func (c Client) Device() string { return DeviceLabel(c.Agent) }

// Network es la red desde la que llega el cliente, para reconocer un equipo recordado.
// En IPv4 es la IP exacta. En IPv6 es el prefijo /64: los equipos cambian la parte final de su
// dirección cada pocas horas por privacidad, pero el /64 es el de la conexión de casa u oficina.
func (c Client) Network() string {
	ip, err := netip.ParseAddr(c.IP)
	if err != nil {
		return c.IP
	}
	ip = ip.Unmap()
	if ip.Is4() {
		return ip.String()
	}
	p, _ := ip.Prefix(64)
	return p.String()
}

func DeviceLabel(ua string) string {
	browser := firstMatch(ua, [][2]string{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
		{"curl/", "curl"},
	})
	os := firstMatch(ua, [][2]string{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"Mac OS X", "macOS"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	})
	switch {
	case browser != "" && os != "":
		return browser + " · " + os
	case browser != "":
		return browser
	case os != "":
		return os
	}
	return "Dispositivo desconocido"
}

func firstMatch(s string, table [][2]string) string {
	for _, t := range table {
		if strings.Contains(s, t[0]) {
			return t[1]
		}
	}
	return ""
}
