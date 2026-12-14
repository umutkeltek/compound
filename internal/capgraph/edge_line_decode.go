package capgraph

import (
	"os"
	"strconv"
	"strings"
)

const (
	edgeFieldKind = iota
	edgeFieldFrom
	edgeFieldTo
	edgeFieldConfidence
	edgeFieldWeight
	edgeFieldProvenance
	edgeFieldSourceReceipt
	edgeFieldCreatedAt
)

var edgeLineFieldNames = [...]string{
	edgeFieldKind:          "kind",
	edgeFieldFrom:          "from",
	edgeFieldTo:            "to",
	edgeFieldConfidence:    "confidence",
	edgeFieldWeight:        "weight",
	edgeFieldProvenance:    "provenance",
	edgeFieldSourceReceipt: "source_receipt",
	edgeFieldCreatedAt:     "created_at",
}

func decodeCanonicalEdgeLine(line string) (Edge, bool) {
	var e Edge
	if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
		return Edge{}, false
	}
	body := line[1 : len(line)-1]
	next := 0
	for len(body) > 0 {
		key, rest, ok := edgeLineString(body)
		if !ok || len(rest) == 0 || rest[0] != ':' {
			return Edge{}, false
		}
		field := next
		for field < len(edgeLineFieldNames) && edgeLineFieldNames[field] != key {
			field++
		}
		if field == len(edgeLineFieldNames) {
			return Edge{}, false
		}
		next = field + 1
		rest = rest[1:]
		switch field {
		case edgeFieldConfidence, edgeFieldWeight:
			var value float64
			value, rest, ok = edgeLineNumber(rest)
			if field == edgeFieldConfidence {
				e.Confidence = value
			} else {
				e.Weight = value
			}
		default:
			var value string
			value, rest, ok = edgeLineString(rest)
			switch field {
			case edgeFieldKind:
				e.Kind = value
			case edgeFieldFrom:
				e.From = value
			case edgeFieldTo:
				e.To = value
			case edgeFieldProvenance:
				e.Provenance = value
			case edgeFieldSourceReceipt:
				e.SourceReceipt = value
			case edgeFieldCreatedAt:
				e.CreatedAt = value
			}
		}
		if !ok {
			return Edge{}, false
		}
		if len(rest) == 0 {
			break
		}
		if rest[0] != ',' || len(rest) == 1 {
			return Edge{}, false
		}
		body = rest[1:]
	}
	return e, true
}

func edgeLineString(s string) (string, string, bool) {
	if len(s) == 0 || s[0] != '"' {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return s[1:i], s[i+1:], true
		}
		if c < 0x20 || c > 0x7e || c == '\\' {
			return "", s, false
		}
	}
	return "", s, false
}

func edgeLineNumber(s string) (float64, string, bool) {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	switch {
	case i < len(s) && s[i] == '0':
		i++
	case i < len(s) && s[i] >= '1' && s[i] <= '9':
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	default:
		return 0, s, false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return 0, s, false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return 0, s, false
		}
	}
	value, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, s, false
	}
	return value, s[i:], true
}

func readJSONLLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n"), nil
}
