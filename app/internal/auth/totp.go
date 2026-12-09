package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP según RFC 6238: SHA-1, 6 dígitos y pasos de 30 s, lo que entienden todas las apps de autenticación.
const (
	totpPeriod = 30
	totpDigits = 6
	// Se acepta el paso anterior y el siguiente para tolerar relojes desfasados unos segundos.
	totpSkew = 1
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

type TOTP struct{ secret []byte }

func NewTOTP(secret []byte) TOTP { return TOTP{secret: secret} }

// NewTOTPSecret genera 160 bits aleatorios, el tamaño que recomienda el RFC 4226.
func NewTOTPSecret() []byte {
	s := make([]byte, 20)
	rand.Read(s)
	return s
}

// Base32 es la clave que se escribe a mano en la app cuando no se puede escanear.
func (t TOTP) Base32() string { return b32.EncodeToString(t.secret) }

// URI es lo que va dentro del código QR.
func (t TOTP) URI(issuer, account string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {t.Base32()}, "issuer": {issuer}, "digits": {fmt.Sprint(totpDigits)}, "period": {fmt.Sprint(totpPeriod)}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// CodeAt es el código que mostraría la app en ese momento.
func (t TOTP) CodeAt(at time.Time) string { return t.codeAt(at.Unix() / totpPeriod) }

// TOTPFromBase32 reconstruye la clave a partir de lo que se escribe a mano en la app.
func TOTPFromBase32(s string) (TOTP, error) {
	b, err := b32.DecodeString(strings.ToUpper(strings.ReplaceAll(s, " ", "")))
	return TOTP{secret: b}, err
}

func (t TOTP) codeAt(step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, t.secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1_000_000)
}

// Verify devuelve el paso de tiempo del código si es válido. Quien llama guarda ese paso para que
// el mismo código no se pueda usar dos veces (lastStep).
func (t TOTP) Verify(code string, now time.Time, lastStep int64) (step int64, ok bool) {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for d := int64(-totpSkew); d <= totpSkew; d++ {
		s := cur + d
		if s <= lastStep {
			continue
		}
		if hmac.Equal([]byte(t.codeAt(s)), []byte(code)) {
			return s, true
		}
	}
	return 0, false
}
