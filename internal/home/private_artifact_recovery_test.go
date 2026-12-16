package home

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func stagedRecoveryFixture(t *testing.T, body []byte) (string, string, string, string) {
	t.Helper()
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	stageName := ".artifact-123456789"
	stagePath := filepath.Join(homePath, "private", "artifacts", "sha256", stageName)
	if err := os.WriteFile(stagePath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	ref := ArtifactRefPrefix + hex.EncodeToString(sum[:])
	return homePath, stageName, stagePath, ref
}

func TestPrivateCustodyRecoveryRespectsWriterInAnotherProcess(t *testing.T) {
	if os.Getenv("COMPOUND_TEST_PRIVATE_STAGE_LOCK_CHILD") == "1" {
		homePath := os.Getenv("COMPOUND_TEST_PRIVATE_STAGE_LOCK_HOME")
		acquired, err := withPrivateArtifactDirectoryLock(homePath, false, func(_ *os.Root) error {
			fmt.Fprintln(os.Stdout, "READY")
			_, copyErr := io.Copy(io.Discard, os.Stdin)
			return copyErr
		})
		if err != nil || !acquired {
			t.Fatalf("child lock: acquired=%v err=%v", acquired, err)
		}
		return
	}
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPrivateCustodyRecoveryRespectsWriterInAnotherProcess$")
	cmd.Env = append(os.Environ(), "COMPOUND_TEST_PRIVATE_STAGE_LOCK_CHILD=1", "COMPOUND_TEST_PRIVATE_STAGE_LOCK_HOME="+homePath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	finished := false
	t.Cleanup(func() {
		if !finished {
			stdin.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "READY\n" {
		t.Fatalf("child did not hold lock: line=%q err=%v", line, err)
	}
	selection := PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}
	report := RepairPrivateCustody(homePath, selection)
	if report.OK || report.Counts.Manual == 0 || report.Changed {
		t.Fatalf("recovery crossed writer process: %+v", report)
	}
	if _, err := os.Lstat(stagePath); err != nil {
		t.Fatalf("stage changed while writer held lock: %v", err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	finished = true
	second := RepairPrivateCustody(homePath, selection)
	if !second.OK {
		t.Fatalf("recovery after writer exited: %+v", second)
	}
}

func TestPrivateCustodyRecoveryRefusesHomeReplacementBeforeLock(t *testing.T) {
	body := []byte("synthetic private body")
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, body)
	movedPath := homePath + "-prior"
	hooks := privateCustodyHooks{beforeArtifactLock: func() {
		if err := os.Rename(homePath, movedPath); err != nil {
			t.Fatal(err)
		}
		if err := Init(homePath, "replacement", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stagePath, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}}
	report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
	if report.OK || report.Counts.Manual == 0 || report.Changed {
		t.Fatalf("home replacement was recovered across generations: %+v", report)
	}
	for _, path := range []string{stagePath, filepath.Join(movedPath, "private", "artifacts", "sha256", stageName)} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("replacement changed stage %s: %v", path, err)
		}
	}
}

func TestPutPrivateLockedDoesNotPublishIntoReplacementHome(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("synthetic private body")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	movedPath := homePath + "-prior"
	_, _ = withPrivateArtifactDirectoryLock(homePath, false, func(root *os.Root) error {
		if err := os.Rename(homePath, movedPath); err != nil {
			t.Fatal(err)
		}
		if err := Init(homePath, "replacement", time.Now()); err != nil {
			t.Fatal(err)
		}
		_, putErr := store.putPrivateLocked(root, body)
		return putErr
	})
	if _, err := os.Lstat(filepath.Join(homePath, "private", "artifacts", "sha256", digest)); !os.IsNotExist(err) {
		t.Fatalf("writer published into replacement home: %v", err)
	}
}

func TestPutPrivateLockedDoesNotPublishIntoReplacementArtifactDirectory(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("synthetic private body")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	dir := filepath.Join(homePath, "private", "artifacts", "sha256")
	_, _ = withPrivateArtifactDirectoryLock(homePath, false, func(root *os.Root) error {
		if err := os.Rename(dir, dir+"-prior"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_, putErr := store.putPrivateLocked(root, body)
		return putErr
	})
	if _, err := os.Lstat(filepath.Join(dir, digest)); !os.IsNotExist(err) {
		t.Fatalf("writer published into replacement artifact directory: %v", err)
	}
}

func TestPrivateCustodyCLIRecoversExactSelectedStage(t *testing.T) {
	body := []byte("synthetic orphaned private stage")
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, body)
	var out, errOut bytes.Buffer
	code := RunPrivateCustodyCLI([]string{"private-custody", "repair", "--home", homePath, "--recover-stage", stageName + "=" + ref, "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("recovery exit=%d stderr=%s report=%s", code, errOut.String(), out.String())
	}
	if _, err := os.Lstat(stagePath); !os.IsNotExist(err) {
		t.Fatalf("stage remains after recovery: %v", err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.GetPrivate(ref)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("recovered body: err=%v match=%v", err, bytes.Equal(got, body))
	}
	if report := DiagnosePrivateCustody(homePath); !report.OK {
		t.Fatalf("doctor after recovery: %+v", report)
	}
	if !strings.Contains(out.String(), `"repaired"`) {
		t.Fatalf("recovery report omitted repaired result: %s", out.String())
	}
}

func TestPutPrivateLeavesOnlyVerifiedSingleLinkDigest(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.PutPrivate([]byte("synthetic newly written body"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(homePath, "private", "artifacts", "sha256")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != strings.TrimPrefix(ref, ArtifactRefPrefix) {
		t.Fatalf("successful writer left staging names: %+v", entries)
	}
	if report := DiagnosePrivateCustody(homePath); !report.OK {
		t.Fatalf("writer left doctor dirty: %+v", report)
	}
}

func TestPutPrivateRetainsStageWhenDigestDisappearsBeforeUnlink(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	privateDir := filepath.Join(homePath, "private", "artifacts", "sha256")
	body := []byte("synthetic interrupted publication")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	previous := syncRootedDirectoryFile
	t.Cleanup(func() { syncRootedDirectoryFile = previous })
	removed := false
	syncRootedDirectoryFile = func(rel string, file *os.File) error {
		if rel == "." && !removed {
			removed = true
			if err := os.Remove(filepath.Join(privateDir, digest)); err != nil {
				return err
			}
		}
		return previous(rel, file)
	}
	if ref, err := store.PutPrivate(body); err == nil {
		t.Fatalf("writer accepted missing digest: %s", ref)
	}
	if !removed {
		t.Fatal("test did not remove published digest")
	}
	entries, err := os.ReadDir(privateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".artifact-") {
		t.Fatalf("writer did not retain recoverable stage: %+v", entries)
	}
}

func TestPutPrivateRejectsDigestDisappearanceAfterUnlink(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("synthetic post-unlink disappearance")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	previous := syncRootedDirectoryFile
	t.Cleanup(func() { syncRootedDirectoryFile = previous })
	syncCount := 0
	syncRootedDirectoryFile = func(rel string, file *os.File) error {
		if rel == "." {
			syncCount++
			if syncCount == 2 {
				if err := os.Remove(filepath.Join(homePath, "private", "artifacts", "sha256", digest)); err != nil {
					return err
				}
			}
		}
		return previous(rel, file)
	}
	if ref, err := store.PutPrivate(body); err == nil {
		t.Fatalf("writer accepted digest removed after stage unlink: %s", ref)
	}
	if syncCount != 2 {
		t.Fatalf("test did not reach post-unlink sync: calls=%d", syncCount)
	}
}

func TestPutPrivateRejectsDirectorySyncEINVALAndRetainsStage(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	previous := syncRootedDirectoryFile
	t.Cleanup(func() { syncRootedDirectoryFile = previous })
	syncRootedDirectoryFile = func(rel string, file *os.File) error {
		if rel == "." {
			return syscall.EINVAL
		}
		return previous(rel, file)
	}
	body := []byte("synthetic unsynced private body")
	if ref, err := store.PutPrivate(body); err == nil {
		t.Fatalf("writer accepted EINVAL directory sync: %s", ref)
	}
	entries, err := os.ReadDir(filepath.Join(homePath, "private", "artifacts", "sha256"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || !strings.HasPrefix(entries[0].Name(), ".artifact-") && !strings.HasPrefix(entries[1].Name(), ".artifact-") {
		t.Fatalf("writer lost stage after EINVAL: %+v", entries)
	}
	syncRootedDirectoryFile = previous
	stageName := entries[0].Name()
	if !strings.HasPrefix(stageName, ".artifact-") {
		stageName = entries[1].Name()
	}
	sum := sha256.Sum256(body)
	ref := ArtifactRefPrefix + hex.EncodeToString(sum[:])
	retry := RepairPrivateCustody(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}})
	if !retry.OK {
		t.Fatalf("writer stage could not be recovered after sync resumed: %+v", retry)
	}
}

func TestPrivateCustodyRecoveryRejectsDirectorySyncEINVAL(t *testing.T) {
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	previous := syncRootedDirectoryFile
	t.Cleanup(func() { syncRootedDirectoryFile = previous })
	injected := false
	syncRootedDirectoryFile = func(rel string, file *os.File) error {
		if rel == "." {
			injected = true
			return syscall.EINVAL
		}
		return previous(rel, file)
	}
	selection := PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}
	first := RepairPrivateCustody(homePath, selection)
	if !injected {
		t.Fatal("test did not inject private directory sync failure")
	}
	if first.OK || first.Counts.Manual == 0 {
		t.Fatalf("recovery accepted EINVAL directory sync: %+v", first)
	}
	if _, err := os.Lstat(stagePath); err != nil {
		t.Fatalf("recovery lost stage after EINVAL: %v", err)
	}
	syncRootedDirectoryFile = previous
	if retry := RepairPrivateCustody(homePath, selection); !retry.OK {
		t.Fatalf("recovery did not resume after sync resumed: %+v", retry)
	}
}

func TestPrivateCustodyRecoveryRequiresExactSelection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pairs []string
	}{
		{"missing digest", []string{".artifact-123456789"}},
		{"path traversal", []string{"../.artifact-123456789=artifact:sha256:" + strings.Repeat("a", 64)}},
		{"wrong reference", []string{".artifact-123456789=artifact:sha256:bad"}},
		{"duplicate", []string{".artifact-123456789=artifact:sha256:" + strings.Repeat("a", 64), ".artifact-123456789=artifact:sha256:" + strings.Repeat("b", 64)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath, _, stagePath, _ := stagedRecoveryFixture(t, []byte("synthetic private body"))
			args := []string{"private-custody", "repair", "--home", homePath}
			for _, pair := range tc.pairs {
				args = append(args, "--recover-stage", pair)
			}
			var out, errOut bytes.Buffer
			if code := RunPrivateCustodyCLI(args, &out, &errOut); code != 2 {
				t.Fatalf("invalid selection exit=%d stderr=%s report=%s", code, errOut.String(), out.String())
			}
			if _, err := os.Lstat(stagePath); err != nil {
				t.Fatalf("invalid selection changed stage: %v", err)
			}
		})
	}
}

func TestPrivateCustodyRecoveryRefusesChangedOrUnsafeStage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, stagePath string)
	}{
		{"wrong bytes", func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte("different"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink", func(t *testing.T, path string) {
			t.Helper()
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("synthetic private body"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"hardlink", func(t *testing.T, path string) {
			t.Helper()
			if err := os.Link(path, filepath.Join(t.TempDir(), "external")); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
			tc.change(t, stagePath)
			report := RepairPrivateCustody(homePath, PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}})
			if report.OK || report.Counts.Manual == 0 || report.Changed {
				t.Fatalf("unsafe stage recovered: %+v", report)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(stagePath), strings.TrimPrefix(ref, ArtifactRefPrefix))); !os.IsNotExist(err) {
				t.Fatalf("unsafe stage published digest: %v", err)
			}
		})
	}
}

func TestPrivateCustodyRecoveryResumesLinkedStage(t *testing.T) {
	for _, tc := range []struct {
		name string
		link bool
	}{
		{"same inode", true},
		{"independent matching digest", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte("synthetic linked stage")
			homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, body)
			digestPath := filepath.Join(filepath.Dir(stagePath), strings.TrimPrefix(ref, ArtifactRefPrefix))
			var err error
			if tc.link {
				err = os.Link(stagePath, digestPath)
			} else {
				err = os.WriteFile(digestPath, body, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			report := RepairPrivateCustody(homePath, PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}})
			if !report.OK || !report.Changed {
				t.Fatalf("linked stage recovery: %+v", report)
			}
			if _, err := os.Lstat(stagePath); !os.IsNotExist(err) {
				t.Fatalf("stage remains: %v", err)
			}
			if !DiagnosePrivateCustody(homePath).OK {
				t.Fatal("doctor remains dirty")
			}
		})
	}
}

