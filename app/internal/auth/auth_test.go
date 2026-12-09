package auth

import (
	"bytes"
	"testing"
	"time"
)

// Vectores del RFC 6238 (apéndice B) para SHA-1, recortados a 6 dígitos.
func TestTOTPMatchesRFC6238(t *testing.T) {
	totp := NewTOTP([]byte("12345678901234567890"))
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"}
	for unix, want := range cases {
		step, ok := totp.Verify(want, time.Unix(unix, 0), 0)
		if !ok || step != unix/30 {
			t.Errorf("t=%d: el código %s debía valer (paso %d, ok %v)", unix, want, step, ok)
		}
	}
}

func TestTOTPRejectsReuseAndWrongCodes(t *testing.T) {
	totp := NewTOTP(NewTOTPSecret())
	now := time.Now()
	code := totp.codeAt(now.Unix() / 30)
	step, ok := totp.Verify(code, now, 0)
	if !ok {
		t.Fatal("el código actual debía valer")
	}
	if _, ok := totp.Verify(code, now, step); ok {
		t.Error("el mismo código no debe servir dos veces")
	}
	if _, ok := totp.Verify("12345", now, 0); ok {
		t.Error("5 dígitos no deben valer")
	}
	old := totp.codeAt(now.Unix()/30 - 3)
	if _, ok := totp.Verify(old, now, 0); ok {
		t.Error("un código de hace 90 s no debe valer")
	}
}

func TestPasswordHashing(t *testing.T) {
	h, err := HashPassword("una-clave-larga")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "una-clave-larga") || CheckPassword(h, "otra-clave-larga") {
		t.Error("la verificación de contraseña no coincide")
	}
	if err := ValidatePassword("corta", "a@b.co"); err == nil {
		t.Error("una contraseña corta debía rechazarse")
	}
	if err := ValidatePassword("mariana-2026-x", "mariana@b.co"); err == nil {
		t.Error("una contraseña con el email debía rechazarse")
	}
}

func TestSealerRoundTrip(t *testing.T) {
	s, _ := NewSealer(bytes.Repeat([]byte{7}, 32))
	sealed := s.Seal([]byte("secreto"))
	plain, err := s.Open(sealed)
	if err != nil || string(plain) != "secreto" {
		t.Fatalf("no se recuperó el secreto: %v", err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := s.Open(sealed); err == nil {
		t.Error("un dato alterado no debe descifrarse")
	}
}

func TestLimiterBlocksAndExpires(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	now := time.Now()
	for i := 0; i < 3; i++ {
		l.Fail("k", now)
	}
	if blocked, _ := l.Blocked("k", now); !blocked {
		t.Error("tras 3 fallos debía bloquear")
	}
	if blocked, _ := l.Blocked("k", now.Add(61*time.Second)); blocked {
		t.Error("pasada la ventana debía desbloquear")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes()
	if len(codes) != RecoveryCodeCount {
		t.Fatalf("se esperaban %d códigos", RecoveryCodeCount)
	}
	if NormalizeRecoveryCode(" ABCD-efgh ") != "abcdefgh" {
		t.Error("la normalización debe ignorar mayúsculas, espacios y guion")
	}
}
