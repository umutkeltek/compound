package hook

import (
	"fmt"
	"io"
	"path/filepath"
	"time"

	"compound/internal/tooltopology"
)

func seedFirstRun(homePath string, now time.Time, stdout, stderr io.Writer) {
	path := filepath.Join(homePath, filepath.FromSlash(tooltopology.OperatorModelPath))
	created, err := tooltopology.WriteOperatorModelTemplate(homePath)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "warning: your rules file was not written (%v); `compound rules set` writes it later\n", err)
	case created:
		fmt.Fprintf(stdout, "Your rules: %s (new, from the template; every agent reads it when a session starts; to set it by talking, ask your agent to run `compound rules questions`)\n", path)
	default:
		fmt.Fprintf(stdout, "Your rules: %s (kept as it is)\n", path)
	}
	seeded, err := SeedStarterLessons(homePath, now)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "warning: the starter lessons were not added (%v); `compound memory lesson starter on` adds them later\n", err)
	case seeded:
		lessons, _ := StarterLessons()
		fmt.Fprintf(stdout, "Starter lessons: on (%d general tips your assistant sees before matching shell and git commands; `compound memory lesson starter list` shows them, `compound memory lesson starter off` turns them off)\n", len(lessons))
	default:
		if _, err := RepairStarterLessons(homePath, now); err != nil {
			fmt.Fprintf(stderr, "warning: the starter lessons setting could not be checked (%v)\n", err)
			return
		}
		if on, _ := StarterLessonsOn(homePath); on {
			fmt.Fprintln(stdout, "Starter lessons: on (`compound memory lesson starter list` shows them)")
		} else {
			fmt.Fprintln(stdout, "Starter lessons: off (`compound memory lesson starter on` turns them on)")
		}
	}
}
