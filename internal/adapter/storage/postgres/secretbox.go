package postgres

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"strings"
)

type encryptedEnvelope struct {
	EncV1 string `json:"__enc_v1"`
}

func resolveConfigKey() []byte {
	for _, envName := range []string{"CONFIG_ENCRYPTION_KEY", "ENCRYPTION_KEY", "WEBHOOK_SIGNING_SECRET", "API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			sum := sha256.Sum256([]byte("cfg-aes256gcm:" + v))
			return sum[:]
		}
	}
	return nil
}

// encryptConfigJSON encrypts provider credentials at rest using AES-256-GCM
// wrapped in a valid JSONB object `{"__enc_v1":"<base64>"}`.
func encryptConfigJSON(cfg map[string]string) ([]byte, error) {
	if len(cfg) == 0 {
		return []byte("{}"), nil
	}
	plain, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	key := resolveConfigKey()
	if len(key) == 0 {
		return plain, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, plain, nil)
	return json.Marshal(encryptedEnvelope{EncV1: base64.StdEncoding.EncodeToString(sealed)})
}

// decryptConfigJSON transparently decrypts AES-256-GCM envelopes and stays
// backward-compatible with legacy plaintext JSONB rows.
func decryptConfigJSON(raw []byte) map[string]string {
	out := make(map[string]string)
	if len(raw) == 0 {
		return out
	}
	var env encryptedEnvelope
	if err := json.Unmarshal(raw, &env); err == nil && env.EncV1 != "" {
		key := resolveConfigKey()
		if len(key) > 0 {
			if sealed, err := base64.StdEncoding.DecodeString(env.EncV1); err == nil {
				if block, err := aes.NewCipher(key); err == nil {
					if gcm, err := cipher.NewGCM(block); err == nil && len(sealed) > gcm.NonceSize() {
						ns := gcm.NonceSize()
						if plain, err := gcm.Open(nil, sealed[:ns], sealed[ns:], nil); err == nil {
							_ = json.Unmarshal(plain, &out)
							return out
						}
					}
				}
			}
		}
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}
