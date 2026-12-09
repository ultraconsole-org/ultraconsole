package auth

import (
	"crypto/rand"
	"strings"
)

const RecoveryCodeCount = 10

// Sin 0/o, 1/l/i: se leen y se copian a mano sin confusiones.
const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// NewRecoveryCodes genera códigos con forma xxxx-xxxx. Se muestran una vez; en la base se guarda su hash.
func NewRecoveryCodes() []string {
	codes := make([]string, RecoveryCodeCount)
	for i := range codes {
		b := make([]byte, 8)
		rand.Read(b)
		for j := range b {
			b[j] = recoveryAlphabet[int(b[j])%len(recoveryAlphabet)]
		}
		codes[i] = string(b[:4]) + "-" + string(b[4:])
	}
	return codes
}

// NormalizeRecoveryCode acepta el código con o sin guion, espacios o mayúsculas.
func NormalizeRecoveryCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if strings.ContainsRune(recoveryAlphabet, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
