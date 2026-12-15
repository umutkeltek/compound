//go:build unix

package home

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	outputRaceRun      = 2 * time.Second
	outputRaceDeadline = 60 * time.Second
)

var outputRaceFloor = outputRaceCount{tries: 1000, flips: 1}

func TestOutputWalkRefusesAHeldProfileFolderWhateverItsName(t *testing.T) {
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	fd, err := unix.Open(profile, outputDirHoldFlag|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	w := &outputWalk{path: "out", fd: -1, protected: protectedOutputIdentities(), names: protectedOutputNames()}
	if err := w.hold(fd, t.TempDir()); !errors.Is(err, ErrOutputInProfile) {
		t.Fatalf("a held profile folder under an allowed name passed: %v", err)
	}
	w.close()
}

type outputRaceCount struct {
	tries, landed, refused, flips int64
}

func (c *outputRaceCount) load() outputRaceCount {
	return outputRaceCount{tries: atomic.LoadInt64(&c.tries), landed: atomic.LoadInt64(&c.landed), refused: atomic.LoadInt64(&c.refused), flips: atomic.LoadInt64(&c.flips)}
}

func (c outputRaceCount) reaches(need outputRaceCount) bool {
	return c.tries >= need.tries && c.landed >= need.landed && c.refused >= need.refused && c.flips >= need.flips
}

func outputRace(t *testing.T, root string, allowed []string, need outputRaceCount, flip func(), writers ...func(i int) error) outputRaceCount {
	t.Helper()
	var c outputRaceCount
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			flip()
			atomic.AddInt64(&c.flips, 1)
		}
	}()
	for _, write := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; !stop.Load(); i++ {
				atomic.AddInt64(&c.tries, 1)
				switch err := write(i); {
				case err == nil:
					atomic.AddInt64(&c.landed, 1)
				case errors.Is(err, ErrOutputInProfile):
					atomic.AddInt64(&c.refused, 1)
				}
			}
		}()
	}
	start := time.Now()
	for {
		time.Sleep(10 * time.Millisecond)
		took := time.Since(start)
		if took >= outputRaceDeadline || (took >= outputRaceRun && c.load().reaches(need)) {
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	t.Logf("%d tries, %d landed, %d refused, %d flips in %s", c.tries, c.landed, c.refused, c.flips, time.Since(start).Round(time.Millisecond))
	if !c.reaches(need) {
		t.Errorf("the race did not reach its minimums within %s: got %+v, want %+v", outputRaceDeadline, c, need)
	}
	outputRaceNoLeak(t, root, allowed)
	return c
}

func outputRaceNoLeak(t *testing.T, root string, allowed []string) {
	t.Helper()
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || info.Size() > 1<<16 {
			return nil
		}
		body, _ := os.ReadFile(path)
		if !strings.Contains(string(body), "pwned") {
			return nil
		}
		for _, ok := range allowed {
			if strings.HasPrefix(path, ok) {
				return nil
			}
		}
		t.Errorf("a race write landed outside every allowed folder: %s", path)
		return nil
	})
}

func outputRaceWrite(path string) error {
	return WriteOutputFile(path, []byte("pwned\n"), 0o644)
}

func outputRaceOpen(path string) error {
	f, err := OpenOutputFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, _ = f.WriteString("pwned\n")
	return f.Close()
}

func outputRaceParents(path string) error {
	return WriteOutputFileWithParents(path, []byte("pwned\n"), 0o644)
}

func outputRaceSetup(t *testing.T, name string) (guardAccount, string, string, []string) {
	t.Helper()
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	slot := filepath.Join(filepath.Dir(a.home), name)
	if err := os.MkdirAll(slot, 0o755); err != nil {
		t.Fatal(err)
	}
	return a, profile, slot, profileSnapshot(t, profile)
}

