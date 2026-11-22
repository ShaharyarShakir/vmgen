package ai

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// A gateway key lets one tool, VM or container use the AI gateway and nothing else.
// Each is created for a purpose, shown once, kept only as a hash, and can be revoked on its own.

// KeyInfo is what is kept about a key (never the key itself).
type KeyInfo struct {
	ID      string `json:"id"`   // first 8 hex digits of the hash, safe to show
	Hash    string `json:"hash"` // sha256 of the key
	Label   string `json:"label"`
	Created string `json:"created"`
}

// KeyPrefix starts every gateway key, so it is easy to recognise.
const KeyPrefix = "vmgw-"

var keyMu sync.Mutex

func keyFile(base string) string { return filepath.Join(base, ".ai", "gateway-keys.json") }

func hashKey(k string) string { s := sha256.Sum256([]byte(k)); return hex.EncodeToString(s[:]) }

func loadKeys(base string) []KeyInfo {
	var l []KeyInfo
	if b, err := os.ReadFile(keyFile(base)); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

func saveKeys(base string, l []KeyInfo) error {
	if err := os.MkdirAll(filepath.Dir(keyFile(base)), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(l, "", "  ")
	return os.WriteFile(keyFile(base), b, 0o600)
}

// NewKey makes a key for label. The key is returned once and cannot be read back later.
func NewKey(base, label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > 60 {
		return "", errors.New("give the key a short label, like 'dev-vm' (up to 60 characters)")
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	key := KeyPrefix + hex.EncodeToString(buf)
	h := hashKey(key)
	keyMu.Lock()
	defer keyMu.Unlock()
	l := append(loadKeys(base), KeyInfo{ID: h[:8], Hash: h, Label: label, Created: time.Now().Format("2006-01-02 15:04")})
	return key, saveKeys(base, l)
}

// ValidKey reports whether key is an active gateway key.
func ValidKey(base, key string) bool {
	if !strings.HasPrefix(key, KeyPrefix) {
		return false
	}
	h := hashKey(key)
	ok := false
	for _, k := range loadKeys(base) {
		if subtle.ConstantTimeCompare([]byte(k.Hash), []byte(h)) == 1 {
			ok = true
		}
	}
	return ok
}

// Keys lists the keys, newest first.
func Keys(base string) []KeyInfo {
	l := loadKeys(base)
	sort.SliceStable(l, func(i, j int) bool { return l[i].Created > l[j].Created })
	return l
}

// RevokeKey removes the key with this ID.
func RevokeKey(base, id string) error {
	keyMu.Lock()
	defer keyMu.Unlock()
	l := loadKeys(base)
	var out []KeyInfo
	for _, k := range l {
		if k.ID != id {
			out = append(out, k)
		}
	}
	if len(out) == len(l) {
		return errors.New("no such key")
	}
	return saveKeys(base, out)
}
