package mem

import (
	"encoding/json"
	"fmt"
	"strings"
)

func decodeLedgerClaimLine(line string) (Claim, error) {
	if c, ok := decodeCanonicalLedgerClaimLine(line); ok {
		return c, nil
	}
	var c Claim
	err := json.Unmarshal([]byte(line), &c)
	return c, err
}

func decodeCanonicalLedgerClaimLine(line string) (Claim, bool) {
	var c Claim
	if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
		return Claim{}, false
	}
	body := line[1 : len(line)-1]
	var seen uint32
	for len(body) > 0 {
		key, rest, ok := ledgerEdgeString(body)
		if !ok || len(rest) == 0 || rest[0] != ':' {
			return Claim{}, false
		}
		rest = rest[1:]
		var bit uint32
		var text *string
		switch key {
		case "id":
			bit, text = 1<<0, &c.ID
		case "seq":
			bit = 1 << 1
			c.Seq, rest, ok = ledgerEdgeInt(rest)
		case "entity":
			bit, text = 1<<2, &c.Entity
		case "predicate":
			bit, text = 1<<3, &c.Predicate
		case "object":
			bit, text = 1<<4, &c.Object
		case "valid_from":
			bit, text = 1<<5, &c.ValidFrom
		case "confidence":
			bit = 1 << 6
			c.Confidence, rest, ok = ledgerEdgeFloat(rest)
		case "derivation":
			bit, text = 1<<7, &c.Derivation
		case "provenance_lane":
			bit, text = 1<<8, &c.ProvenanceLane
		case "claim_type":
			bit, text = 1<<9, &c.ClaimType
		case "canon_class":
			bit, text = 1<<10, &c.CanonClass
		case "qualifiers":
			bit = 1 << 11
			c.Qualifiers, rest, ok = ledgerClaimStringMap(rest)
		case "topic_refs":
			bit = 1 << 12
			c.TopicRefs, rest, ok = ledgerClaimStringList(rest)
		case "promotion_basis":
			bit, text = 1<<13, &c.PromotionBasis
		case "evidence_refs":
			bit = 1 << 14
			c.EvidenceRefs, rest, ok = ledgerClaimStringList(rest)
		case "supersedes":
			bit, text = 1<<15, &c.Supersedes
		case "visibility":
			bit, text = 1<<16, &c.Visibility
		case "expires_at":
			bit, text = 1<<17, &c.ExpiresAt
		case "cooled_reason":
			bit, text = 1<<18, &c.CooledReason
		case "state":
			bit, text = 1<<19, &c.State
		case "review_refs":
			bit = 1 << 20
			c.ReviewRefs, rest, ok = ledgerClaimStringList(rest)
		case "confidence_delta":
			bit = 1 << 21
			c.ConfidenceDelta, rest, ok = ledgerEdgeFloat(rest)
		case "created_at":
			bit, text = 1<<22, &c.CreatedAt
		case "adjudication_operation_key":
			bit, text = 1<<23, &c.AdjudicationOperationKey
		default:
			return Claim{}, false
		}
		if seen&bit != 0 {
			return Claim{}, false
		}
		seen |= bit
		if text != nil {
			*text, rest, ok = ledgerEdgeString(rest)
		}
		if !ok {
			return Claim{}, false
		}
		if len(rest) == 0 {
			break
		}
		if rest[0] != ',' || len(rest) == 1 {
			return Claim{}, false
		}
		body = rest[1:]
	}
	return c, true
}

func ledgerClaimStringList(s string) ([]string, string, bool) {
	if strings.HasPrefix(s, "null") {
		return nil, s[4:], true
	}
	if len(s) < 2 || s[0] != '[' {
		return nil, s, false
	}
	out := []string{}
	rest := s[1:]
	if rest[0] == ']' {
		return out, rest[1:], true
	}
	for {
		value, after, ok := ledgerEdgeString(rest)
		if !ok || len(after) == 0 {
			return nil, s, false
		}
		out = append(out, value)
		switch after[0] {
		case ']':
			return out, after[1:], true
		case ',':
			rest = after[1:]
		default:
			return nil, s, false
		}
	}
}

func ledgerClaimStringMap(s string) (map[string]string, string, bool) {
	if strings.HasPrefix(s, "null") {
		return nil, s[4:], true
	}
	if len(s) < 2 || s[0] != '{' {
		return nil, s, false
	}
	out := map[string]string{}
	rest := s[1:]
	if rest[0] == '}' {
		return out, rest[1:], true
	}
	for {
		key, after, ok := ledgerEdgeString(rest)
		if !ok || len(after) == 0 || after[0] != ':' {
			return nil, s, false
		}
		if _, dup := out[key]; dup {
			return nil, s, false
		}
		var value string
		value, after, ok = ledgerEdgeString(after[1:])
		if !ok || len(after) == 0 {
			return nil, s, false
		}
		out[key] = value
		switch after[0] {
		case '}':
			return out, after[1:], true
		case ',':
			rest = after[1:]
		default:
			return nil, s, false
		}
	}
}

func decodeCurrentViewClaims(raw []byte, input string) ([]Claim, error) {
	text := string(raw)
	out := make([]Claim, 0, strings.Count(text, "\n")+1)
	for index := 0; ; index++ {
		line, rest, more := strings.Cut(text, "\n")
		text = rest
		line = strings.TrimSpace(line)
		if len(line) > 0 {
			if c, ok := decodeCanonicalLedgerClaimLine(line); ok {
				out = append(out, c)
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
