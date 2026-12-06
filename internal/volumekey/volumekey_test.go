package volumekey

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func seq(from, length int) []byte {
	out := make([]byte, length)
	for i := range out {
		out[i] = byte(from + i)
	}
	return out
}

// PBKDF2-HMAC-SHA256 vectors of RFC 7914 section 11.
func TestPBKDF2SHA256RFCVectors(t *testing.T) {
	for _, v := range []struct {
		password, salt string
		iterations     int
		want           string
	}{
		{"passwd", "salt", 1, "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783"},
		{"Password", "NaCl", 80000, "4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56a1d425a1225833549adb841b51c9b3176a272bdebba1d078478f62b397f33c8d"},
	} {
		got := pbkdf2SHA256([]byte(v.password), []byte(v.salt), v.iterations, 64)
		if hex.EncodeToString(got) != v.want {
			t.Errorf("%s/%s/%d: %x", v.password, v.salt, v.iterations, got)
		}
	}
}

// The console's fixed vectors (frontend scripts/test-volume-key.mjs, computed
// independently with Python hashlib + AESGCM). Reproducing them is what makes
// a volume created here openable in the console, and the other way round.
func TestConsoleFixedVectors(t *testing.T) {
	key := seq(32, 32)
	material, err := WrapWith(key, "correct horse battery staple", seq(0, 16), seq(16, 12))
	if err != nil {
		t.Fatalf("wrap: %v", err)
	}
	if material.WrappedKey != "LDNf5jTajlDjk7Pj4N5a1SEJqNeyUuCc+wkh0fSEftBnyySRkFI3AwrO8vjXF3fb" {
		t.Errorf("wrapped key: %s", material.WrappedKey)
	}
	if material.KeySalt != "AAECAwQFBgcICQoLDA0ODw==" || material.KeyNonce != "EBESExQVFhcYGRob" {
		t.Errorf("salt / nonce: %s %s", material.KeySalt, material.KeyNonce)
	}
	if material.KDF != "pbkdf2-sha256" || material.KDFIterations != 600000 {
		t.Errorf("kdf: %s %d", material.KDF, material.KDFIterations)
	}
	if encoded, _ := EncodeKey(key); encoded != "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8=" {
		t.Errorf("encoded key: %s", encoded)
	}
	// The stored form, as the console wrote it, opens here.
	opened, err := Unwrap(Material{
		WrappedKey: "LDNf5jTajlDjk7Pj4N5a1SEJqNeyUuCc+wkh0fSEftBnyySRkFI3AwrO8vjXF3fb",
		KeySalt:    "AAECAwQFBgcICQoLDA0ODw==", KeyNonce: "EBESExQVFhcYGRob",
		KDF: "pbkdf2-sha256", KDFIterations: 600000,
	}, "correct horse battery staple")
	if err != nil || !bytes.Equal(opened, key) {
		t.Errorf("unwrap of the console's form: %x %v", opened, err)
	}
	unicode, err := WrapWith(key, "pässwörd-ключ-鍵-0123", seq(0, 16), seq(16, 12))
	if err != nil || unicode.WrappedKey != "rRk2gS2+0KKYW6kuA52pxD0WsCjKDl8hTJdm4xhBESUnt+BQ9Fyt+2kEz64ge5F6" {
		t.Errorf("passphrase as UTF-8: %s %v", unicode.WrappedKey, err)
	}
}

func TestWrapUnwrap(t *testing.T) {
	key, err := GenerateKey()
	if err != nil || len(key) != 32 {
		t.Fatalf("generate: %v", err)
	}
	other, _ := GenerateKey()
	if bytes.Equal(key, other) {
		t.Fatalf("two keys are equal")
	}
	passphrase := "a long passphrase for the test"
	material, err := Wrap(key, passphrase)
	if err != nil {
		t.Fatalf("wrap: %v", err)
	}
	for name, c := range map[string]struct {
		value string
		bytes int
	}{"wrapped": {material.WrappedKey, 48}, "salt": {material.KeySalt, 16}, "nonce": {material.KeyNonce, 12}} {
		raw, err := base64.StdEncoding.Strict().DecodeString(c.value)
		if err != nil || len(raw) != c.bytes {
			t.Errorf("%s is not canonical base64 of %d bytes", name, c.bytes)
		}
	}
	encoded, _ := EncodeKey(key)
	if strings.Contains(material.WrappedKey, encoded) {
		t.Errorf("the key is in the material")
	}
	opened, err := Unwrap(material, passphrase)
	if err != nil || !bytes.Equal(opened, key) {
		t.Fatalf("unwrap: %v", err)
	}
	if forRequest, err := UnwrapForRequest(material, passphrase); err != nil || forRequest != encoded {
		t.Errorf("for request: %v", err)
	}
	again, _ := Wrap(key, passphrase)
	if again.KeySalt == material.KeySalt || again.KeyNonce == material.KeyNonce || again.WrappedKey == material.WrappedKey {
		t.Errorf("a second wrap reused a salt or a nonce")
	}

	for name, wrong := range map[string]string{"case": "a long passphrase for the tesT", "empty": "", "trailing space": passphrase + " "} {
		if _, err := Unwrap(material, wrong); !errors.Is(err, ErrWrongPassphrase) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Unwrap(material, "not-the-passphrase"); err == nil || strings.Contains(err.Error(), "not-the-passphrase") {
		t.Errorf("the error carries the input: %v", err)
	}
	flip := func(value string) string {
		raw, _ := base64.StdEncoding.DecodeString(value)
		raw[0] ^= 1
		return base64.StdEncoding.EncodeToString(raw)
	}
	altered := material
	altered.WrappedKey = flip(material.WrappedKey)
	if _, err := Unwrap(altered, passphrase); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("altered wrapped key: %v", err)
	}
	altered = material
	altered.KeySalt = flip(material.KeySalt)
	if _, err := Unwrap(altered, passphrase); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("altered salt: %v", err)
	}
	for name, change := range map[string]func(*Material){
		"empty":            func(m *Material) { *m = Material{} },
		"another kdf":      func(m *Material) { m.KDF = "argon2id" },
		"fewer iterations": func(m *Material) { m.KDFIterations = 1000 },
		"short salt":       func(m *Material) { m.KeySalt = "AAECAwQFBgc=" },
		"no padding":       func(m *Material) { m.KeySalt = strings.TrimRight(m.KeySalt, "=") },
	} {
		bad := material
		change(&bad)
		if _, err := Unwrap(bad, passphrase); !errors.Is(err, ErrKeyMaterial) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Wrap(key, ""); !errors.Is(err, ErrKeyMaterial) {
		t.Errorf("empty passphrase wrapped: %v", err)
	}
	if _, err := Wrap(make([]byte, 16), passphrase); !errors.Is(err, ErrKeyMaterial) {
		t.Errorf("short key wrapped: %v", err)
	}
}
