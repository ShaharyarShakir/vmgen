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
	"syscall"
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
	Expires string `json:"expires,omitempty"` // RFC 3339; empty: until revoked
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
	// replace the file in one step: the gateway reads it on every request
	tmp, err := os.CreateTemp(filepath.Dir(keyFile(base)), "keys-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), keyFile(base))
}

// changeKeys rewrites the list under a lock that also holds across processes (the CLI and the web server both
// write it; without the lock a revoked key could come back).
func changeKeys(base string, change func([]KeyInfo) ([]KeyInfo, error)) error {
	keyMu.Lock()
	defer keyMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(keyFile(base)), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(keyFile(base)+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	l, err := change(loadKeys(base))
	if err != nil {
		return err
	}
	return saveKeys(base, l)
}

// NewKey makes a key for label. The key is returned once and cannot be read back later.
func NewKey(base, label string) (string, error) { return newKey(base, label, time.Time{}) }

// NewRunKey makes a key that stops working after ttl, even if nothing revokes it (a crashed agent run).
func NewRunKey(base, label string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errors.New("a run key needs a lifetime")
	}
	return newKey(base, label, time.Now().Add(ttl))
}

func newKey(base, label string, expires time.Time) (string, error) {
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
	info := KeyInfo{ID: h[:8], Hash: h, Label: label, Created: time.Now().Format("2006-01-02 15:04")}
	if !expires.IsZero() {
		info.Expires = expires.UTC().Format(time.RFC3339)
	}
	return key, changeKeys(base, func(l []KeyInfo) ([]KeyInfo, error) { return append(l, info), nil })
}

// expired is true for a key past its time, and for one whose time cannot be read.
func (k KeyInfo) expired(now time.Time) bool {
	if k.Expires == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, k.Expires)
	return err != nil || !now.Before(t)
}

// KeyID is the safe-to-show name of a key, as listed by Keys and taken by RevokeKey.
func KeyID(key string) string { return hashKey(key)[:8] }

// ValidKey reports whether key is an active gateway key.
func ValidKey(base, key string) bool {
	if !strings.HasPrefix(key, KeyPrefix) {
		return false
	}
	h := hashKey(key)
	ok := false
	for _, k := range loadKeys(base) {
		if subtle.ConstantTimeCompare([]byte(k.Hash), []byte(h)) == 1 && !k.expired(time.Now()) {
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
	return changeKeys(base, func(l []KeyInfo) ([]KeyInfo, error) {
		var out []KeyInfo
		for _, k := range l {
			if k.ID != id {
				out = append(out, k)
			}
		}
		if len(out) == len(l) {
			return nil, errors.New("no such key")
		}
		return out, nil
	})
}