func TestPrivateCustodyRecoveryRefusesMissingStageWithoutExactDigest(t *testing.T) {
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	if err := os.Remove(stagePath); err != nil {
		t.Fatal(err)
	}
	report := RepairPrivateCustody(homePath, PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}})
	if report.OK || report.Counts.Manual == 0 || report.Changed {
		t.Fatalf("missing stage accepted: %+v", report)
	}
}

func TestPrivateCustodyRecoveryDryRunAndIdempotentRetry(t *testing.T) {
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	selection := PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}
	dry := selection
	dry.DryRun = true
	preview := RepairPrivateCustody(homePath, dry)
	if preview.OK || preview.Changed || len(preview.Actions) != 1 || preview.Actions[0].Status != "dry_run" {
		t.Fatalf("dry-run status: %+v", preview)
	}
	if _, err := os.Lstat(stagePath); err != nil {
		t.Fatalf("dry-run changed stage: %v", err)
	}
	first := RepairPrivateCustody(homePath, selection)
	if !first.OK || !first.Changed {
		t.Fatalf("first recovery: %+v", first)
	}
	second := RepairPrivateCustody(homePath, selection)
	if !second.OK || second.Changed || second.Status != "ok" {
		t.Fatalf("idempotent retry: %+v", second)
	}
}

