package work

import (
	"path/filepath"
	"strings"
	"testing"
)

func lawGenerateWorkspacePath(c *lawCase) string {
	var b strings.Builder
	for n := 1 + c.rng.IntN(6); n > 0; n-- {
		b.WriteString(c.pick("/", "/", "/", "//", "/./"))
		switch c.rng.IntN(5) {
		case 0:
			b.WriteString("." + c.token(1, 8))
		case 1:
			b.WriteString(c.token(1, 5) + "." + c.token(1, 4))
		case 2:
			b.WriteString("..")
		default:
			b.WriteString(c.token(1, 10))
		}
	}
	if c.coin() {
		b.WriteString("/")
	}
	return b.String()
}

func TestLaw_TranscriptSlug_EncodesEverySeparatorAndDotAsOneDash(t *testing.T) {
	c := lawStart(t)
	root := filepath.Join(t.TempDir(), "profile")
	for i := 0; i < c.iterations(4000); i++ {
		workspace := lawGenerateWorkspacePath(c)
		dir, err := TranscriptDirFor(root, workspace)
		if err != nil {
			c.fatalf("absolute workspace %q refused: %v", workspace, err)
		}
		if filepath.Dir(dir) != filepath.Join(root, "projects") {
			c.fatalf("workspace %q resolved outside the projects directory: %q", workspace, dir)
		}
		slug := filepath.Base(dir)
		clean := filepath.Clean(workspace)
		if strings.ContainsAny(slug, "./") || len(slug) != len(clean) {
			c.fatalf("workspace %q (clean %q) gave slug %q: every separator and dot must become exactly one dash", workspace, clean, slug)
		}
		for index := 0; index < len(clean); index++ {
			want := clean[index]
			if want == '/' || want == '.' {
				want = '-'
			}
			if slug[index] != want {
				c.fatalf("workspace %q slug %q differs from the harness encoding at byte %d", workspace, slug, index)
			}
		}
		again, err := TranscriptDirFor(root, clean)
		if err != nil || again != dir {
			c.fatalf("workspace %q and its clean form %q resolved to different directories %q and %q (%v)", workspace, clean, dir, again, err)
		}
	}
}
