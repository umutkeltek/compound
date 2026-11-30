package harness

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type hnlawKill struct{ at string }

func hnlawMaybeKill(fault *string, at string) {
	if *fault == "kill:"+at {
		*fault = "fired:" + *fault
		panic(hnlawKill{at: at})
	}
}

func hnlawInstallPermissionFaults(t *testing.T, fault *string, clock *time.Time) {
	t.Helper()
	previousSync := permissionApplySyncBoundary
	previousAfterWrite := applyPermissionsAfterTargetWrite
	previousManifest := writeHarnessArtifactManifestForApply
	previousNow := permissionApplyNow
	previousBegin := beginPermissionRootedFileCAS
	t.Cleanup(func() {
		permissionApplySyncBoundary = previousSync
		applyPermissionsAfterTargetWrite = previousAfterWrite
		writeHarnessArtifactManifestForApply = previousManifest
		permissionApplyNow = previousNow
		beginPermissionRootedFileCAS = previousBegin
	})
	permissionApplySyncBoundary = func(stage, path string) error {
		hnlawMaybeKill(fault, "sync:"+stage)
		if *fault == "sync:"+stage || *fault == "abort+sync:"+stage {
			*fault = "fired:" + *fault
			return hnlawErrInjected
		}
		return nil
	}
	applyPermissionsAfterTargetWrite = func() error {
		hnlawMaybeKill(fault, "after_target_write")
		if *fault == "after_target_write" {
			return hnlawErrInjected
		}
		return nil
	}
	writeHarnessArtifactManifestForApply = func(homePath string, artifacts []HarnessArtifact) error {
		hnlawMaybeKill(fault, "manifest_write")
		if *fault == "manifest_write" || *fault == "abort+manifest_write" {
			return hnlawErrInjected
		}
		return previousManifest(homePath, artifacts)
	}
	permissionApplyNow = func() time.Time {
		*clock = clock.Add(time.Second)
		return *clock
	}
	beginPermissionRootedFileCAS = func(root *os.Root, canonicalName, recoveryName string, expectedData []byte, expectedInfo os.FileInfo, replacementData []byte, replacementInfo os.FileInfo) (permissionRootedCAS, error) {
		hnlawMaybeKill(fault, "begin_cas")
		if *fault != "ambiguous_cas" || expectedInfo == nil {
			return previousBegin(root, canonicalName, recoveryName, expectedData, expectedInfo, replacementData, replacementInfo)
		}
		preimage, err := root.ReadFile(canonicalName)
		if err != nil {
			return nil, err
		}
		postimage, err := root.ReadFile(recoveryName)
		if err != nil {
			return nil, err
		}
		if err := root.WriteFile(canonicalName, postimage, 0o644); err != nil {
			return nil, err
		}
		if err := root.WriteFile(recoveryName, preimage, 0o644); err != nil {
			return nil, err
		}
		return ambiguousPermissionRootedCAS{}, hnlawErrInjected
	}
}

func hnlawFiresOnNoChangeApply(cut string) bool {
	switch strings.TrimPrefix(strings.TrimPrefix(cut, "kill:"), "abort+") {
	case "sync:pending_write", "reserve", "finalize", "sync:pending_remove":
		return true
	}
	return false
}

func hnlawApplyUntilKilled(run func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			kill, ok := r.(hnlawKill)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("process killed at %s", kill.at)
		}
	}()
	return run()
}

