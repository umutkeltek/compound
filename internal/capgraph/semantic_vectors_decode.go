package capgraph

import (
	"encoding/json"
	"math"
	"strconv"
)

func decodeNodeVectorFile(raw []byte) (nodeVectorFile, error) {
	if file, ok := decodeCanonicalNodeVectorFile(raw); ok {
		return file, nil
	}
	var file nodeVectorFile
	err := json.Unmarshal(raw, &file)
	return file, err
}

type nodeVectorScanner struct {
	b []byte
	i int
}

func (s *nodeVectorScanner) space() {
	for s.i < len(s.b) {
		switch s.b[s.i] {
		case ' ', '\t', '\n', '\r':
			s.i++
		default:
			return
		}
	}
}

func (s *nodeVectorScanner) byte(c byte) bool {
	s.space()
	if s.i < len(s.b) && s.b[s.i] == c {
		s.i++
		return true
	}
	return false
}

func (s *nodeVectorScanner) plainString() ([]byte, bool) {
	s.space()
	if s.i >= len(s.b) || s.b[s.i] != '"' {
		return nil, false
	}
	for j := s.i + 1; j < len(s.b); j++ {
		c := s.b[j]
		if c == '"' {
			out := s.b[s.i+1 : j]
			s.i = j + 1
			return out, true
		}
		if c < 0x20 || c > 0x7e || c == '\\' {
			return nil, false
		}
	}
	return nil, false
}

var exactPow10 = [...]float64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11,
	1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22,
}

func (s *nodeVectorScanner) float32() (float32, bool) {
	s.space()
	b := s.b
	start := s.i
	i := start
	neg := i < len(b) && b[i] == '-'
	if neg {
		i++
	}
	var mantissa uint64
	digits, scale := 0, 0
	switch {
	case i < len(b) && b[i] == '0':
		i++
	case i < len(b) && b[i] >= '1' && b[i] <= '9':
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			if digits < 19 {
				mantissa = mantissa*10 + uint64(b[i]-'0')
			}
			digits++
			i++
		}
	default:
		return 0, false
	}
	if i < len(b) && b[i] == '.' {
		i++
		first := i
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			if mantissa != 0 || b[i] != '0' {
				if digits < 19 {
					mantissa = mantissa*10 + uint64(b[i]-'0')
				}
				digits++
			}
			i++
		}
		if i == first {
			return 0, false
		}
		scale = i - first
	}
	exponent, exponentOK := 0, true
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		negExp := false
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			negExp = b[i] == '-'
			i++
		}
		first := i
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			if exponent < 10000 {
				exponent = exponent*10 + int(b[i]-'0')
			} else {
				exponentOK = false
			}
			i++
		}
		if i == first {
			return 0, false
		}
		if negExp {
			exponent = -exponent
		}
	}
	if value, ok := exactFloat32(neg, mantissa, digits, scale-exponent); ok && exponentOK {
		s.i = i
		return value, true
	}
	value, err := strconv.ParseFloat(string(b[start:i]), 32)
	if err != nil {
		return 0, false
	}
	s.i = i
	return float32(value), true
}

func exactFloat32(neg bool, mantissa uint64, digits, scale int) (float32, bool) {
	if digits > 19 || mantissa > 1<<53 || scale < -22 || scale > 22 {
		return 0, false
	}
	wide := float64(mantissa)
	if scale > 0 {
		wide /= exactPow10[scale]
	} else {
		wide *= exactPow10[-scale]
	}
	if neg {
		wide = -wide
	}
	narrow := float32(wide)
	if math.IsInf(float64(narrow), 0) {
		return 0, false
	}
	if float64(narrow) != wide {
		toward := float32(math.Inf(1))
		if wide < float64(narrow) {
			toward = float32(math.Inf(-1))
		}
		other := math.Nextafter32(narrow, toward)
		if math.IsInf(float64(other), 0) || wide == (float64(narrow)+float64(other))/2 {
			return 0, false
		}
	}
	return narrow, true
}

func (s *nodeVectorScanner) vector(dst []float32) ([]float32, bool) {
	if !s.byte('[') {
		return nil, false
	}
	if s.byte(']') {
		return dst, true
	}
	for {
		value, ok := s.float32()
		if !ok {
			return nil, false
		}
		dst = append(dst, value)
		if s.byte(']') {
			return dst, true
		}
		if !s.byte(',') {
			return nil, false
		}
	}
}

func decodeCanonicalNodeVectorFile(raw []byte) (nodeVectorFile, bool) {
	s := &nodeVectorScanner{b: raw}
	if !s.byte('{') {
		return nodeVectorFile{}, false
	}
	key, ok := s.plainString()
	if !ok || string(key) != "vectors" || !s.byte(':') || !s.byte('{') {
		return nodeVectorFile{}, false
	}
	vectors := map[string][]float32{}
	if !s.byte('}') {
		width := 0
		for {
			id, ok := s.plainString()
			if !ok || !s.byte(':') {
				return nodeVectorFile{}, false
			}
			if _, dup := vectors[string(id)]; dup {
				return nodeVectorFile{}, false
			}
			vec, ok := s.vector(make([]float32, 0, width))
			if !ok {
				return nodeVectorFile{}, false
			}
			if len(vec) > width {
				width = len(vec)
			}
			vectors[string(id)] = vec
			if s.byte('}') {
				break
			}
			if !s.byte(',') {
				return nodeVectorFile{}, false
			}
		}
	}
	if !s.byte('}') {
		return nodeVectorFile{}, false
	}
	s.space()
	if s.i != len(s.b) {
		return nodeVectorFile{}, false
	}
	return nodeVectorFile{Vectors: vectors}, true
}
