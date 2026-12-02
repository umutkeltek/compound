package harness

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"compound/internal/runattempt"
)

func TestPiRunReleasesItsOwnTemporaryHome(t *testing.T) {
	for _, adapter := range []*PiCodingAgentAdapter{
		NewOhMyPiAdapter(runattempt.Open(t.TempDir())),
		NewPrimeAgentAdapter(runattempt.Open(t.TempDir())),
	} {
		t.Run(adapter.Name(), func(t *testing.T) {
			for _, exit := range []int{0, 1} {
				t.Run(strconv.Itoa(exit), func(t *testing.T) {
					ws := t.TempDir()
					path := filepath.Join(ws, "fixture")
					script := "#!/bin/sh\ntest -d \"$" + adapter.spec.homeEnv + "\" || exit 2\nprintf '%s' \"$" + adapter.spec.homeEnv + "\" > used-home\nexit " + strconv.Itoa(exit) + "\n"
					if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
						t.Fatal(err)
					}
					out, err := adapter.Run(context.Background(), RunInput{WorkID: "work_home_lifetime", Workspace: ws, Command: path, PermissionMode: "oneshot", Now: time.Now()})
					if err != nil || out.ExitCode != exit {
						t.Fatalf("run exit %d, error %v", out.ExitCode, err)
					}
					data, err := os.ReadFile(filepath.Join(ws, "used-home"))
					if err != nil {
						t.Fatal(err)
					}
					if _, err := os.Stat(string(data)); !os.IsNotExist(err) {
						t.Fatalf("temporary run home still accessible after exit %d: %v", exit, err)
					}
				})
			}
		})
	}
}
