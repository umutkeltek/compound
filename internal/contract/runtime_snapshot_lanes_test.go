package contract

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"compound/internal/breadth"
	"compound/internal/capgraph"
	"golang.org/x/sys/unix"
)

const runtimeSnapshotLaneTestTimeout = 2 * time.Second

func awaitRuntimeSnapshotLaneValue[T any](t *testing.T, name string, values <-chan T) T {
	t.Helper()
	timer := time.NewTimer(runtimeSnapshotLaneTestTimeout)
	defer timer.Stop()
	select {
	case value, ok := <-values:
		if !ok {
			t.Fatalf("%s closed before delivering a value", name)
		}
		return value
	case <-timer.C:
		t.Fatalf("timed out after %s waiting for %s", runtimeSnapshotLaneTestTimeout, name)
		var zero T
		return zero
	}
}

func awaitRuntimeSnapshotLaneSignal(t *testing.T, name string, signal <-chan struct{}) {
	t.Helper()
	timer := time.NewTimer(runtimeSnapshotLaneTestTimeout)
	defer timer.Stop()
	select {
	case <-signal:
	case <-timer.C:
		t.Fatalf("timed out after %s waiting for %s", runtimeSnapshotLaneTestTimeout, name)
	}
}

func closeRuntimeSnapshotLaneSignalOnce(signal chan struct{}) func() {
	var once sync.Once
	return func() {
		once.Do(func() { close(signal) })
	}
}

func waitForRuntimeSnapshotLanePeer(name string, signal <-chan struct{}) error {
	timer := time.NewTimer(2 * runtimeSnapshotLaneTestTimeout)
	defer timer.Stop()
	select {
	case <-signal:
		return nil
	case <-timer.C:
		return fmt.Errorf("timed out waiting for test peer %s", name)
	}
}

func TestJoinRuntimeSnapshotLanesActuallyOverlaps(t *testing.T) {
	leftStarted := make(chan struct{})
	rightStarted := make(chan struct{})
	release := make(chan struct{})
	signalLeftStarted := closeRuntimeSnapshotLaneSignalOnce(leftStarted)
	signalRightStarted := closeRuntimeSnapshotLaneSignalOnce(rightStarted)
	releaseLanes := closeRuntimeSnapshotLaneSignalOnce(release)
	t.Cleanup(releaseLanes)
	type joinedResult struct {
		left  int
		right string
		err   error
	}
	done := make(chan joinedResult, 1)
	go func() {
		left, right, err := joinRuntimeSnapshotLanes(
			func() (int, error) {
				signalLeftStarted()
				if err := waitForRuntimeSnapshotLanePeer("lane release", release); err != nil {
					return 0, err
				}
				return 7, nil
			},
			func() (string, error) {
				signalRightStarted()
				if err := waitForRuntimeSnapshotLanePeer("lane release", release); err != nil {
					return "", err
				}
				return "memory", nil
			},
		)
		done <- joinedResult{left: left, right: right, err: err}
	}()
	for name, started := range map[string]<-chan struct{}{"capability": leftStarted, "memory": rightStarted} {
		awaitRuntimeSnapshotLaneSignal(t, name+" lane start", started)
	}
	select {
	case result := <-done:
		t.Fatalf("joined helper returned before both lanes released: %+v", result)
	default:
	}
	releaseLanes()
	result := awaitRuntimeSnapshotLaneValue(t, "joined runtime lanes", done)
	if result.err != nil || result.left != 7 || result.right != "memory" {
		t.Fatalf("joined result = %+v", result)
	}
}

func TestJoinRuntimeSnapshotLanesWaitsForPeerOnError(t *testing.T) {
	wantErr := errors.New("capability failed")
	rightStarted := make(chan struct{})
	releaseRight := make(chan struct{})
	rightFinished := make(chan struct{})
	signalRightStarted := closeRuntimeSnapshotLaneSignalOnce(rightStarted)
	releaseRightLane := closeRuntimeSnapshotLaneSignalOnce(releaseRight)
	signalRightFinished := closeRuntimeSnapshotLaneSignalOnce(rightFinished)
	t.Cleanup(signalRightStarted)
	t.Cleanup(releaseRightLane)
	done := make(chan error, 1)
	go func() {
		_, _, err := joinRuntimeSnapshotLanes(
			func() (int, error) {
				if err := waitForRuntimeSnapshotLanePeer("right lane start", rightStarted); err != nil {
					return 0, err
				}
				return 0, wantErr
			},
			func() (string, error) {
				signalRightStarted()
				if err := waitForRuntimeSnapshotLanePeer("right lane release", releaseRight); err != nil {
					return "", err
				}
				signalRightFinished()
				return "late activity complete", nil
			},
		)
		done <- err
	}()
	awaitRuntimeSnapshotLaneSignal(t, "right lane start", rightStarted)
	select {
	case err := <-done:
		t.Fatalf("error path returned while peer could still mutate: %v", err)
	default:
	}
	releaseRightLane()
	err := awaitRuntimeSnapshotLaneValue(t, "joined error after peer completion", done)
	if !errors.Is(err, wantErr) {
		t.Fatalf("joined error = %v, want %v", err, wantErr)
	}
	awaitRuntimeSnapshotLaneSignal(t, "right lane completion", rightFinished)
}

