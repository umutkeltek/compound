package product

import (
	"os"
	"sort"
	"strings"
)

func modelCatalogStalenessWarnings(homePath, body string) []string {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return nil
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	catalogPath := homePath + string(os.PathSeparator) + "registries" + string(os.PathSeparator) + "provider-catalog.json"
	data, err := os.ReadFile(catalogPath)
	if err != nil {
		return nil
	}
	deprecated := extractDeprecatedModelNames(data)
	if len(deprecated) == 0 {
		return nil
	}
	bodyLower := strings.ToLower(body)
	hits := map[string]bool{}
	for _, modelID := range deprecated {
		if matchesBodyModelID(bodyLower, modelID) {
			hits[modelID] = true
		}
	}
	if len(hits) == 0 {
		return nil
	}
	out := make([]string, 0, len(hits))
	for modelID := range hits {
		out = append(out, "draft body names superseded model "+modelID+" — verify the post still names the right model")
	}
	sort.Strings(out)
	return out
}

func matchesBodyModelID(bodyLower, modelID string) bool {
	if modelID == "" {
		return false
	}
	idLower := strings.ToLower(modelID)
	if idx := strings.Index(bodyLower, "/"); idx >= 0 && idx < len(bodyLower)-1 {
		searchFrom := 0
		for searchFrom < len(bodyLower) {
			at := strings.Index(bodyLower[searchFrom:], "/")
			if at < 0 {
				break
			}
			rest := bodyLower[searchFrom+at+1:]
			if strings.HasPrefix(rest, idLower) {
				if len(rest) == len(idLower) {
					return true
				}
				next := rest[len(idLower)]
				if !isAlnumByte(next) {
					return true
				}
			}
			searchFrom += at + 1
		}
	}
	searchFrom := 0
	for searchFrom < len(bodyLower) {
		at := strings.Index(bodyLower[searchFrom:], idLower)
		if at < 0 {
			break
		}
		absIdx := searchFrom + at
		endIdx := absIdx + len(idLower)
		leftOK := absIdx == 0 || !isAlnumByte(bodyLower[absIdx-1])
		rightOK := endIdx == len(bodyLower) || !isAlnumByte(bodyLower[endIdx])
		if leftOK && rightOK {
			return true
		}
		searchFrom = absIdx + 1
	}
	return false
}

func isAlnumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func extractDeprecatedModelNames(data []byte) []string {
	idx := indexTopLevelKey(data, "deprecated")
	if idx < 0 {
		return nil
	}
	arrStart := indexArrayStart(data, idx)
	if arrStart < 0 {
		return nil
	}
	arrEnd := findMatchingBracket(data, arrStart, '[', ']')
	if arrEnd < 0 {
		return nil
	}
	arr := data[arrStart+1 : arrEnd]
	out := map[string]bool{}
	for _, obj := range splitTopLevelObjects(arr) {
		modelKeyIdx := indexKeyInObject(obj, "model")
		if modelKeyIdx < 0 {
			continue
		}
		valStart := indexJSONString(obj, modelKeyIdx)
		if valStart < 0 {
			continue
		}
		valEnd := findJSONStringEnd(obj, valStart)
		if valEnd < 0 {
			continue
		}
		id := strings.TrimSpace(string(obj[valStart+1 : valEnd]))
		if id != "" {
			out[id] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func indexTopLevelKey(data []byte, key string) int {
	needle := `"` + key + `"`
	return strings.Index(string(data), needle)
}

func indexArrayStart(data []byte, from int) int {
	for i := from; i < len(data); i++ {
		if data[i] == '[' {
			return i
		}
		if data[i] == '"' {
			j := findJSONStringEnd(data, i)
			if j < 0 {
				return -1
			}
			i = j
		}
	}
	return -1
}

func findMatchingBracket(data []byte, start int, open, close byte) int {
	depth := 0
	inString := false
	escape := false
	for i := start; i < len(data); i++ {
		b := data[i]
		if escape {
			escape = false
			continue
		}
		if inString {
			if b == '\\' {
				escape = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		if b == '"' {
			inString = true
			continue
		}
		if b == open {
			depth++
			continue
		}
		if b == close {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func splitTopLevelObjects(arr []byte) [][]byte {
	var out [][]byte
	depth := 0
	inString := false
	escape := false
	objStart := -1
	for i := 0; i < len(arr); i++ {
		b := arr[i]
		if escape {
			escape = false
			continue
		}
		if inString {
			if b == '\\' {
				escape = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		if b == '"' {
			inString = true
			continue
		}
		if b == '{' {
			if depth == 0 {
				objStart = i
			}
			depth++
			continue
		}
		if b == '}' {
			depth--
			if depth == 0 && objStart >= 0 {
				out = append(out, arr[objStart:i+1])
				objStart = -1
			}
			continue
		}
	}
	return out
}

func indexKeyInObject(obj []byte, key string) int {
	needle := `"` + key + `"`
	return strings.Index(string(obj), needle)
}

func indexJSONString(obj []byte, from int) int {
	colon := -1
	inString := false
	escape := false
	for i := from; i < len(obj); i++ {
		b := obj[i]
		if escape {
			escape = false
			continue
		}
		if inString {
			if b == '\\' {
				escape = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		if b == '"' {
			inString = true
			continue
		}
		if b == ':' {
			colon = i
			break
		}
	}
	if colon < 0 {
		return -1
	}
	for i := colon + 1; i < len(obj); i++ {
		if obj[i] == '"' {
			return i
		}
		if obj[i] != ' ' && obj[i] != '\n' && obj[i] != '\r' && obj[i] != '\t' {
			return -1
		}
	}
	return -1
}

func findJSONStringEnd(obj []byte, start int) int {
	if start < 0 || start >= len(obj) || obj[start] != '"' {
		return -1
	}
	escape := false
	for i := start + 1; i < len(obj); i++ {
		b := obj[i]
		if escape {
			escape = false
			continue
		}
		if b == '\\' {
			escape = true
			continue
		}
		if b == '"' {
			return i
		}
	}
	return -1
}