func TestPrivateCustodyRecoveryDoesNotReplaceDifferentDigestObject(t *testing.T) {
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	digestPath := filepath.Join(filepath.Dir(stagePath), strings.TrimPrefix(ref, ArtifactRefPrefix))
	other := []byte("different digest bytes")
	if err := os.WriteFile(digestPath, other, 0o600); err != nil {
		t.Fatal(err)
	}
	report := RepairPrivateCustody(homePath, PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}})
	if report.OK || report.Counts.Manual == 0 {
		t.Fatalf("conflicting digest accepted: %+v", report)
	}
	if _, err := os.Lstat(stagePath); err != nil {
		t.Fatalf("stage lost: %v", err)
	}
	got, err := os.ReadFile(digestPath)
	if err != nil || !bytes.Equal(got, other) {
		t.Fatalf("existing digest overwritten: err=%v match=%v", err, bytes.Equal(got, other))
	}
}

func TestPrivateCustodyRecoveryReturnsBusyWhileWriterHoldsDirectory(t *testing.T) {
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	acquired, err := withPrivateArtifactDirectoryLock(homePath, false, func(_ *os.Root) error {
		report := RepairPrivateCustody(homePath, PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}})
		if report.OK || report.Counts.Manual == 0 || report.Changed {
			t.Fatalf("live writer stage was recovered: %+v", report)
		}
		if _, err := os.Lstat(stagePath); err != nil {
			t.Fatalf("live writer stage changed: %v", err)
		}
		return nil
	})
	if err != nil || !acquired {
		t.Fatalf("hold writer lock: acquired=%v err=%v", acquired, err)
	}
}