func TestLaw_PermissionApply_CrashCutRecoversToBeforeOrIntended(t *testing.T) {
	c := hnlawStart(t)
	faults := []string{
		"sync:pending_write", "reserve", "abort+reserve", "sync:target_publish", "abort+sync:target_publish",
		"after_target_write", "manifest_write", "abort+manifest_write", "sync:manifest_write", "finalize",
		"sync:pending_remove", "ambiguous_cas",
		"kill:sync:pending_write", "kill:begin_cas", "kill:sync:target_publish", "kill:after_target_write",
		"kill:manifest_write", "kill:sync:manifest_write", "kill:sync:pending_remove",
	}
	var fault string
	clock := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	hnlawInstallPermissionFaults(t, &fault, &clock)
	var ledger *hnlawLedger
	previousReserved := permissionApplyNoOpWasReserved
	permissionApplyNoOpWasReserved = func(_ string, outcome PermissionApplyOutcome) (bool, error) {
		state := ledger.state[hnlawOutcomeKey(outcome)]
		return state == "reserved" || state == "finalized", nil
	}
	t.Cleanup(func() { permissionApplyNoOpWasReserved = previousReserved })
	extended := os.Getenv("COMPOUND_LAW_N") != ""
	for iter := 0; iter < c.iterations(len(faults)); iter++ {
		cut := faults[iter%len(faults)]
		homePath := t.TempDir()
		targetDir := t.TempDir()
		targetPath := filepath.Join(targetDir, "settings.json")
		preExisted := c.rng.IntN(4) != 0 || cut == "ambiguous_cas" || cut == "kill:begin_cas"
		if preExisted {
			hnlawPermissionFixtureTarget(c, targetPath)
		}
		writePermissionFixture(t, homePath, targetPath, permissionFixture(c.subset([]string{"Read", "Edit", "Grep", "Bash(git status:*)"})))
		fault = ""
		first, err := RenderPermissions(homePath, "claude_code")
		if err != nil {
			c.fatalf("iter %d first render: %v", iter, err)
		}
		before := append([]byte(nil), first.Preimage...)
		intended := append([]byte(nil), first.Content...)
		ledger = &hnlawLedger{state: map[string]string{}, finalized: map[string]PermissionApplyOutcome{}}
		var history []string
		attempt := func(step string) error {
			approved, action, decision := governedPermissionApproval(t, homePath, "claude_code")
			armed := fault
			err := hnlawApplyUntilKilled(func() error {
				_, err := ApplyPermissions(homePath, approved, action, decision, allowPermissionApply, ledger.reserve(armed), ledger.abort(armed), ledger.finalize(armed))
				return err
			})
			history = append(history, fmt.Sprintf("%s fault=%s err=%v", step, armed, err))
			fault = ""
			return err
		}
		check := func(where string) {
			body, readErr := os.ReadFile(targetPath)
			present := readErr == nil
			isBefore := present == preExisted && (!present || bytes.Equal(body, before))
			isIntended := present && bytes.Equal(body, intended)
			if !isBefore && !isIntended {
				c.fatalf("iter %d %s: target is neither the pre-image nor the intended content\npresent=%v body=%q\nhistory=%v", iter, where, present, body, history)
			}
			if len(ledger.violations) > 0 {
				c.fatalf("iter %d %s: reservation ledger violations %v\nhistory=%v", iter, where, ledger.violations, history)
			}
			_, pending, probeErr := ProbePermissionApplyRecovery(homePath, "claude_code")
			if probeErr != nil {
				c.fatalf("iter %d %s: probe: %v", iter, where, probeErr)
			}
			if pending {
				return
			}
			if isIntended && !isBefore && !ledger.receiptedTargetChange(intended) {
				c.fatalf("iter %d %s: target holds the intended content with no pending recovery record and no finalized target change\nledger=%v\nhistory=%v", iter, where, ledger.state, history)
			}
			if open := ledger.open(); len(open) > 0 {
				c.fatalf("iter %d %s: reservation %v left open with no pending recovery record\nhistory=%v", iter, where, open, history)
			}
			names := hnlawDirNames(t, targetDir)
			want := []string{}
			if present {
				want = []string{"settings.json"}
			}
			if !reflect.DeepEqual(names, want) {
				c.fatalf("iter %d %s: target directory holds %v with no pending recovery record, want %v\nhistory=%v", iter, where, names, want, history)
			}
		}
		if hnlawFiresOnNoChangeApply(cut) && c.coin() {
			if err := attempt("pre-applied"); err != nil {
				c.fatalf("iter %d: fault-free first apply failed: %v", iter, err)
			}
			check("after pre-applied")
		}
		extra := 0
		if extended {
			extra = c.rng.IntN(3)
		}
		for n := 1 + extra; n > 0; n-- {
			fault = faults[c.rng.IntN(len(faults))]
			if n == 1 {
				fault = cut
			}
			if fault == "ambiguous_cas" && !preExisted {
				fault = "after_target_write"
			}
			_ = attempt("faulty")
			check("after faulty attempt")
		}
		err = attempt("clean-1")
		check("after clean-1")
		if err != nil {
			if !strings.Contains(err.Error(), "approved render no longer matches") {
				c.fatalf("iter %d: first clean attempt failed with %v, want success or a stale-approval refusal\nhistory=%v", iter, err, history)
			}
			if err := attempt("clean-2"); err != nil {
				c.fatalf("iter %d: second clean attempt failed: %v\nhistory=%v", iter, err, history)
			}
			check("after clean-2")
		}
		body, readErr := os.ReadFile(targetPath)
		if readErr != nil || !bytes.Equal(body, intended) {
			c.fatalf("iter %d: converged target = %q err=%v, want intended content\nhistory=%v", iter, body, readErr, history)
		}
		if _, pending, _ := ProbePermissionApplyRecovery(homePath, "claude_code"); pending {
			c.fatalf("iter %d: pending recovery record survives a successful apply\nhistory=%v", iter, history)
		}
		if got, wrong := ledger.changedFinalized(intended); got != 1 || len(wrong) > 0 {
			c.fatalf("iter %d: %d changing outcomes finalized (want exactly 1), finalized with foreign content %v; ledger=%v\nhistory=%v", iter, got, wrong, ledger.state, history)
		}
		latest, ok, err := latestHarnessArtifact(homePath, "claude_code", targetPath)
		if err != nil || !ok || latest.ContentSHA256 != first.Artifact.ContentSHA256 {
			c.fatalf("iter %d: manifest latest artifact = %+v ok=%v err=%v, want content %s\nhistory=%v", iter, latest, ok, err, first.Artifact.ContentSHA256, history)
		}
		report, err := PermissionDrift(homePath, "claude_code")
		if err != nil || report.Drifted {
			c.fatalf("iter %d: drift after convergence = %+v err=%v\nhistory=%v", iter, report, err, history)
		}
	}
}
