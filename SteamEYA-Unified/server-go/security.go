package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/fernet/fernet-go"
	"golang.org/x/crypto/scrypt"
)

// ---------- 密码哈希（兼容 Python scrypt / nodescrypt / salt:sha256 / 旧云游戏格式）----------
func scryptHex(password, saltHex string, dkLen int) string {
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return ""
	}
	dk, err := scrypt.Key([]byte(password), salt, 1<<14, 8, 1, dkLen)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(dk)
}

func hashPassword(password string) string {
	salt := randomHex(16)
	return "scrypt$" + salt + "$" + scryptHex(password, salt, 32)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func verifyPassword(password, stored string) bool {
	if stored == "" {
		return false
	}
	switch {
	case strings.HasPrefix(stored, "scrypt$"):
		parts := strings.SplitN(stored, "$", 3)
		if len(parts) != 3 {
			return false
		}
		calc := scryptHex(password, parts[1], 32)
		return subtle.ConstantTimeCompare([]byte(calc), []byte(parts[2])) == 1
	case strings.HasPrefix(stored, "nodescrypt$"):
		parts := strings.SplitN(stored, "$", 3)
		if len(parts) != 3 {
			return false
		}
		dk, err := scrypt.Key([]byte(password), []byte(parts[1]), 1<<14, 8, 1, 64)
		if err != nil {
			return false
		}
		return hmac.Equal([]byte(hex.EncodeToString(dk)), []byte(parts[2]))
	case strings.Contains(stored, ":"):
		parts := strings.SplitN(stored, ":", 2)
		sum := sha256.Sum256([]byte(parts[0] + password))
		return hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(parts[1]))
	default:
		sum := sha256.Sum256([]byte("cloud_genshin_salt_v1" + password))
		return hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(stored))
	}
}

func needsRehash(stored string) bool { return !strings.HasPrefix(stored, "scrypt$") }

// ---------- JWT HS256 ----------
type tokenPayload struct {
	Sub      string `json:"sub"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
	Ver      int64  `json:"ver"`
	Iat      int64  `json:"iat"`
	Exp      int64  `json:"exp"`
}

var jwtSecret string

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func createAccessToken(userID int64, username string, isAdmin bool, ver int64, expireMinutes int) string {
	if expireMinutes <= 0 {
		expireMinutes = 60 * 24 * 7
	}
	header := `{"alg":"HS256","typ":"JWT"}`
	payload, _ := json.Marshal(tokenPayload{
		Sub: fmt.Sprint(userID), Username: username, IsAdmin: isAdmin, Ver: ver,
		Iat: nowS(), Exp: nowS() + int64(expireMinutes)*60,
	})
	seg := b64url([]byte(header)) + "." + b64url(payload)
	mac := hmac.New(sha256.New, []byte(jwtSecret))
	mac.Write([]byte(seg))
	return seg + "." + b64url(mac.Sum(nil))
}

func decodeAccessToken(token string) *tokenPayload {
	i := strings.LastIndex(token, ".")
	if i < 0 {
		return nil
	}
	seg, sig := token[:i], token[i+1:]
	mac := hmac.New(sha256.New, []byte(jwtSecret))
	mac.Write([]byte(seg))
	expected := b64url(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(sig)) {
		return nil
	}
	parts := strings.Split(seg, ".")
	if len(parts) != 2 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var p tokenPayload
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	if p.Exp < nowS() {
		return nil
	}
	return &p
}

// ---------- Fernet（与 Python cryptography.Fernet 兼容）----------
var (
	fernetKeyOnce sync.Once
	fernetKey     *fernet.Key
)

func loadFernetKey(cfg *Config) *fernet.Key {
	fernetKeyOnce.Do(func() {
		raw, err := os.ReadFile(cfg.KeyPath)
		if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
			buf := make([]byte, 32)
			_, _ = rand.Read(buf)
			enc := base64.URLEncoding.EncodeToString(buf)
			key, err := fernet.DecodeKey(enc)
			if err != nil {
				return
			}
			fernetKey = key
			_ = os.WriteFile(cfg.KeyPath, []byte(enc), 0o600)
			return
		}
		key, err := fernet.DecodeKey(strings.TrimSpace(string(raw)))
		if err != nil {
			fmt.Printf("解析 master.key 失败: %v\n", err)
			return
		}
		fernetKey = key
	})
	return fernetKey
}

func encryptBlob(cfg *Config, v any) ([]byte, error) {
	key := loadFernetKey(cfg)
	if key == nil {
		return nil, fmt.Errorf("master.key 未初始化")
	}
	raw, _ := json.Marshal(v)
	tok, err := fernet.EncryptAndSign(raw, key)
	if err != nil {
		return nil, err
	}
	return tok, nil
}

func decryptBlob(cfg *Config, data []byte) (any, error) {
	key := loadFernetKey(cfg)
	if key == nil {
		return nil, fmt.Errorf("master.key 未初始化")
	}
	raw := fernet.VerifyAndDecrypt(data, 0, []*fernet.Key{key})
	if raw == nil {
		return nil, fmt.Errorf("Cookie 解密失败")
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return v, nil
}
