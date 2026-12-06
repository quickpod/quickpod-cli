// Package volumekey makes and opens the keys of encrypted network volumes,
// the same way the console does (frontend src/utils/volumeKey.ts), so a volume
// made by either can be attached by the other:
//
//	K    = 32 random bytes; sent as base64(K) in the one request that attaches
//	KEK  = PBKDF2-HMAC-SHA256(UTF-8 of the passphrase exactly as typed,
//	       16-byte random salt, 600,000 iterations), 256 bits
//	wrapped_key = AES-256-GCM(KEK, 12-byte random nonce, K), 32 + 16 bytes
//
// The platform stores only the wrapped form. Nothing here logs, and no error
// carries a passphrase or a key.
package volumekey

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
)

const (
	KDF              = "pbkdf2-sha256"
	KDFIterations    = 600000
	MaxKDFIterations = 10000000
	KeyBytes         = 32
	SaltBytes        = 16
	NonceBytes       = 12
	WrappedKeyBytes  = KeyBytes + 16
)

// Material is what the platform stores of a volume key, as the API takes and
// returns it.
type Material struct {
	WrappedKey    string `json:"wrapped_key"`
	KeySalt       string `json:"key_salt"`
	KeyNonce      string `json:"key_nonce"`
	KDF           string `json:"kdf"`
	KDFIterations int    `json:"kdf_iterations"`
}

var (
	// ErrWrongPassphrase: the passphrase does not open this volume.
	ErrWrongPassphrase = errors.New("wrong passphrase")
	// ErrKeyMaterial: the stored key material is missing or not in the expected form.
	ErrKeyMaterial = errors.New("the key material of this volume cannot be used")
)

// pbkdf2SHA256 is PBKDF2 (RFC 8018) with HMAC-SHA256. Written out here because
// the module's Go version predates crypto/pbkdf2; the tests hold it to the
// RFC 7914 vectors and to the console's fixed vectors.
func pbkdf2SHA256(password, salt []byte, iterations, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	var counter [4]byte
	u := make([]byte, hashLen)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(counter[:], uint32(block))
		prf.Write(counter[:])
		u = prf.Sum(u[:0])
		t := make([]byte, hashLen)
		copy(t, u)
		for i := 1; i < iterations; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func zero(buffers ...[]byte) {
	for _, buffer := range buffers {
		for i := range buffer {
			buffer[i] = 0
		}
	}
}

func gcm(kek []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// decodeExact decodes canonical standard base64 (with padding) of exactly
// want bytes, the rule of the API and of the console.
func decodeExact(value string, want int) ([]byte, bool) {
	raw, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != want || base64.StdEncoding.EncodeToString(raw) != value {
		return nil, false
	}
	return raw, true
}

// GenerateKey returns a new volume key: 32 random bytes.
func GenerateKey() ([]byte, error) {
	key := make([]byte, KeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// EncodeKey is the 44 characters of standard base64 the API takes as volume_key.
func EncodeKey(key []byte) (string, error) {
	if len(key) != KeyBytes {
		return "", ErrKeyMaterial
	}
	return base64.StdEncoding.EncodeToString(key), nil
}

// WrapWith wraps key with a given salt and nonce. Only Wrap and the tests
// (fixed vectors) call it: a salt or a nonce is never reused.
func WrapWith(key []byte, passphrase string, salt, nonce []byte) (Material, error) {
	if len(key) != KeyBytes || len(salt) != SaltBytes || len(nonce) != NonceBytes || passphrase == "" {
		return Material{}, ErrKeyMaterial
	}
	kek := pbkdf2SHA256([]byte(passphrase), salt, KDFIterations, 32)
	defer zero(kek)
	aead, err := gcm(kek)
	if err != nil {
		return Material{}, ErrKeyMaterial
	}
	wrapped := aead.Seal(nil, nonce, key, nil)
	if len(wrapped) != WrappedKeyBytes {
		return Material{}, ErrKeyMaterial
	}
	return Material{
		WrappedKey:    base64.StdEncoding.EncodeToString(wrapped),
		KeySalt:       base64.StdEncoding.EncodeToString(salt),
		KeyNonce:      base64.StdEncoding.EncodeToString(nonce),
		KDF:           KDF,
		KDFIterations: KDFIterations,
	}, nil
}

// Wrap wraps a volume key with the passphrase: a fresh random salt and nonce
// every time.
func Wrap(key []byte, passphrase string) (Material, error) {
	salt := make([]byte, SaltBytes)
	nonce := make([]byte, NonceBytes)
	if _, err := rand.Read(salt); err != nil {
		return Material{}, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return Material{}, err
	}
	return WrapWith(key, passphrase, salt, nonce)
}

// Unwrap opens a volume key. A passphrase that does not fit gives
// ErrWrongPassphrase (AES-GCM authenticates: a wrong key cannot produce a
// result); material the API would not have stored gives ErrKeyMaterial.
func Unwrap(material Material, passphrase string) ([]byte, error) {
	wrapped, okWrapped := decodeExact(material.WrappedKey, WrappedKeyBytes)
	salt, okSalt := decodeExact(material.KeySalt, SaltBytes)
	nonce, okNonce := decodeExact(material.KeyNonce, NonceBytes)
	if !okWrapped || !okSalt || !okNonce || material.KDF != KDF ||
		material.KDFIterations < KDFIterations || material.KDFIterations > MaxKDFIterations {
		return nil, ErrKeyMaterial
	}
	if passphrase == "" {
		return nil, ErrWrongPassphrase
	}
	kek := pbkdf2SHA256([]byte(passphrase), salt, material.KDFIterations, 32)
	defer zero(kek)
	aead, err := gcm(kek)
	if err != nil {
		return nil, ErrKeyMaterial
	}
	key, err := aead.Open(nil, nonce, wrapped, nil)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	if len(key) != KeyBytes {
		zero(key)
		return nil, ErrKeyMaterial
	}
	return key, nil
}

// UnwrapForRequest unwraps and encodes in one step, for the requests that
// carry volume_key. The bytes are cleared here.
func UnwrapForRequest(material Material, passphrase string) (string, error) {
	key, err := Unwrap(material, passphrase)
	if err != nil {
		return "", err
	}
	defer zero(key)
	return EncodeKey(key)
}
