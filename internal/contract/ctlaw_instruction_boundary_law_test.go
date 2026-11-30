package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaw_InstructionTakeover_PreservesUnmanagedBytesAndLineBoundary(t *testing.T) {
	c := ctlawStart(t)
	home, root := c.dir(), c.dir()
	t.Setenv("COMPOUND_HOME", home)
	targets := []struct {
		harness string
		name    string
	}{
		{"codex", "AGENTS.md"}, {"claude_code", "CLAUDE.md"},
	}
	for trial := 0; trial < c.cases(24); trial++ {
		target := targets[(trial/6)%len(targets)]
		path := filepath.Join(root, target.name)
		mode := []os.FileMode{0o600, 0o640, 0o644}[c.rng.IntN(3)]
		prefix := strings.Repeat(fmt.Sprintf("## Préface %d  \t\n", trial), c.rng.IntN(4))
		tail := fmt.Sprintf("Fixture tail %d  \t", c.rng.IntN(50))
		suffix := []string{"\n", "", "\n" + tail, "\n" + tail + "\n", "\n\n" + tail + "\n", "\n\n\n"}[trial%6]
		oldBlock := productSteeringBegin + "\nfixture payload\n" + productSteeringEnd
		bad := trial%5 == 4
		if bad {
			oldBlock = productSteeringBegin + "\n" + oldBlock
		}
		initial := prefix + oldBlock + suffix
		c.write(path, initial)
		if err := os.Chmod(path, mode); err != nil {
			c.fail("trial %d: set fixture mode: %v", trial, err)
		}
		render := mustRender(t, target.harness, "review fixtures", root)
		boot := InstructionMaterializationOptions{BootstrapTakeover: true}
		if report, err := MaterializeInstructionBlock(render, InstructionMaterializationOptions{}); err == nil || report.Changed || string(c.read(path)) != initial {
			c.fail("trial %d: ordinary materialization changed legacy bytes or accepted the request: %+v, %v", trial, report, err)
		}
		report, err := MaterializeInstructionBlock(render, boot)
		if bad {
			if err == nil || report.Changed || string(c.read(path)) != initial {
				c.fail("trial %d: duplicate begin marker was accepted or changed the file: %+v, %v", trial, report, err)
			}
			continue
		}
		if err != nil || !report.Changed || !report.BootstrapTakeover || report.BootstrapKind != BootstrapKindNestedBlock {
			c.fail("trial %d: take over fixture: %+v, %v", trial, report, err)
		}
		want := prefix + strings.TrimRight(render.Content, "\n") + suffix
		if suffix == "" {
			want += "\n"
		}
		if got := string(c.read(path)); got != want {
			c.fail("trial %d: suffix %q: the takeover changed the unmanaged bytes or added a line boundary (got %d bytes, want %d)", trial, suffix, len(got), len(want))
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			c.fail("trial %d: takeover did not preserve mode %v: %v, %v", trial, mode, info, err)
		}
		after := mustRender(t, target.harness, "review fixtures", root)
		for _, options := range []InstructionMaterializationOptions{{}, boot} {
			report, err := MaterializeInstructionBlock(after, options)
			if err != nil || after.Drifted || report.Changed || string(c.read(path)) != want {
				c.fail("trial %d: replay of %s drifted or changed bytes: %+v, %v", trial, target.name, report, err)
			}
		}
	}
}
