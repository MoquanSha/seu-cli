package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type responseCacheEntry struct {
	UpdatedAt time.Time `json:"updated_at"`
	Body      object    `json:"body"`
}

func responseCacheDir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("SEU_CLI_CACHE_DIR")); custom != "" {
		return custom, nil
	}
	home, err := currentHomeDir()
	if err != nil || home == "" {
		return "", err
	}
	return filepath.Join(home, ".seu-cli", "cache"), nil
}

func responseCacheBypassed(extraBypass bool) bool {
	if strings.TrimSpace(os.Getenv("SEU_CLI_CACHE_DIR")) != "" {
		return false
	}
	return callBrowserHook != nil || extraBypass
}

func responseCacheFilename(key string) string {
	rawPrefix := key
	if idx := strings.IndexByte(key, '|'); idx >= 0 {
		rawPrefix = key[:idx]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(rawPrefix)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
			if b.Len() >= 32 {
				break
			}
		}
	}
	prefix := strings.Trim(b.String(), "-_")
	if prefix == "" {
		prefix = "cache"
	}
	sum := sha256.Sum256([]byte(key))
	return prefix + "-" + hex.EncodeToString(sum[:8]) + ".json"
}

func readResponseCache(key string, ttl time.Duration, extraBypass bool) (object, bool) {
	if ttl <= 0 || responseCacheBypassed(extraBypass) {
		return nil, false
	}
	dir, err := responseCacheDir()
	if err != nil || dir == "" {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, responseCacheFilename(key)))
	if err != nil {
		return nil, false
	}
	var entry responseCacheEntry
	if json.Unmarshal(raw, &entry) != nil {
		return nil, false
	}
	if entry.UpdatedAt.IsZero() || time.Since(entry.UpdatedAt) > ttl {
		return nil, false
	}
	if entry.Body == nil || entry.Body["state"] != "ok" {
		return nil, false
	}
	delete(entry.Body, "space")
	return entry.Body, true
}

func writeResponseCache(key string, report object, extraBypass bool) {
	if report == nil || report["state"] != "ok" || responseCacheBypassed(extraBypass) {
		return
	}
	dir, err := responseCacheDir()
	if err != nil || dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	stored := make(object, len(report))
	for k, v := range report {
		if k == "space" {
			continue
		}
		stored[k] = v
	}
	data, err := json.Marshal(responseCacheEntry{
		UpdatedAt: time.Now().UTC(),
		Body:      stored,
	})
	if err != nil {
		return
	}
	target := filepath.Join(dir, responseCacheFilename(key))
	tmp, err := os.CreateTemp(dir, ".tmp-*.json")
	if err != nil {
		_ = os.WriteFile(target, data, 0600)
		return
	}
	tmpName := tmp.Name()
	_ = tmp.Chmod(0600)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		_ = os.WriteFile(target, data, 0600)
	}
}

func writeLevelAwareResponseCache(buildKey func(string) string, initialLvl, actualLvl string, report object) {
	writeResponseCache(buildKey(actualLvl), report, false)
	if initialLvl != actualLvl && readCachedStudentLevel() == "" {
		writeResponseCache(buildKey(initialLvl), report, false)
	}
}

func asCacheObject(body any) object {
	if obj, ok := body.(object); ok {
		return obj
	}
	if reply, ok := body.(browserReply); ok {
		raw, err := json.Marshal(reply)
		if err != nil {
			return nil
		}
		var obj object
		if json.Unmarshal(raw, &obj) == nil {
			return obj
		}
	}
	return nil
}
