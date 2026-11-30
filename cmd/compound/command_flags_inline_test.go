package main

import (
	"slices"
	"testing"
)

func TestCommandFlags_SplitInlineOnlyForValueFlags(t *testing.T) {
	flags := commandFlags{"--skill NAME", "--home PATH", "--json"}
	got := flags.splitInline([]string{"--skill=Browser", "--home=/tmp/x", "--json", "plain=value"})
	want := []string{"--skill", "Browser", "--home", "/tmp/x", "--json", "plain=value"}
	if !slices.Equal(got, want) {
		t.Fatalf("splitInline = %q, want %q", got, want)
	}
	if err := flags.validate("x", got); err != nil {
		t.Fatalf("inline value flags must pass: %v", err)
	}
	for _, refused := range []string{"--json=1", "--zz-unknown=1", "--zz-unknown"} {
		if err := flags.validate("x", flags.splitInline([]string{refused})); err == nil {
			t.Fatalf("%s must be refused", refused)
		}
	}
}