func TestPrivateCustodyRecoveryDoesNotHoldWritersThroughDeepScan(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		mode, want := "repair", "repaired"
		if dryRun {
			mode, want = "dry_run", "dry_run"
		}
		t.Run(mode, func(t *testing.T) {
			homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
			store, err := NewArtifactStore(homePath)
			if err != nil {
				t.Fatal(err)
			}
			const objects = 1024
			for i := range objects {
				writePrivateObject(t, homePath, bytes.Repeat([]byte(fmt.Sprintf("%08x|", i)), 2048), 0o600)
			}
			writerBody := []byte("private body written while the deep scan runs")
			sum := sha256.Sum256(writerBody)
			type landed struct {
				at  time.Time
				err error
			}
			results := make(chan landed, 1)
			var reached time.Time
			var done landed
			paused := false
			hooks := privateCustodyHooks{beforeObjectRead: func(string) {
				if paused {
					return
				}
				paused = true
				reached = time.Now()
				go func() {
					_, err := store.PutPrivate(writerBody)
					results <- landed{time.Now(), err}
				}()
				select {
				case done = <-results:
				case <-time.After(15 * time.Second):
				}
			}}
			report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, DryRun: dryRun, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
			if reached.IsZero() {
				t.Fatalf("deep scan of %d objects never started: %+v", objects, report)
			}
			if done.at.IsZero() {
				t.Fatalf("writer of a private file was still blocked 15 s later while the deep scan stood on its first of %d objects: %+v", objects, report)
			}
			if done.err != nil {
				t.Fatalf("writer failed: %v", done.err)
			}
			got, err := os.ReadFile(filepath.Join(filepath.Dir(stagePath), hex.EncodeToString(sum[:])))
			if err != nil || !bytes.Equal(got, writerBody) {
				t.Fatalf("writer object: err=%v match=%v", err, bytes.Equal(got, writerBody))
			}
			t.Logf("writer finished %s after the scan reached its first object; the scan went on for %s", done.at.Sub(reached), time.Since(done.at))
			checked := objects + 5
			if dryRun {
				checked = objects + 4
			}
			if report.Counts.Checked != checked || report.Counts.Manual != 0 || len(report.Actions) != 1 || report.Actions[0].Status != want || report.Changed == dryRun || report.OK != !dryRun {
				t.Fatalf("%s over the deep-scanned store: %+v", mode, report)
			}
			_, stageErr := os.Lstat(stagePath)
			if dryRun == errors.Is(stageErr, os.ErrNotExist) {
				t.Fatalf("%s left the stage in the wrong state: %v", mode, stageErr)
			}
		})
	}
}

