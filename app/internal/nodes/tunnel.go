// Package nodes une el panel con los agentes de otras máquinas.
//
// El agente abre la conexión hacia el panel (la máquina remota no abre ningún puerto). Sobre esa conexión
// va un TLS propio con claves fijadas en los dos lados: el agente solo acepta al panel con el que se
// vinculó y el panel solo acepta a ese agente. Da igual si el panel usa HTTP, un certificado autofirmado o
// está detrás de un proxy: nadie en el medio puede leer ni hacerse pasar por ninguno de los dos.
// Dentro del túnel, el panel le hace peticiones HTTP/2 al agente, que responde con la misma API que el panel
// usa para sus servidores locales. Los permisos los decide siempre el panel antes de reenviar.
package nodes

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"os"
	"strings"
	"time"
)

const (
	upgradeProto = "ultraconsole-agent"
	// Ruta con la que el agente pide el túnel.
	ConnectPath = "/api/nodes/connect"
	JoinPath    = "/api/nodes/join"
)

// PanelKey deriva la clave del panel de su clave de cifrado: no hace falta otro archivo.
func PanelKey(secret []byte) ed25519.PrivateKey {
	h := sha256.Sum256(append([]byte("ultraconsole node key v1:"), secret...))
	return ed25519.NewKeyFromSeed(h[:])
}

// LoadOrCreateKey lee la clave del agente (o la crea la primera vez).
func LoadOrCreateKey(path string) (ed25519.PrivateKey, error) {
	if b, err := os.ReadFile(path); err == nil {
		seed, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, errors.New("la clave del agente está dañada: " + path)
		}
		return ed25519.NewKeyFromSeed(seed), nil
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(seed)), 0o600); err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func EncodeKey(k ed25519.PublicKey) string { return base64.StdEncoding.EncodeToString(k) }

func DecodeKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("clave pública no válida")
	}
	return ed25519.PublicKey(b), nil
}

// Fingerprint: los primeros 12 bytes del sha256 de la clave, en base64url. Va dentro del código de
// vinculación, así el agente comprueba que habla con el panel que generó el código.
func Fingerprint(k ed25519.PublicKey) string {
	h := sha256.Sum256(k)
	return base64.RawURLEncoding.EncodeToString(h[:12])
}

func selfCert(k ed25519.PrivateKey) (tls.Certificate, error) {
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "ultraconsole"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(20 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     []string{"ultraconsole"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, k.Public(), k)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, nil
}

// pinned acepta solo un certificado con esa clave exacta (no hay autoridad que valga).
func pinned(want ed25519.PublicKey) func([][]byte, [][]*x509.Certificate) error {
	return func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) == 0 {
			return errors.New("el otro extremo no presentó certificado")
		}
		c, err := x509.ParseCertificate(raw[0])
		if err != nil {
			return err
		}
		pk, ok := c.PublicKey.(ed25519.PublicKey)
		if !ok || !pk.Equal(want) {
			return errors.New("la clave del otro extremo no es la vinculada")
		}
		return nil
	}
}

func serverTLS(cert tls.Certificate, peer ed25519.PublicKey) *tls.Config {
	return &tls.Config{
		Certificates:          []tls.Certificate{cert},
		ClientAuth:            tls.RequireAnyClientCert,
		VerifyPeerCertificate: pinned(peer),
		MinVersion:            tls.VersionTLS13,
		NextProtos:            []string{"h2"},
	}
}

func clientTLS(cert tls.Certificate, peer ed25519.PublicKey) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		// La cadena no se valida contra ninguna autoridad: se valida la clave fijada.
		InsecureSkipVerify:    true,
		VerifyPeerCertificate: pinned(peer),
		MinVersion:            tls.VersionTLS13,
		NextProtos:            []string{"h2"},
		ServerName:            "ultraconsole",
	}
}