func TestRuntimeSnapshotRejectsInvalidHooksBeforeStartingCacheLanes(t *testing.T) {
	home := t.TempDir()
	graph, err := capgraph.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Add(capgraph.Node{
		ID: "skill:must-not-run", Kind: "skill", Name: "must not run",
		Triggers: []string{"cache activity"}, Weight: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(InstalledHooksPath(home)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(InstalledHooksPath(home), []byte("schema_version: wrong\nhooks: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	embedder := &runtimeSemanticEmbedder{task: "cache activity"}
	priorResolver := breadthEmbedderResolver
	breadthEmbedderResolver = func(string) (breadth.EmbedderAdapter, bool) { return embedder, true }
	t.Cleanup(func() { breadthEmbedderResolver = priorResolver })

	_, err = loadRuntimeSnapshot(Input{
		Harness: "codex", Cwd: "/repo/compound", Task: embedder.task,
		RepoKind: "control-plane", RepoKindVia: "fixture", Mode: "execute",
	}, DefaultPolicy(), home, nil, nil)
	if err == nil {
		t.Fatal("invalid installed-hook authority unexpectedly materialized")
	}
	if embedder.taskCalls != 0 {
		t.Fatalf("cache lane embedded the task %d time(s) before hook validation rejected the request", embedder.taskCalls)
	}
}

// The pipe models a slow external intake read. The memory snapshot can finish
// only after the normal intake reader opens it. A serial build misses the
// rendezvous, even when both inputs are small or the filesystem cache is warm.
func TestPromptMaterializationOverlapsExternalIntake(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "inbox", "external-repo-intake", "batch")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	summary := filepath.Join(dir, "run-summary.json")
	if err := unix.Mkfifo(summary, 0600); err != nil {
		t.Fatal(err)
	}
	// Release a blocked writer even if a regression skips the intake read.
	t.Cleanup(func() {
		reader, err := os.OpenFile(summary, os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			reader.Close()
		}
	})
	readStarted := make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		writer, err := os.OpenFile(summary, os.O_WRONLY, 0)
		if err == nil {
			close(readStarted)
			_, err = writer.WriteString(`{"decisions":[{"repo":"example/fixture","decision":"reference_only"}]}`)
			closeErr := writer.Close()
			err = errors.Join(err, closeErr)
		}
		writeDone <- err
	}()
	prior := runtimeMemoryDependenciesCaptured
	defer func() { runtimeMemoryDependenciesCaptured = prior }()
	overlapErr := errors.New("memory snapshot did not reach the dependency capture")
	runtimeMemoryDependenciesCaptured = func() {
		overlapErr = waitForRuntimeSnapshotLanePeer("external intake reader", readStarted)
	}
	input := Input{Harness: "codex", Cwd: t.TempDir(), Task: "example/fixture", RepoKind: "product", RepoKindVia: "flag", Mode: "execute", ReadOnlyRetrieval: true}
	got, err := MaterializeRuntime(input, DefaultPolicy(), home, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if overlapErr != nil {
		t.Fatal(overlapErr)
	}
	if err := awaitRuntimeSnapshotLaneValue(t, "intake fixture", writeDone); err != nil {
		t.Fatal(err)
	}
	if !includedRefPresent(got.ContextPack.Included, externalRepoIntakeRef(input.Task)) {
		t.Fatal("prompt context lost the independently read external evidence")
	}
}

type waitingCapabilityEmbedder struct {
	runtimeSemanticEmbedder
	memoryReady chan struct{}
	waitErr     error
}

func (e *waitingCapabilityEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if e.waitErr == nil {
		e.waitErr = waitForRuntimeSnapshotLanePeer("memory dependencies", e.memoryReady)
	}
	return e.runtimeSemanticEmbedder.Embed(ctx, texts)
}

func TestRuntimeMemoryProceedsDuringCapabilityRanking(t *testing.T) {
	home := t.TempDir()
	graph, err := capgraph.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Add(capgraph.Node{ID: "skill:release", Kind: "skill", Name: "Release", Triggers: []string{"deployment automation"}, Weight: 1}); err != nil {
		t.Fatal(err)
	}
	e := &waitingCapabilityEmbedder{memoryReady: make(chan struct{})}
	e.task = "deployment automation"
	priorResolver, priorCapture := breadthEmbedderResolver, runtimeMemoryDependenciesCaptured
	t.Cleanup(func() {
		breadthEmbedderResolver, runtimeMemoryDependenciesCaptured = priorResolver, priorCapture
	})
	breadthEmbedderResolver = func(string) (breadth.EmbedderAdapter, bool) { return e, true }
	runtimeMemoryDependenciesCaptured = func() { close(e.memoryReady) }
	t.Setenv("COMPOUND_MEM_ENGINE_BIN", "")
	in := Input{Harness: "codex", Cwd: t.TempDir(), Task: e.task, RepoKind: "product", RepoKindVia: "flag", Mode: "execute"}
	got, err := MaterializeRuntime(in, DefaultPolicy(), home, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if e.waitErr != nil || e.taskCalls != 1 || got.MemoryView == nil || !hasIncluded(got.ContextPack, "capability://skill:release") {
		t.Fatalf("memory and capability results did not overlap: wait=%v calls=%d offers=%v", e.waitErr, e.taskCalls, got.ContextPack.CapabilityOffers)
	}
}