type privateStageWriter struct {
	stage   string
	held    chan struct{}
	finish  chan struct{}
	done    chan struct{}
	err     error
	started bool
}

func newPrivateStageWriter(stage string) *privateStageWriter {
	return &privateStageWriter{stage: stage, held: make(chan struct{}), finish: make(chan struct{}), done: make(chan struct{})}
}

func (w *privateStageWriter) begin(t *testing.T, homePath string) {
	t.Helper()
	if w.started {
		return
	}
	w.started = true
	t.Cleanup(func() { w.stop(t) })
	go func() {
		_, w.err = withPrivateArtifactDirectoryLock(homePath, false, func(locked *os.Root) error {
			file, err := locked.OpenFile(w.stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			if _, err := file.Write([]byte("private body of a live writer")); err != nil {
				return errors.Join(err, file.Close())
			}
			if err := file.Close(); err != nil {
				return err
			}
			close(w.held)
			<-w.finish
			return locked.Remove(w.stage)
		})
		close(w.done)
	}()
	select {
	case <-w.held:
	case <-w.done:
		t.Fatalf("private stage writer ended before it held the store lock: %v", w.err)
	case <-time.After(15 * time.Second):
		t.Fatal("private stage writer did not hold the store lock")
	}
}

func (w *privateStageWriter) stop(t *testing.T) {
	t.Helper()
	select {
	case <-w.finish:
	case <-w.done:
	default:
		close(w.finish)
	}
	select {
	case <-w.done:
	case <-time.After(15 * time.Second):
		t.Fatal("private stage writer did not release the store lock")
	}
	if w.err != nil {
		t.Fatalf("private stage writer: %v", w.err)
	}
}

func privateStageFindings(report PrivateCustodyReport, stage string) []PrivateCustodyFinding {
	var mine []PrivateCustodyFinding
	for _, f := range report.Findings {
		if f.Kind == "private_digest_object" && f.Actual == stage {
			mine = append(mine, f)
		}
	}
	return mine
}

func privateCustodyHomeWithoutStage(t *testing.T) string {
	t.Helper()
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := Init(homePath, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	writePrivateObject(t, homePath, []byte("stored private body"), 0o600)
	return homePath
}

func recoverablePrivateStageStore(t *testing.T) (string, string, string, string) {
	t.Helper()
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	writePrivateObject(t, homePath, []byte("stored private body"), 0o600)
	return homePath, stageName, stagePath, ref
}

func leaveOrphanPrivateStage(t *testing.T, homePath, stage string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(homePath, "private", "artifacts", "sha256", stage), []byte("private body of a writer that died"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runPrivateCustodyRepair(t *testing.T, homePath string, selection []PrivateStageRecovery, dryRun bool) (int, PrivateCustodyReport) {
	t.Helper()
	args := []string{"private-custody", "repair", "--home", homePath, "--json"}
	for _, stage := range selection {
		args = append(args, "--recover-stage", stage.Name+"="+stage.ExpectedRef)
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	var out, errOut bytes.Buffer
	code := RunPrivateCustodyCLI(args, &out, &errOut)
	var report PrivateCustodyReport
	if err := json.NewDecoder(&out).Decode(&report); err != nil {
		t.Fatalf("decode private custody report: %v stdout=%s stderr=%s", err, out.String(), errOut.String())
	}
	return code, report
}

func TestPrivateCustodyScanReportsLiveWriterStageInFlight(t *testing.T) {
	const writerStage = ".artifact-987654321"
	inFlight := func(t *testing.T, report PrivateCustodyReport) PrivateCustodyFinding {
		t.Helper()
		mine := privateStageFindings(report, writerStage)
		if len(mine) != 1 || mine[0].Status != "in_flight" || report.Counts.Manual != 0 {
			t.Fatalf("stage %s of a live writer: findings %+v, want one in_flight and no manual finding; report %+v", writerStage, mine, report)
		}
		return mine[0]
	}
	recovered := func(t *testing.T, report PrivateCustodyReport, stagePath string) {
		t.Helper()
		if privateCustodyExitCode(report) != 0 || report.Status != "repaired" || !report.Changed {
			t.Fatalf("a repair that recovered the selected stage exits %d beside a live writer: %+v", privateCustodyExitCode(report), report)
		}
		if _, err := os.Lstat(stagePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("selected stage after the repair: %v", err)
		}
	}

	t.Run("repair_without_selection", func(t *testing.T) {
		homePath := privateCustodyHomeWithoutStage(t)
		writer := newPrivateStageWriter(writerStage)
		writer.begin(t, homePath)
		code, report := runPrivateCustodyRepair(t, homePath, nil, false)
		if code != 0 || report.Status != "ok" {
			t.Fatalf("a live writer's stage failed the repair of a clean store: exit=%d %+v", code, report)
		}
		inFlight(t, report)
	})
	t.Run("recover_while_a_writer_is_held_from_before_the_listing", func(t *testing.T) {
		homePath, stageName, stagePath, ref := recoverablePrivateStageStore(t)
		writer := newPrivateStageWriter(writerStage)
		hooks := privateCustodyHooks{
			afterArtifactLock: func() { writer.begin(t, homePath) },
			beforeObjectRead:  func(string) { writer.begin(t, homePath) },
		}
		report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
		recovered(t, report, stagePath)
		if finding := inFlight(t, report); finding.Action != "retry" {
			t.Fatalf("stage of a writer that holds the store lock: %+v", finding)
		}
	})
	t.Run("recover_dry_run_while_a_writer_is_held_from_before_the_listing", func(t *testing.T) {
		homePath, stageName, _, ref := recoverablePrivateStageStore(t)
		writer := newPrivateStageWriter(writerStage)
		hooks := privateCustodyHooks{
			afterArtifactLock: func() { writer.begin(t, homePath) },
			beforeObjectRead:  func(string) { writer.begin(t, homePath) },
		}
		report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, DryRun: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
		inFlight(t, report)
		if report.Status != "dry_run" || report.Counts.Drift != 1 || len(report.Actions) != 1 || report.Changed {
			t.Fatalf("dry-run beside a live writer: %+v", report)
		}
	})
	t.Run("recover_while_a_writer_finishes_after_the_listing", func(t *testing.T) {
		homePath, stageName, stagePath, ref := recoverablePrivateStageStore(t)
		writer := newPrivateStageWriter(writerStage)
		hooks := privateCustodyHooks{
			afterArtifactLock: func() { writer.begin(t, homePath) },
			beforeObjectRead:  func(string) { writer.stop(t) },
		}
		report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
		recovered(t, report, stagePath)
		if finding := inFlight(t, report); finding.Action != "none" {
			t.Fatalf("stage of a writer that finished during the scan: %+v", finding)
		}
	})
	t.Run("recover_while_a_writer_starts_after_the_listing", func(t *testing.T) {
		homePath, stageName, stagePath, ref := recoverablePrivateStageStore(t)
		writer := newPrivateStageWriter(writerStage)
		hooks := privateCustodyHooks{beforeObjectRead: func(string) { writer.begin(t, homePath) }}
		report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
		recovered(t, report, stagePath)
		if finding := inFlight(t, report); finding.Action != "retry" {
			t.Fatalf("stage of a writer that started during the scan: %+v", finding)
		}
	})
	for _, mode := range []struct {
		name string
		fast bool
	}{{name: "deep"}, {name: "fast", fast: true}} {
		t.Run("diagnose_"+mode.name+"_while_a_writer_is_held", func(t *testing.T) {
			homePath := privateCustodyHomeWithoutStage(t)
			writer := newPrivateStageWriter(writerStage)
			writer.begin(t, homePath)
			report := PrivateCustody(homePath, PrivateCustodyOptions{SkipDigest: mode.fast})
			if privateCustodyExitCode(report) != 0 || report.Status != "ok" {
				t.Fatalf("a live writer's stage failed the %s diagnose of a clean store: exit=%d %+v", mode.name, privateCustodyExitCode(report), report)
			}
			inFlight(t, report)
		})
	}
}

func TestPrivateCustodyScanReportsOrphanStageManual(t *testing.T) {
	const orphanStage = ".artifact-555000111"
	orphan := func(t *testing.T, report PrivateCustodyReport) {
		t.Helper()
		mine := privateStageFindings(report, orphanStage)
		if len(mine) != 1 || mine[0].Status != "manual" || mine[0].Action != "manual" || mine[0].Detail != "invalid digest object name" || report.OK {
			t.Fatalf("orphan stage %s: findings %+v, want one manual finding that fails the report; report %+v", orphanStage, mine, report)
		}
	}

	t.Run("present_before_the_scan", func(t *testing.T) {
		homePath, stageName, stagePath, ref := recoverablePrivateStageStore(t)
		leaveOrphanPrivateStage(t, homePath, orphanStage)
		code, report := runPrivateCustodyRepair(t, homePath, []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}, false)
		orphan(t, report)
		if code != 1 || report.Counts.Manual != 1 || report.Status != "manual" || !report.Changed {
			t.Fatalf("an orphan stage beside a recovery: exit=%d %+v", code, report)
		}
		if _, err := os.Lstat(stagePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the selected stage was not recovered beside the orphan: %v", err)
		}
	})
	t.Run("left_while_the_scan_ran", func(t *testing.T) {
		homePath, stageName, stagePath, ref := recoverablePrivateStageStore(t)
		left := false
		hooks := privateCustodyHooks{beforeObjectRead: func(string) {
			if left {
				return
			}
			left = true
			leaveOrphanPrivateStage(t, homePath, orphanStage)
		}}
		report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
		if privateCustodyExitCode(report) != 1 {
			t.Fatalf("an orphan stage left while the scan ran is not reported: exit=%d %+v", privateCustodyExitCode(report), report)
		}
		orphan(t, report)
		if report.Counts.Manual != 1 || report.Status != "manual" || !report.Changed {
			t.Fatalf("an orphan stage left while the scan ran: exit=%d %+v", privateCustodyExitCode(report), report)
		}
		if _, err := os.Lstat(stagePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the selected stage was not recovered beside the orphan: %v", err)
		}
	})
	t.Run("present_before_the_scan_without_selection", func(t *testing.T) {
		homePath := privateCustodyHomeWithoutStage(t)
		leaveOrphanPrivateStage(t, homePath, orphanStage)
		code, report := runPrivateCustodyRepair(t, homePath, nil, false)
		orphan(t, report)
		if code != 1 || report.Counts.Manual != 1 || report.Status != "manual" || report.Changed {
			t.Fatalf("an orphan stage in a store without a selection: exit=%d %+v", code, report)
		}
	})
}

func TestPrivateCustodyScanLeavesAnOrphanBesideALiveWriterToTheNextRun(t *testing.T) {
	const writerStage, orphanStage = ".artifact-987654321", ".artifact-555000111"
	homePath, stageName, stagePath, ref := recoverablePrivateStageStore(t)
	leaveOrphanPrivateStage(t, homePath, orphanStage)
	writer := newPrivateStageWriter(writerStage)
	hooks := privateCustodyHooks{beforeObjectRead: func(string) { writer.begin(t, homePath) }}
	selection := []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}
	report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: selection}, hooks)
	if privateCustodyExitCode(report) != 0 || report.Status != "repaired" || !report.Changed {
		t.Fatalf("a repair that recovered the selected stage exits %d beside a live writer and an orphan: %+v", privateCustodyExitCode(report), report)
	}
	for _, stage := range []string{writerStage, orphanStage} {
		if mine := privateStageFindings(report, stage); len(mine) != 1 || mine[0].Status != "in_flight" || mine[0].Action != "retry" {
			t.Fatalf("stage %s beside a live writer: findings %+v, want in_flight with action retry; report %+v", stage, mine, report)
		}
	}
	if _, err := os.Lstat(stagePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the selected stage was not recovered: %v", err)
	}
	writer.stop(t)
	code, again := runPrivateCustodyRepair(t, homePath, nil, false)
	if mine := privateStageFindings(again, orphanStage); code != 1 || len(mine) != 1 || mine[0].Status != "manual" {
		t.Fatalf("the orphan stage once the writer is gone: exit=%d findings %+v report %+v", code, mine, again)
	}
}

func TestArchiveRestoreValidationReportsStagedPrivateStageManual(t *testing.T) {
	homePath := privateCustodyHomeWithoutStage(t)
	root, err := os.OpenRoot(homePath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	target := &archiveRestoreTarget{root: root, displayPath: homePath}
	if err := target.validatePinnedHomeWithStreamed(false); err != nil {
		t.Fatalf("restore validation of a staged tree without a stage: %v", err)
	}
	const orphanStage = ".artifact-555000112"
	leaveOrphanPrivateStage(t, homePath, orphanStage)
	err = target.validatePinnedHomeWithStreamed(false)
	if err == nil || !strings.Contains(err.Error(), "status=manual") || !strings.Contains(err.Error(), orphanStage) || !strings.Contains(err.Error(), "invalid digest object name") {
		t.Fatalf("restore validation of a staged tree with an orphan stage: %v", err)
	}
}

func TestPrivateCustodyRecoveryRefusesStageReplacement(t *testing.T) {
	for _, point := range []string{"before_link", "before_unlink"} {
		t.Run(point, func(t *testing.T) {
			homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
			replacement := []byte("different private body")
			replace := func(string) {
				if err := os.Remove(stagePath); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(stagePath, replacement, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			hooks := privateCustodyHooks{}
			if point == "before_link" {
				hooks.beforeStageLink = replace
			} else {
				hooks.beforeStageUnlink = replace
			}
			report := privateCustodyWithHooks(homePath, PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}, hooks)
			if report.OK || report.Counts.Manual == 0 {
				t.Fatalf("replacement accepted: %+v", report)
			}
			if point == "before_unlink" && !report.Changed {
				t.Fatalf("partial digest publication was not reported: %+v", report)
			}
			got, err := os.ReadFile(stagePath)
			if err != nil || !bytes.Equal(got, replacement) {
				t.Fatalf("replacement stage was removed or changed: err=%v match=%v", err, bytes.Equal(got, replacement))
			}
		})
	}
}

func TestPrivateCustodyRecoveryReportsPartialSyncFailureAndRetries(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		t.Run(fmt.Sprintf("sync_%d", failAt), func(t *testing.T) {
			homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
			selection := PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}
			calls := 0
			hooks := privateCustodyHooks{syncRecoveryDir: func(root *os.Root, rel, display, kind string) error {
				calls++
				if calls == failAt {
					return errors.New("injected directory sync failure")
				}
				return syncRootedDirectory(root, rel, display, kind)
			}}
			first := privateCustodyWithHooks(homePath, selection, hooks)
			if first.OK || first.Counts.Manual == 0 || !first.Changed {
				t.Fatalf("partial sync failure not retained in report: %+v", first)
			}
			if failAt == 1 {
				if _, err := os.Lstat(stagePath); err != nil {
					t.Fatalf("stage lost before durable digest sync: %v", err)
				}
			} else {
				stillFailing := privateCustodyWithHooks(homePath, selection, privateCustodyHooks{syncRecoveryDir: func(*os.Root, string, string, string) error {
					return errors.New("directory sync still unavailable")
				}})
				if stillFailing.OK || stillFailing.Counts.Manual == 0 {
					t.Fatalf("absent-stage retry claimed durability without syncing: %+v", stillFailing)
				}
			}
			second := RepairPrivateCustody(homePath, selection)
			if !second.OK || !DiagnosePrivateCustody(homePath).OK {
				t.Fatalf("retry did not finish custody: %+v", second)
			}
		})
	}
}

func TestPrivateCustodyRecoveryRetriesAfterConflictingDigest(t *testing.T) {
	homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
	digestPath := filepath.Join(filepath.Dir(stagePath), strings.TrimPrefix(ref, ArtifactRefPrefix))
	if err := os.Symlink(stagePath, digestPath); err != nil {
		t.Fatal(err)
	}
	selection := PrivateCustodyOptions{RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}
	first := RepairPrivateCustody(homePath, selection)
	if first.OK || first.Counts.Manual == 0 {
		t.Fatalf("conflicting digest accepted: %+v", first)
	}
	if _, err := os.Lstat(stagePath); err != nil {
		t.Fatalf("stage lost on failure: %v", err)
	}
	if err := os.Remove(digestPath); err != nil {
		t.Fatal(err)
	}
	second := RepairPrivateCustody(homePath, selection)
	if !second.OK || !second.Changed {
		t.Fatalf("retry failed: %+v", second)
	}
}

func TestPrivateCustodyRecoveryRetriesAfterLinkOrUnlinkFailure(t *testing.T) {
	for _, point := range []string{"link", "unlink"} {
		t.Run(point, func(t *testing.T) {
			homePath, stageName, stagePath, ref := stagedRecoveryFixture(t, []byte("synthetic private body"))
			dir := filepath.Dir(stagePath)
			denyWrite := func(string) {
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
			}
			hooks := privateCustodyHooks{}
			if point == "link" {
				hooks.beforeStageLink = denyWrite
			} else {
				hooks.beforeStageUnlink = denyWrite
			}
			selection := PrivateCustodyOptions{Repair: true, RecoverStages: []PrivateStageRecovery{{Name: stageName, ExpectedRef: ref}}}
			first := privateCustodyWithHooks(homePath, selection, hooks)
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if first.OK || first.Counts.Manual == 0 || first.Changed != (point == "unlink") {
				t.Fatalf("%s failure was not reported accurately: %+v", point, first)
			}
			if _, err := os.Lstat(stagePath); err != nil {
				t.Fatalf("stage lost after %s failure: %v", point, err)
			}
			second := RepairPrivateCustody(homePath, selection)
			if !second.OK || !DiagnosePrivateCustody(homePath).OK {
				t.Fatalf("%s retry failed: %+v", point, second)
			}
		})
	}
}
