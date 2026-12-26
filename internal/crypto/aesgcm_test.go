package crypto

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOrCreateMasterKey(t *testing.T) {
	dir := t.TempDir()
	k1, err := LoadOrCreateMasterKey("", dir)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	if len(k1) != KeySize {
		t.Fatalf("unexpected key len: %d", len(k1))
	}
	keyFile := filepath.Join(dir, masterKeyFile)
	if _, err := os.Stat(keyFile); err != nil {
		t.Fatalf("master key file missing: %v", err)
	}
	k2, err := LoadOrCreateMasterKey("", dir)
	if err != nil {
		t.Fatalf("reload key: %v", err)
	}
	if !bytes.Equal(k1, k2) {
		t.Fatalf("reloaded key differs from generated key")
	}

	// Hex env key
	hexKey := hex.EncodeToString(k1)
	k3, err := LoadOrCreateMasterKey(hexKey, dir)
	if err != nil || !bytes.Equal(k1, k3) {
		t.Fatalf("hex env key mismatch: %v", err)
	}

	// Base64 env key
	b64Key := base64.StdEncoding.EncodeToString(k1)
	k4, err := LoadOrCreateMasterKey(b64Key, dir)
	if err != nil || !bytes.Equal(k1, k4) {
		t.Fatalf("base64 env key mismatch: %v", err)
	}

	// Passphrase env key
	k5, err := LoadOrCreateMasterKey("my-secret-passphrase", dir)
	if err != nil || len(k5) != KeySize {
		t.Fatalf("passphrase key invalid: %v len=%d", err, len(k5))
	}
}

func TestEncryptDecryptRoundTripAndTamper(t *testing.T) {
	dir := t.TempDir()
	k1, _ := LoadOrCreateMasterKey("", dir)
	c1, err := NewCipher(k1)
	if err != nil {
		t.Fatalf("new cipher: %v", err)
	}
	plain := []byte("sk-live-super-secret-token-123456")
	e1, err := c1.Encrypt(plain)
	if err != nil {
		t.Fatalf("encrypt 1: %v", err)
	}
	e2, err := c1.Encrypt(plain)
	if err != nil {
		t.Fatalf("encrypt 2: %v", err)
	}
	if e1 == e2 {
		t.Fatalf("expected unique random nonces")
	}
	if !strings.HasPrefix(e1, encPrefix) {
		t.Fatalf("missing prefix: %s", e1)
	}
	got, err := c1.Decrypt(e1)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("decrypt mismatch: %v %q", err, got)
	}

	// Tampered ciphertext rejected
	tampered := e1[:len(e1)-2] + "AA"
	if _, err := c1.Decrypt(tampered); err == nil {
		t.Fatalf("expected tampered ciphertext error")
	}

	// Wrong key rejected
	k2, _ := LoadOrCreateMasterKey("another-key", dir)
	c2, _ := NewCipher(k2)
	if _, err := c2.Decrypt(e1); err == nil {
		t.Fatalf("expected wrong-key decryption error")
	}
}

func TestEncryptDecryptMapAndMaskMerge(t *testing.T) {
	k, _ := LoadOrCreateMasterKey("unit-test-key", t.TempDir())
	c, _ := NewCipher(k)

	orig := map[string]string{
		"access_key": "AKIA1234567890ABCD",
		"secret_key": "topsecretvalue9999",
		"sa_json":    `{"client_email":"finops@proj.iam.gserviceaccount.com","private_key":"abc"}`,
	}
	enc, err := c.EncryptMap(orig)
	if err != nil {
		t.Fatalf("encrypt map: %v", err)
	}
	dec, err := c.DecryptMap(enc)
	if err != nil {
		t.Fatalf("decrypt map: %v", err)
	}
	if dec["access_key"] != orig["access_key"] || dec["secret_key"] != orig["secret_key"] {
		t.Fatalf("map mismatch: %#v", dec)
	}

	if got := MaskSecret(""); got != "" {
		t.Fatalf("empty mask: %q", got)
	}
	if got := MaskSecret("abc"); got != "****" {
		t.Fatalf("short mask: %q", got)
	}
	if got := MaskSecret("AKIA1234567890ABCD"); got != "****ABCD" {
		t.Fatalf("long mask: %q", got)
	}
	if got := MaskSecret(orig["sa_json"]); !strings.Contains(got, "SA JSON") || !strings.HasPrefix(got, "****") {
		t.Fatalf("sa json mask unexpected: %q", got)
	}

	merged := MergeSecrets(orig, map[string]string{
		"access_key": "****ABCD",
		"secret_key": "",
		"new_key":    "fresh-value",
	})
	if merged["access_key"] != orig["access_key"] {
		t.Fatalf("expected masked field preserved, got %q", merged["access_key"])
	}
	if merged["secret_key"] != orig["secret_key"] {
		t.Fatalf("expected empty field preserved, got %q", merged["secret_key"])
	}
	if merged["new_key"] != "fresh-value" {
		t.Fatalf("expected new field saved, got %q", merged["new_key"])
	}
}
