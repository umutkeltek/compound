package work

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

var publicRedactionCatalogVersion = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){1,2}$`)

const (
	PublicRedactionDefaultMaxBytes = 8 << 20
	PublicRedactionCatalogMaxBytes = 16 << 20
)

func PublicRedactionInputScanLimit(input PublicRedactionInput) (int, error) {
	if strings.HasPrefix(input.Path, "-") {
		return 0, fmt.Errorf("committed path %q starts with '-' and the redact scanner would read it as an option; rename the file", input.Path)
	}
	if !input.CatalogRegularFile {
		return PublicRedactionDefaultMaxBytes, nil
	}
	return PublicRedactionScanLimit(input.Path, input.Body, PublicRedactionDefaultMaxBytes), nil
}

func PublicRedactionCatalogCandidate(sourcePath string, size int64, limit int) bool {
	return size > int64(limit) && size <= PublicRedactionCatalogMaxBytes && path.Ext(sourcePath) == ".xcstrings"
}

func PublicRedactionScanLimit(sourcePath string, body []byte, limit int) int {
	if PublicRedactionCatalogCandidate(sourcePath, int64(len(body)), limit) && utf8.Valid(body) && publicRedactionStringCatalog(body) {
		return PublicRedactionCatalogMaxBytes
	}
	return limit
}

func publicRedactionStringCatalog(body []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	var sourceLanguage, version string
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return false
		}
		switch key {
		case "sourceLanguage":
			if json.Unmarshal(value, &sourceLanguage) != nil {
				return false
			}
		case "version":
			if json.Unmarshal(value, &version) != nil {
				return false
			}
		case "strings":
			if !publicRedactionCatalogEntries(value) {
				return false
			}
		default:
			return false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		return false
	}
	return sourceLanguage != "" && publicRedactionCatalogVersion.MatchString(version) && seen["strings"]
}

func publicRedactionCatalogEntries(raw []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		var entry json.RawMessage
		if dec.Decode(&entry) != nil {
			return false
		}
		if trimmed := bytes.TrimSpace(entry); len(trimmed) == 0 || trimmed[0] != '{' {
			return false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}
