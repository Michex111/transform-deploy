package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
)

// Sealer encrypts and authenticates small values kept in browser cookies
// (AES-256-GCM). Each purpose gets its own derived key, and the cookie name is
// bound as associated data, so a value sealed for one cookie cannot be replayed
// as another.
type Sealer struct {
	Secret  []byte
	Purpose string
}

func (s Sealer) aead() (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, s.Secret, nil, "transform-cp sealed cookie v1: "+s.Purpose, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encodes v as JSON and seals it.
func (s Sealer) Seal(v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	gcm, err := s.aead()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(gcm.Seal(nonce, nonce, plain, []byte(s.Purpose))), nil
}

// Open reverses Seal; any tampering, truncation or foreign cookie is an error.
func (s Sealer) Open(sealed string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return err
	}
	gcm, err := s.aead()
	if err != nil {
		return err
	}
	if len(raw) < gcm.NonceSize() {
		return errors.New("sealed value too short")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(s.Purpose))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// EncryptBytes seals raw bytes, binding aad (for example a row id) so a ciphertext
// cannot be moved to another row. The result is nonce || ciphertext.
func (s Sealer) EncryptBytes(plain, aad []byte) ([]byte, error) {
	gcm, err := s.aead()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, append([]byte(s.Purpose+"|"), aad...)), nil
}

// DecryptBytes reverses EncryptBytes.
func (s Sealer) DecryptBytes(sealed, aad []byte) ([]byte, error) {
	gcm, err := s.aead()
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("sealed value too short")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], append([]byte(s.Purpose+"|"), aad...))
}
