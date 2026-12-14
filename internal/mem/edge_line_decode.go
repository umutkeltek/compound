package mem

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	ledgerEdgeFieldSeq = iota
	ledgerEdgeFieldKind
	ledgerEdgeFieldFrom
	ledgerEdgeFieldTo
	ledgerEdgeFieldConfidence
	ledgerEdgeFieldConfidenceDelta
	ledgerEdgeFieldCreatedAt
)

var ledgerEdgeFieldNames = [...]string{
	ledgerEdgeFieldSeq:             "seq",
	ledgerEdgeFieldKind:            "kind",
	ledgerEdgeFieldFrom:            "from",
	ledgerEdgeFieldTo:              "to",
	ledgerEdgeFieldConfidence:      "confidence",
	ledgerEdgeFieldConfidenceDelta: "confidence_delta",
	ledgerEdgeFieldCreatedAt:       "created_at",
}

func decodeLedgerEdgeLine(line string) (Edge, error) {
	if e, ok := decodeCanonicalLedgerEdgeLine(line); ok {
		return e, nil
	}
	var e Edge
	err := json.Unmarshal([]byte(line), &e)
	return e, err
}

func decodeCanonicalLedgerEdgeLine(line string) (Edge, bool) {
	var e Edge
	if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
		return Edge{}, false
	}
	body := line[1 : len(line)-1]
	next := 0
	for len(body) > 0 {
		key, rest, ok := ledgerEdgeString(body)
		if !ok || len(rest) == 0 || rest[0] != ':' {
			return Edge{}, false
		}
		field := next
		for field < len(ledgerEdgeFieldNames) && ledgerEdgeFieldNames[field] != key {
			field++
		}
		if field == len(ledgerEdgeFieldNames) {
			return Edge{}, false
		}
		next = field + 1
		rest = rest[1:]
		switch field {
		case ledgerEdgeFieldSeq:
			e.Seq, rest, ok = ledgerEdgeInt(rest)
		case ledgerEdgeFieldConfidence:
			e.Confidence, rest, ok = ledgerEdgeFloat(rest)
		case ledgerEdgeFieldConfidenceDelta:
			e.ConfidenceDelta, rest, ok = ledgerEdgeFloat(rest)
		default:
			var value string
			value, rest, ok = ledgerEdgeString(rest)
			switch field {
			case ledgerEdgeFieldKind:
				e.Kind = value
			case ledgerEdgeFieldFrom:
				e.From = value
			case ledgerEdgeFieldTo:
				e.To = value
			case ledgerEdgeFieldCreatedAt:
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

func ledgerEdgeString(s string) (string, string, bool) {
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

func ledgerEdgeIntegerEnd(s string) int {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	switch {
	case i < len(s) && s[i] == '0':
		return i + 1
	case i < len(s) && s[i] >= '1' && s[i] <= '9':
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i
	}
	return -1
}

func ledgerEdgeInt(s string) (int64, string, bool) {
	i := ledgerEdgeIntegerEnd(s)
	if i < 0 || (i < len(s) && (s[i] == '.' || s[i] == 'e' || s[i] == 'E')) {
		return 0, s, false
	}
	value, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil {
		return 0, s, false
	}
	return value, s[i:], true
}

func ledgerEdgeFloat(s string) (float64, string, bool) {
	i := ledgerEdgeIntegerEnd(s)
	if i < 0 {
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

func decodeCurrentViewEdges(raw []byte, input string) ([]Edge, error) {
	text := string(raw)
	out := make([]Edge, 0, strings.Count(text, "\n")+1)
	for index := 0; ; index++ {
		line, rest, more := strings.Cut(text, "\n")
		text = rest
		line = strings.TrimSpace(line)
		if len(line) > 0 {
			if e, ok := decodeCanonicalLedgerEdgeLine(line); ok {
				out = append(out, e)
			} else {
				out = out[:len(out)+1]
				if err := json.Unmarshal([]byte(line), &out[len(out)-1]); err != nil {
					return nil, fmt.Errorf("decode current-view %s row %d: %w", input, index+1, err)
				}
			}
		}
		if !more {
			return out, nil
		}
	}
}
