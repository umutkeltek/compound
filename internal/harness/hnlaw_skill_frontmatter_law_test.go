package harness

import (
	"strings"
	"testing"
)

func hnlawSkillDescription(c *hnlawCase) string {
	fragments := []string{
		"One door: the ", "`agent-browser`", " CLI", "; say \"hello\"", " (open: read)", " # not a comment",
		"\n---\n", "- item", "&anchor", "*alias", "!tag", "%directive", "@at", "{flow: map}", "[a, b]",
		"back\\slash", "\t", "\x07", "\x00", "\x1b", "\x7f", "é", "日本", "😀", "'single'", "?", "|", ">",
		" ", "  ", "...", "\r\n", "\\n", "\\x41", "null", "true", "~", "0x1F",
		"\u0085", "\u2028", "\u2029", "\ufeff",
	}
	var b strings.Builder
	for n := c.rng.IntN(7); n > 0; n-- {
		b.WriteString(fragments[c.rng.IntN(len(fragments))])
	}
	return b.String()
}

func TestLaw_SkillFrontmatter_DescriptionRoundTripsStrictYAML(t *testing.T) {
	c := hnlawStart(t)
	for iter := 0; iter < c.iterations(1500); iter++ {
		description := hnlawSkillDescription(c)
		rendered := skillFrontmatter("Browser", description)
		if lines := strings.Count(rendered, "\n"); lines != 4 {
			c.fatalf("iter %d: frontmatter for %q spans %d lines, want 4:\n%s", iter, description, lines, rendered)
		}
		fields, err := strictFrontmatter(t, rendered)
		if err != nil {
			c.fatalf("iter %d: frontmatter for %q fails a strict YAML parse: %v\n%s", iter, description, err, rendered)
		}
		if fields.Name != "Browser" || fields.Description != description {
			c.fatalf("iter %d: frontmatter does not round-trip: name %q description %q, want %q", iter, fields.Name, fields.Description, description)
		}
		if again := skillFrontmatter("Browser", description); again != rendered {
			c.fatalf("iter %d: rendering is not stable for %q", iter, description)
		}
	}
}
