package main

import "testing"

func TestStripKeepsCodeDirectivesAndStrings(t *testing.T) {
	src := "// Package p is a doc comment.\n" +
		"package p\n" +
		"\n" +
		"import \"fmt\"\n" +
		"\n" +
		"//go:generate stringer -type=Kind\n" +
		"\n" +
		"// Kind is a tautology.\n" +
		"type Kind int\n" +
		"\n" +
		"type Options struct {\n" +
		"\tName string // trailing\n" +
		"\tAge  int\n" +
		"}\n" +
		"\n" +
		"func f() string {\n" +
		"\t/* block\n" +
		"\t   comment */\n" +
		"\tx := 1 /* inline */ + 2\n" +
		"\t_ = x //nolint:ineffassign\n" +
		"\treturn fmt.Sprint(\"http://example\", `// raw`)\n" +
		"}\n" +
		"\n" +
		"func ExampleF() {\n" +
		"\tfmt.Println(f())\n" +
		"\t// Output:\n" +
		"\t// http://example// raw\n" +
		"}\n"
	want := "package p\n" +
		"\n" +
		"import \"fmt\"\n" +
		"\n" +
		"//go:generate stringer -type=Kind\n" +
		"\n" +
		"type Kind int\n" +
		"\n" +
		"type Options struct {\n" +
		"\tName string\n" +
		"\tAge  int\n" +
		"}\n" +
		"\n" +
		"func f() string {\n" +
		"\tx := 1 + 2\n" +
		"\t_ = x //nolint:ineffassign\n" +
		"\treturn fmt.Sprint(\"http://example\", `// raw`)\n" +
		"}\n" +
		"\n" +
		"func ExampleF() {\n" +
		"\tfmt.Println(f())\n" +
		"\t// Output:\n" +
		"\t// http://example// raw\n" +
		"}\n"
	got, removed, err := strip([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if removed != 5 {
		t.Errorf("removed = %d, want 5", removed)
	}
	if string(got) != want {
		t.Errorf("strip mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestStripLeavesCommentFreeSourceUntouched(t *testing.T) {
	src := []byte("package p\n\nvar s = \"/* not a comment */\"\n")
	got, removed, err := strip(src)
	if err != nil || removed != 0 || string(got) != string(src) {
		t.Fatalf("strip(%q) = %q, %d, %v", src, got, removed, err)
	}
}
