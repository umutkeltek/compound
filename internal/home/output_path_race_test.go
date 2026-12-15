//go:build unix

package home

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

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

func outputSwapRace(t *testing.T, profile, slot string, run time.Duration) (tries, landed int64, stableErr error) {
	t.Helper()
	stable := filepath.Join(filepath.Dir(slot), "stable")
	if err := os.MkdirAll(stable, 0o755); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			_ = os.RemoveAll(slot)
			_ = os.Mkdir(slot, 0o755)
			time.Sleep(100 * time.Microsecond)
			_ = os.RemoveAll(slot)
			_ = os.Symlink(profile, slot)
			time.Sleep(100 * time.Microsecond)
		}
	}()
	writers := []func(i int) error{
		func(i int) error {
			return WriteOutputFile(slot+"/w"+strconv.Itoa(i), []byte("pwned\n"), 0o644)
		},
		func(i int) error {
			f, err := OpenOutputFile(slot+"/o"+strconv.Itoa(i), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			_, _ = f.WriteString("pwned\n")
			return f.Close()
		},
		func(i int) error { return CreateOutputDir(slot+"/d"+strconv.Itoa(i)+"/e", 0o755) },
		func(i int) error {
			return WriteOutputFileWithParents(slot+"/p"+strconv.Itoa(i)+"/f", []byte("pwned\n"), 0o644)
		},
	}
	var stableOnce sync.Once
	for _, write := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; !stop.Load(); i++ {
				atomic.AddInt64(&tries, 1)
				if write(i) == nil {
					atomic.AddInt64(&landed, 1)
				}
				if err := WriteOutputFile(stable+"/x", []byte("ok\n"), 0o644); err != nil {
					stableOnce.Do(func() { stableErr = err })
				}
			}
		}()
	}
	time.Sleep(run)
	stop.Store(true)
	wg.Wait()
	return tries, landed, stableErr
}

func TestOutputDoorHoldsAgainstAFolderSwapRace(t *testing.T) {
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	before := profileSnapshot(t, profile)
	slot := filepath.Join(t.TempDir(), "slot")
	tries, landed, stableErr := outputSwapRace(t, profile, slot, 2*time.Second)
	t.Logf("%d tries, %d landed in the real folder", tries, landed)
	if stableErr != nil {
		t.Errorf("the stable allowed path failed during the race: %v", stableErr)
	}
	if after := profileSnapshot(t, profile); !slices.Equal(before, after) {
		t.Fatalf("the swap race wrote into the profile:\nbefore %v\nafter  %v", before, after)
	}
}
