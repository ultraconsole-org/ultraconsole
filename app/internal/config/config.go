// Package config lee y escribe la configuración del panel (/etc/ultraconsole/config.toml).
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

const (
	Dir        = "/etc/ultraconsole"
	File       = Dir + "/config.toml"
	SecretFile = Dir + "/secret.key"
	BinPath    = "/usr/local/bin/ultraconsole"
	// ArchDir guarda los binarios de las otras arquitecturas (ultraconsole-linux-<arch>), para dárselos al
	// agente de una máquina que no es como la del panel.
	ArchDir    = "/usr/local/lib/ultraconsole"
	Unit       = "ultraconsole.service"
	SystemUser = "ultraconsole"
)

// HTTPS: cómo llega el tráfico cifrado al panel.
const (
	HTTPSNone  = "none"  // Sin HTTPS: red local o pruebas.
	HTTPSProxy = "proxy" // Detrás de Caddy, Nginx o Cloudflare, que ponen el certificado.
	HTTPSAuto  = "auto"  // El panel pide el certificado a Let's Encrypt.
)

type Config struct {
	// Dirección y puerto donde escucha el panel. Con HTTPS automático se ignora el puerto: usa 80 y 443.
	Listen string `toml:"listen"`
	// URL con la que se abre el panel; se usa en los enlaces de invitación.
	PublicURL string `toml:"public_url"`
	HTTPS     string `toml:"https"`
	Domain    string `toml:"domain,omitempty"`
	// Datos del panel: base de datos, Java descargado, respaldos.
	DataDir string `toml:"data_dir"`
	// Carpeta donde viven los servidores de Minecraft.
	ServersDir string `toml:"servers_dir"`
	// Prefijo de las unidades de systemd de cada servidor (uc-survival.service). Solo cambia en instancias de prueba.
	UnitPrefix string `toml:"unit_prefix,omitempty"`
	// Socket del ayudante root.
	HelperSocket string `toml:"helper_socket,omitempty"`
	// NoAutoUpdate desactiva la instalación automática de versiones nuevas (se elige al instalar; después se
	// cambia desde Ajustes del panel, que manda sobre esto).
	NoAutoUpdate bool `toml:"no_auto_update,omitempty"`
}

func (c *Config) DBPath() string    { return filepath.Join(c.DataDir, "panel.db") }
func (c *Config) JavaDir() string   { return filepath.Join(c.DataDir, "java") }
func (c *Config) BackupDir() string { return filepath.Join(c.DataDir, "backups") }
func (c *Config) UploadDir() string { return filepath.Join(c.DataDir, "uploads") }
func (c *Config) BuildDir() string  { return filepath.Join(c.DataDir, "buildtools") }

func (c *Config) Prefix() string {
	if c.UnitPrefix == "" {
		return "uc-"
	}
	return c.UnitPrefix
}

func (c *Config) Helper() string {
	if c.HelperSocket == "" {
		return "/run/ultraconsole/helper.sock"
	}
	return c.HelperSocket
}

func Default() Config {
	return Config{
		Listen:     "0.0.0.0:8800",
		HTTPS:      HTTPSNone,
		DataDir:    "/var/lib/ultraconsole",
		ServersDir: "/srv/ultraconsole",
	}
}

func Load(path string) (*Config, error) {
	c := Default()
	if _, err := toml.DecodeFile(path, &c); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no hay configuración en %s: ¿falta ejecutar 'ultraconsole install'?", path)
		}
		return nil, fmt.Errorf("leer %s: %w", path, err)
	}
	return &c, nil
}

func Save(path string, c *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintln(f, "# UltraConsole. Tras editar este archivo: systemctl restart ultraconsole")
	return toml.NewEncoder(f).Encode(c)
}

// EnsureSecret crea la clave con la que se cifran los secretos de 2FA. Si se pierde, hay que volver a enlazar el 2FA.
func EnsureSecret(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		return hex.DecodeString(string(b))
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

/* ---------- Agente ---------- */

// El agente vive en las máquinas remotas: no tiene panel ni cuentas, solo administra los servidores de su
// máquina por orden del panel, con el que mantiene una conexión saliente cifrada.
const (
	AgentFile    = Dir + "/agent.toml"
	AgentKeyFile = Dir + "/agent.key"
	AgentUnit    = "ultraconsole-agent.service"
)

type Agent struct {
	// URL del panel al que se conecta (la misma con la que se abre en el navegador).
	PanelURL string `toml:"panel_url"`
	// Lo asigna el panel al vincular.
	NodeID string `toml:"node_id"`
	Name   string `toml:"name"`
	// Clave pública del panel (base64). Solo se acepta un panel que la demuestre.
	PanelKey     string `toml:"panel_key"`
	DataDir      string `toml:"data_dir"`
	ServersDir   string `toml:"servers_dir"`
	UnitPrefix   string `toml:"unit_prefix,omitempty"`
	HelperSocket string `toml:"helper_socket,omitempty"`
}

// Config es lo que usa el gestor de servidores del agente.
func (a *Agent) Config() *Config {
	return &Config{DataDir: a.DataDir, ServersDir: a.ServersDir, UnitPrefix: a.UnitPrefix, HelperSocket: a.HelperSocket, HTTPS: HTTPSNone}
}

func (a *Agent) DBPath() string { return a.Config().DBPath() }

func LoadAgent(path string) (*Agent, error) {
	d := Default()
	a := Agent{DataDir: d.DataDir, ServersDir: d.ServersDir}
	if _, err := toml.DecodeFile(path, &a); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no hay configuración del agente en %s", path)
		}
		return nil, fmt.Errorf("leer %s: %w", path, err)
	}
	return &a, nil
}

func SaveAgent(path string, a *Agent) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintln(f, "# Agente de UltraConsole. Tras editar este archivo: systemctl restart ultraconsole-agent")
	return toml.NewEncoder(f).Encode(a)
}
