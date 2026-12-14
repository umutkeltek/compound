package home

import (
	"encoding/json"
	"io"
	"strconv"
	"strings"
)

const (
	archiveIndexFieldSchemaVersion = 1 << iota
	archiveIndexFieldID
	archiveIndexFieldOperation
	archiveIndexFieldCreatedAt
	archiveIndexFieldKind
	archiveIndexFieldStatus
	archiveIndexFieldOriginalPath
	archiveIndexFieldArchivePath
	archiveIndexFieldSize
	archiveIndexFieldSHA256
)

func decodeOperationalArchiveIndexLine(line string, entry *OperationalArchiveEntry) error {
	if decodeOperationalArchiveIndexLineCanonical(line, entry) {
		return nil
	}
	*entry = OperationalArchiveEntry{}
	return json.Unmarshal([]byte(line), entry)
}

func decodeOperationalArchiveIndexLineCanonical(line string, entry *OperationalArchiveEntry) bool {
	*entry = OperationalArchiveEntry{}
	if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' || !archiveIndexPlainASCII(line) {
		return false
	}
	pos := 1
	end := len(line) - 1
	if pos == end {
		return true
	}
	seen := 0
	for {
		key, next, ok := archiveIndexPlainString(line, pos, end)
		if !ok || next >= end || line[next] != ':' {
			return false
		}
		pos = next + 1
		field := archiveIndexField(key)
		if field == 0 || seen&field != 0 {
			return false
		}
		seen |= field
		if field == archiveIndexFieldSize {
			next = archiveIndexIntegerEnd(line, pos, end)
			if next == pos {
				return false
			}
			size, err := strconv.ParseInt(line[pos:next], 10, 64)
			if err != nil {
				return false
			}
			entry.Size = size
		} else {
			var value string
			value, next, ok = archiveIndexPlainString(line, pos, end)
			if !ok {
				return false
			}
			*archiveIndexStringField(entry, field) = value
		}
		pos = next
		if pos == end {
			return true
		}
		if line[pos] != ',' {
			return false
		}
		pos++
	}
}

func archiveIndexPlainString(line string, pos, end int) (string, int, bool) {
	if pos >= end || line[pos] != '"' {
		return "", pos, false
	}
	closing := strings.IndexByte(line[pos+1:end], '"')
	if closing < 0 {
		return "", pos, false
	}
	return line[pos+1 : pos+1+closing], pos + closing + 2, true
}

func archiveIndexPlainASCII(line string) bool {
	const ones = 0x0101010101010101
	const highs = 0x8080808080808080
	i := 0
	for ; i+8 <= len(line); i += 8 {
		x := uint64(line[i]) | uint64(line[i+1])<<8 | uint64(line[i+2])<<16 | uint64(line[i+3])<<24 |
			uint64(line[i+4])<<32 | uint64(line[i+5])<<40 | uint64(line[i+6])<<48 | uint64(line[i+7])<<56
		below := (x - ones*0x20) &^ x
		above := (x + ones) | x
		slash := x ^ (ones * '\\')
		slash = (slash - ones) &^ slash
		if (below|above|slash)&highs != 0 {
			return false
		}
	}
	for ; i < len(line); i++ {
		if c := line[i]; c == '\\' || c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func archiveIndexIntegerEnd(line string, pos, end int) int {
	i := pos
	if i < end && line[i] == '-' {
		i++
	}
	if i >= end {
		return pos
	}
	if line[i] == '0' {
		i++
	} else if line[i] >= '1' && line[i] <= '9' {
		for i < end && line[i] >= '0' && line[i] <= '9' {
			i++
		}
	} else {
		return pos
	}
	if i < end && line[i] != ',' {
		return pos
	}
	return i
}

func archiveIndexField(key string) int {
	switch key {
	case "schema_version":
		return archiveIndexFieldSchemaVersion
	case "id":
		return archiveIndexFieldID
	case "operation":
		return archiveIndexFieldOperation
	case "created_at":
		return archiveIndexFieldCreatedAt
	case "kind":
		return archiveIndexFieldKind
	case "status":
		return archiveIndexFieldStatus
	case "original_path":
		return archiveIndexFieldOriginalPath
	case "archive_path":
		return archiveIndexFieldArchivePath
	case "size":
		return archiveIndexFieldSize
	case "sha256":
		return archiveIndexFieldSHA256
	}
	return 0
}

func archiveIndexStringField(entry *OperationalArchiveEntry, field int) *string {
	switch field {
	case archiveIndexFieldSchemaVersion:
		return &entry.SchemaVersion
	case archiveIndexFieldID:
		return &entry.ID
	case archiveIndexFieldOperation:
		return &entry.Operation
	case archiveIndexFieldCreatedAt:
		return &entry.CreatedAt
	case archiveIndexFieldKind:
		return &entry.Kind
	case archiveIndexFieldStatus:
		return &entry.Status
	case archiveIndexFieldOriginalPath:
		return &entry.OriginalPath
	case archiveIndexFieldArchivePath:
		return &entry.ArchivePath
	}
	return &entry.SHA256
}

func compareOperationalArchiveEntries(a, b *OperationalArchiveEntry) int {
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := strings.Compare(a.OriginalPath, b.OriginalPath); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

func readAllPresized(r io.Reader, size int64) ([]byte, error) {
	capacity := 512
	if size > 0 && size < int64(^uint(0)>>2) {
		capacity = int(size) + 1
	}
	b := make([]byte, 0, capacity)
	for {
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			return b, err
		}
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
	}
}