func expectProfileUnchanged(t *testing.T, profile string, before []string) {
	t.Helper()
	if after := profileSnapshot(t, profile); !slices.Equal(before, after) {
		t.Fatalf("the race wrote into the profile:\nbefore %v\nafter  %v", before, after)
	}
}

func TestOutputDoorHoldsAgainstAFolderSwapRace(t *testing.T) {
	a, profile, root, before := outputRaceSetup(t, "race-slot")
	slot := filepath.Join(root, "slot")
	stable := filepath.Join(root, "stable")
	if err := os.MkdirAll(stable, 0o755); err != nil {
		t.Fatal(err)
	}
	var stableErr error
	var stableOnce sync.Once
	stableAfter := func(write func(i int) error) func(i int) error {
		return func(i int) error {
			err := write(i)
			if serr := WriteOutputFile(stable+"/x", []byte("ok\n"), 0o644); serr != nil {
				stableOnce.Do(func() { stableErr = serr })
			}
			return err
		}
	}
	flip := func() {
		_ = os.RemoveAll(slot)
		_ = os.Mkdir(slot, 0o755)
		time.Sleep(100 * time.Microsecond)
		_ = os.RemoveAll(slot)
		_ = os.Symlink(profile, slot)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{root}, outputRaceCount{tries: 1000, flips: 1, landed: 1, refused: 1}, flip,
		stableAfter(func(i int) error { return outputRaceWrite(slot + "/w" + strconv.Itoa(i)) }),
		stableAfter(func(i int) error { return outputRaceOpen(slot + "/o" + strconv.Itoa(i)) }),
		stableAfter(func(i int) error { return CreateOutputDir(slot+"/d"+strconv.Itoa(i)+"/e", 0o755) }),
		stableAfter(func(i int) error { return outputRaceParents(slot + "/p" + strconv.Itoa(i) + "/f") }),
	)
	if stableErr != nil {
		t.Errorf("the stable allowed path failed during the race: %v", stableErr)
	}
	expectProfileUnchanged(t, profile, before)
}

func TestOutputDoorHoldsWhenTheFinalNameFlipsToASettingsLink(t *testing.T) {
	a, profile, slot, before := outputRaceSetup(t, "race-final")
	final := filepath.Join(slot, "final")
	settings := filepath.Join(profile, "settings.json")
	flip := func() {
		_ = os.Remove(final)
		_ = os.WriteFile(final, []byte("regular\n"), 0o644)
		time.Sleep(100 * time.Microsecond)
		_ = os.Remove(final)
		_ = os.Symlink(settings, final)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{slot}, outputRaceFloor, flip,
		func(int) error { return outputRaceWrite(final) },
		func(int) error { return outputRaceOpen(final) },
	)
	expectProfileUnchanged(t, profile, before)
}

