package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	KeySize       = 32
	encPrefix     = "enc:v1:"
	masterKeyFile = ".master.key"
	maskPrefix    = "****"
)

// Cipher wraps AES-256-GCM encryption/decryption using a 32-byte master key.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher builds an AES-256-GCM cipher from a 32-byte key.
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("invalid master key length: got %d, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// LoadOrCreateMasterKey reads MASTER_KEY from env, or reads/generates <dataDir>/.master.key (0600).
func LoadOrCreateMasterKey(envKey, dataDir string) ([]byte, error) {
	if trimmed := strings.TrimSpace(envKey); trimmed != "" {
		return decodeKeyMaterial(trimmed), nil
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("ensure data dir %s: %w", dataDir, err)
	}
	keyPath := filepath.Join(dataDir, masterKeyFile)
	if raw, err := os.ReadFile(keyPath); err == nil {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed != "" {
			return decodeKeyMaterial(trimmed), nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read master key file: %w", err)
	}

	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	encoded := hex.EncodeToString(key) + "\n"

	tmpFile, err := os.CreateTemp(dataDir, ".master.key.tmp-*")
	if err != nil {
		return nil, fmt.Errorf("create temp master key file: %w", err)
	}
	tmpName := tmpFile.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return nil, fmt.Errorf("chmod temp master key file: %w", err)
	}
	if _, err := tmpFile.WriteString(encoded); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return nil, fmt.Errorf("write temp master key file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return nil, fmt.Errorf("sync temp master key file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return nil, fmt.Errorf("close temp master key file: %w", err)
	}
	if err := os.Rename(tmpName, keyPath); err != nil {
		cleanup()
		return nil, fmt.Errorf("rename master key file: %w", err)
	}
	return key, nil
}

func decodeKeyMaterial(raw string) []byte {
	// 64 hex chars => 32 bytes directly.
	if len(raw) == KeySize*2 {
		if b, err := hex.DecodeString(raw); err == nil && len(b) == KeySize {
			return b
		}
	}
	// Standard or URL base64 encoding yielding 32 bytes.
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == KeySize {
		return b
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil && len(b) == KeySize {
		return b
	}
	// Arbitrary passphrase => deterministic SHA-256 key derivation.
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// Encrypt encrypts plaintext into "enc:v1:<base64(nonce||ciphertext)>".
func (c *Cipher) Encrypt(plaintext []byte) (string, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	ciphertext := c.aead.Seal(nonce, nonce, plaintext, nil)
	return encPrefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}

// Decrypt decodes and decrypts a string previously produced by Encrypt.
func (c *Cipher) Decrypt(encoded string) ([]byte, error) {
	if encoded == "" {
		return []byte{}, nil
	}
	if !strings.HasPrefix(encoded, encPrefix) {
		return nil, errors.New("invalid encrypted payload prefix")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, encPrefix))
	if err != nil {
		return nil, fmt.Errorf("decode base64 ciphertext: %w", err)
	}
	ns := c.aead.NonceSize()
	if len(raw) < ns {
		return nil, errors.New("ciphertext shorter than nonce")
	}
	nonce, ct := raw[:ns], raw[ns:]
	plaintext, err := c.aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt aes-gcm: %w", err)
	}
	return plaintext, nil
}

// EncryptString encrypts a UTF-8 string.
func (c *Cipher) EncryptString(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	return c.Encrypt([]byte(s))
}

// DecryptString decrypts into a UTF-8 string.
func (c *Cipher) DecryptString(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	b, err := c.Decrypt(encoded)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// EncryptMap serializes a string map to JSON and encrypts it.
func (c *Cipher) EncryptMap(m map[string]string) (string, error) {
	if len(m) == 0 {
		return "", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("marshal secrets map: %w", err)
	}
	return c.Encrypt(b)
}

// DecryptMap decrypts and deserializes a string map.
func (c *Cipher) DecryptMap(encoded string) (map[string]string, error) {
	if strings.TrimSpace(encoded) == "" {
		return map[string]string{}, nil
	}
	b, err := c.Decrypt(encoded)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("unmarshal secrets map: %w", err)
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

// MaskSecret returns a masked representation showing only the trailing 4 characters.
// For JSON credentials (e.g. GCP Service Account JSON), it labels client_email when available.
func MaskSecret(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			if email, ok := obj["client_email"].(string); ok && email != "" {
				tail := email
				if len(email) > 4 {
					tail = email[len(email)-4:]
				}
				return maskPrefix + tail + " (SA JSON)"
			}
			return maskPrefix + "json"
		}
	}
	if len(trimmed) <= 4 {
		return maskPrefix
	}
	return maskPrefix + trimmed[len(trimmed)-4:]
}

// MaskMap returns a new map with every secret value masked.
func MaskMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if strings.TrimSpace(v) != "" {
			out[k] = MaskSecret(v)
		}
	}
	return out
}

// IsMasked reports whether a string looks like a masked placeholder.
func IsMasked(v string) bool {
	return strings.HasPrefix(strings.TrimSpace(v), maskPrefix)
}

// MergeSecrets merges incoming updates onto existing secrets, keeping the existing
// value whenever incoming is empty or still masked.
func MergeSecrets(existing, incoming map[string]string) map[string]string {
	out := make(map[string]string, len(existing)+len(incoming))
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range incoming {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || IsMasked(trimmed) {
			// Keep existing value if present.
			continue
		}
		out[k] = v
	}
	return out
}
