package work

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func publicRedactionTestCatalog(header string, size int) []byte {
	var body bytes.Buffer
	body.WriteString(header)
	for i := 0; body.Len() < size; i++ {
		fmt.Fprintf(&body, "    \"k%d\" : { \"comment\" : \"x\" },\n", i)
	}
	body.WriteString("    \"z\" : { }\n  }\n}\n")
	return body.Bytes()
}

func publicRedactionScalarCatalog(size int) []byte {
	var body bytes.Buffer
	body.WriteString("{\"sourceLanguage\":\"en\",\"strings\":{\"z\":{}")
	for i := 0; body.Len() < size; i++ {
		fmt.Fprintf(&body, ",\"k%d\":true", i)
	}
	body.WriteString("}}")
	return body.Bytes()
}

func TestPublicRedactionScanLimit(t *testing.T) {
	const limit = 1 << 20
	valid := "{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1.0\",\n  \"strings\" : {\n"
	big := publicRedactionTestCatalog(valid, limit+10)
	pad := strings.Repeat(" ", limit+10)
	head := "{\"sourceLanguage\":\"en\",\"version\":\"1.0\"," + pad
	for _, tc := range []struct {
		name string
		path string
		body []byte
		want int
	}{
		{name: "valid_catalog_over_limit", path: "App/Localizable.xcstrings", body: big, want: PublicRedactionCatalogMaxBytes},
		{name: "valid_catalog_within_limit", path: "App/Localizable.xcstrings", body: publicRedactionTestCatalog(valid, 100), want: limit},
		{name: "catalog_json_other_extension", path: "App/Localizable.json", body: big, want: limit},
		{name: "upper_case_extension", path: "App/Localizable.XCSTRINGS", body: big, want: limit},
		{name: "plain_text", path: "App/Fake.xcstrings", body: []byte(strings.Repeat("plain text\n", limit/11+10)), want: limit},
		{name: "invalid_utf8_inside_string", path: "App/Bad.xcstrings", body: bytes.Replace(big, []byte(`"x"`), []byte("\"\xff\""), 1), want: limit},
		{name: "duplicate_strings_array_then_object", path: "App/Dup.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1.0\",\n  \"strings\" : [],\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "duplicate_strings_both_objects", path: "App/Dup3.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1.0\",\n  \"strings\" : {},\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "duplicate_source_language", path: "App/Dup2.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"sourceLanguage\" : \"de\",\n  \"version\" : \"1.0\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "scalar_entries", path: "App/Scalar.xcstrings", body: publicRedactionScalarCatalog(limit + 10), want: limit},
		{name: "scalar_entry_overwritten_by_object", path: "App/Shadow.xcstrings", body: []byte(head + "\"strings\":{\"k\":true,\"k\":{}}}"), want: limit},
		{name: "duplicate_entry_objects", path: "App/DupEntry.xcstrings", body: []byte(head + "\"strings\":{\"k\":{},\"k\":{}}}"), want: limit},
		{name: "null_entry", path: "App/NullEntry.xcstrings", body: []byte(head + "\"strings\":{\"z\":null}}"), want: limit},
		{name: "null_strings", path: "App/Null.xcstrings", body: []byte(head + "\"strings\":null}"), want: limit},
		{name: "byte_order_mark", path: "App/Bom.xcstrings", body: append([]byte("\xef\xbb\xbf"), big...), want: limit},
		{name: "upper_case_keys", path: "App/Upper.xcstrings", body: publicRedactionTestCatalog("{\n  \"SourceLanguage\" : \"en\",\n  \"Strings\" : {\n", limit+10), want: limit},
		{name: "missing_source_language", path: "App/NoLang.xcstrings", body: publicRedactionTestCatalog("{\n  \"version\" : \"1.0\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "empty_source_language", path: "App/EmptyLang.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"\",\n  \"version\" : \"1.0\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "strings_not_object", path: "App/Array.xcstrings", body: []byte("{\"sourceLanguage\":\"en\",\"version\":\"1.0\",\"strings\":[\"" + strings.Repeat("a", limit+10) + "\"]}"), want: limit},
		{name: "top_level_array", path: "App/Top.xcstrings", body: []byte("[\"" + strings.Repeat("a", limit+10) + "\"]"), want: limit},
		{name: "valid_catalog_padded", path: "App/Padded.xcstrings", body: []byte(head + "\"strings\":{\"k\":{}}}"), want: PublicRedactionCatalogMaxBytes},
		{name: "missing_version", path: "App/NoVersion.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "version_not_string", path: "App/NumVersion.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : 1,\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "version_malformed", path: "App/BadVersion.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"one\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "version_undotted", path: "App/Undotted.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "duplicate_version", path: "App/DupVersion.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1.0\",\n  \"version\" : \"1.0\",\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "unknown_top_level_key", path: "App/Extra.xcstrings", body: publicRedactionTestCatalog("{\n  \"sourceLanguage\" : \"en\",\n  \"version\" : \"1.0\",\n  \"extra\" : {},\n  \"strings\" : {\n", limit+10), want: limit},
		{name: "trailing_data", path: "App/Trail.xcstrings", body: append(bytes.Clone(big), []byte("{}")...), want: limit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PublicRedactionScanLimit(tc.path, tc.body, limit); got != tc.want {
				t.Fatalf("PublicRedactionScanLimit(%s, %d bytes) = %d, want %d", tc.path, len(tc.body), got, tc.want)
			}
		})
	}
}

func TestPublicRedactionCatalogCandidateCeiling(t *testing.T) {
	const limit = 8 << 20
	for _, tc := range []struct {
		path string
		size int64
		want bool
	}{
		{path: "App/L.xcstrings", size: limit, want: false},
		{path: "App/L.xcstrings", size: limit + 1, want: true},
		{path: "App/L.xcstrings", size: PublicRedactionCatalogMaxBytes, want: true},
		{path: "App/L.xcstrings", size: PublicRedactionCatalogMaxBytes + 1, want: false},
		{path: "App/L.json", size: limit + 1, want: false},
		{path: "App/xcstrings", size: limit + 1, want: false},
	} {
		if got := PublicRedactionCatalogCandidate(tc.path, tc.size, limit); got != tc.want {
			t.Fatalf("PublicRedactionCatalogCandidate(%s, %d) = %v, want %v", tc.path, tc.size, got, tc.want)
		}
	}
}