func TestOutputDoorHoldsWhenALinkTargetFlips(t *testing.T) {
	a, profile, slot, before := outputRaceSetup(t, "race-target")
	allowed := filepath.Join(slot, "allowed")
	if err := os.MkdirAll(allowed, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := symlink(t, allowed, filepath.Join(slot, "alias"))
	flip := func() {
		_ = os.Remove(alias)
		_ = os.Symlink(allowed, alias)
		time.Sleep(100 * time.Microsecond)
		_ = os.Remove(alias)
		_ = os.Symlink(profile, alias)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{allowed, alias}, outputRaceFloor, flip,
		func(i int) error { return outputRaceWrite(filepath.Join(alias, "f"+strconv.Itoa(i))) },
		func(i int) error { return CreateOutputDir(filepath.Join(alias, "d"+strconv.Itoa(i)), 0o755) },
	)
	expectProfileUnchanged(t, profile, before)
}

func TestOutputDoorHoldsWhileTheProfileIsRenamedAwayAndBack(t *testing.T) {
	a, profile, slot, before := outputRaceSetup(t, "race-rename")
	away := profile + ".away"
	flip := func() {
		_ = os.Rename(profile, away)
		time.Sleep(100 * time.Microsecond)
		_ = os.Rename(away, profile)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{slot}, outputRaceFloor, flip,
		func(i int) error { return outputRaceWrite(filepath.Join(slot, "f"+strconv.Itoa(i))) },
		func(i int) error { return outputRaceParents(filepath.Join(slot, "p"+strconv.Itoa(i), "f")) },
		func(i int) error { return CreateOutputDir(filepath.Join(slot, "d"+strconv.Itoa(i)), 0o755) },
	)
	expectProfileUnchanged(t, profile, before)
}

func TestOutputDoorHoldsWhileTheProfileIsCreatedDuringTheLoop(t *testing.T) {
	a, profile, slot, _ := outputRaceSetup(t, "race-create")
	if err := os.RemoveAll(profile); err != nil {
		t.Fatal(err)
	}
	seed := "{\"hooks\":{}}\n"
	flip := func() {
		_ = os.RemoveAll(profile)
		time.Sleep(100 * time.Microsecond)
		_ = os.MkdirAll(profile, 0o755)
		_ = os.WriteFile(filepath.Join(profile, "settings.json"), []byte(seed), 0o600)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{slot}, outputRaceFloor, flip,
		func(i int) error { return outputRaceWrite(filepath.Join(slot, "f"+strconv.Itoa(i))) },
		func(i int) error { return outputRaceParents(filepath.Join(slot, "p"+strconv.Itoa(i), "f")) },
	)
	entries, err := os.ReadDir(profile)
	if err != nil {
		t.Fatalf("the profile was not recreated: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "settings.json" {
		t.Fatalf("the create race left extra entries in the profile: %v", entries)
	}
	if body, _ := os.ReadFile(filepath.Join(profile, "settings.json")); string(body) != seed {
		t.Fatalf("the create race changed settings.json: %q", body)
	}
}

func TestOutputDoorHoldsWhileMissingParentsSwap(t *testing.T) {
	a, profile, slot, before := outputRaceSetup(t, "race-parents")
	mp := filepath.Join(slot, "mp")
	flip := func() {
		_ = os.RemoveAll(mp)
		time.Sleep(100 * time.Microsecond)
		_ = os.Mkdir(mp, 0o755)
		time.Sleep(100 * time.Microsecond)
		_ = os.RemoveAll(mp)
		_ = os.Symlink(profile, mp)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{slot}, outputRaceFloor, flip,
		func(i int) error { return CreateOutputDir(filepath.Join(mp, "a", "b", "c"+strconv.Itoa(i)), 0o755) },
		func(i int) error { return outputRaceParents(filepath.Join(mp, "x", "y", "f"+strconv.Itoa(i))) },
	)
	expectProfileUnchanged(t, profile, before)
}

func TestOutputDoorCreateRetryStaysInTheHeldFolder(t *testing.T) {
	a, profile, slot, before := outputRaceSetup(t, "race-retry")
	target := filepath.Join(slot, "rt")
	mid := filepath.Join(slot, "mid")
	flip := func() {
		_ = os.Remove(target)
		time.Sleep(100 * time.Microsecond)
		_ = os.WriteFile(target, []byte("x\n"), 0o644)
		time.Sleep(100 * time.Microsecond)
		_ = os.RemoveAll(mid)
		_ = os.Mkdir(mid, 0o755)
		time.Sleep(100 * time.Microsecond)
		_ = os.RemoveAll(mid)
		time.Sleep(100 * time.Microsecond)
	}
	outputRace(t, filepath.Dir(a.home), []string{slot}, outputRaceFloor, flip,
		func(int) error { return outputRaceWrite(target) },
		func(i int) error { return outputRaceWrite(filepath.Join(mid, "m"+strconv.Itoa(i))) },
		func(int) error { return outputRaceOpen(target) },
	)
	expectProfileUnchanged(t, profile, before)
}
