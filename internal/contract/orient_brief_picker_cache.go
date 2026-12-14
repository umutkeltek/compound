package contract

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"compound/internal/home"
)

type pickerCache struct {
	path   string
	digest []byte
	index  []pickerEntry
}

type pickerCacheRecord struct {
	Digest string `json:"digest"`
	Order  []int  `json:"order"`
}

func newPickerCache(root, endpoint, key string, bodies [][]byte, index []pickerEntry) pickerCache {
	h := hmac.New(sha256.New, []byte(key))
	io.WriteString(h, endpoint)
	for _, body := range bodies {
		h.Write([]byte{0})
		h.Write(body)
	}
	for _, entry := range index {
		h.Write([]byte{0})
		io.WriteString(h, entry.key)
	}
	digest := h.Sum(nil)
	return pickerCache{path: filepath.Join(root, "indexes", "brief-picker", hex.EncodeToString(digest[:1])+".json"), digest: digest, index: index}
}

func (c pickerCache) checksum(order []int) string {
	h := hmac.New(sha256.New, c.digest)
	_ = json.NewEncoder(h).Encode(order)
	return hex.EncodeToString(h.Sum(nil))
}

func (c pickerCache) load() []string {
	f, err := os.Open(c.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return nil
	}
	if age := time.Since(info.ModTime()); age < 0 || age >= time.Hour {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, 16<<10))
	var record pickerCacheRecord
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Digest != c.checksum(record.Order) || len(record.Order) > len(c.index) {
		return nil
	}
	var keys []string
	seen := make(map[int]bool, len(record.Order))
	for _, i := range record.Order {
		if i < 0 || i >= len(c.index) || seen[i] {
			return nil
		}
		seen[i] = true
		keys = append(keys, c.index[i].key)
	}
	return keys
}

func (c pickerCache) save(keys []string) {
	positions := make(map[string]int, len(c.index))
	for i, entry := range c.index {
		positions[entry.key] = i
	}
	var record pickerCacheRecord
	for _, key := range keys {
		pos, ok := positions[key]
		if !ok {
			return
		}
		record.Order = append(record.Order, pos)
	}
	record.Digest = c.checksum(record.Order)
	if raw, err := json.Marshal(record); err == nil {
		_ = home.WriteFileAtomic(c.path, raw, 0600)
	}
}
