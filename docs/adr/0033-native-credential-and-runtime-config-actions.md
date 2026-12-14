# ADR-0033: Native credential and runtime-config actions re-read authority and finish recovery locally

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/act/backup_credential_stage*.go`, `internal/act/credential_password_align*.go`, `internal/act/credential_verify*.go`, `internal/act/runtime_config_*.go`, `internal/act/source_marker_retirement*.go`, ADR-0008, ADR-0031

## Context

Five actions in `internal/act` (backup credential stage, credential password align, credential verify, runtime config install with its capture qualification, and source marker retirement) run a fixed program on another host under one exact operator approval. They share one shape, and their code repeated the same reasons as comments in each file. ADR-0008 removes comments from code, so this record keeps those reasons once.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Only package tests can replace a transport or a seam

From `internal/act/backup_credential_stage.go:61-62`, `internal/act/credential_password_align.go:60-61`, `internal/act/credential_verify.go:57-58`, `internal/act/runtime_config_install.go:60-61`, `internal/act/source_marker_retirement.go:60-61` (the same text in each):

> Transport injection is package-private and only tests replace it. Neither a
> request nor a CLI flag can choose a program, transport, callback or validator.

From `internal/act/credential_password_align.go:74`:

> Package-private scan seam; no request or CLI can select it.

From `internal/act/credential_password_align_native_test.go:22-24`:

> This explicit fixture door is test-only. No production request, CLI option or
> transport can select it. It launches the exact embedded programs through the
> same native owner admission callback, with real Linux PG17/libpq and Docker.

From `internal/act/credential_password_align_native_test.go:125-126`:

> Test-only process death after writing COMMIT but before consuming an
> acknowledgement. No production program/CLI/request has a crash knob.

From `internal/act/credential_password_align_native_test.go:135-137`:

> This fault transport exists only in the test binary. It kills the real native
> helper and its actual psql process tree, bypassing Python finally/close and
> their explicit ROLLBACK. No production program, request or CLI gains a knob.

### Plan records authority and opens nothing

From `internal/act/backup_credential_stage.go:124-125`, `internal/act/credential_password_align.go:132-133`, `internal/act/credential_verify.go:143-144`, `internal/act/runtime_config_install.go:132-133`, `internal/act/source_marker_retirement.go:126-127` (the same text in each):

> Plan records a real non-allowing native action/decision and creates only the
> existing exact approval plan. It never inspects credentials or opens SSH.

From `internal/act/backup_credential_stage_transport.go:53`:

> No content is opened here. Planning only inspects exact custody metadata.

From `internal/act/source_marker_retirement_acceptance.go:14-15`:

> installationAcceptance consumes real native accepted proof. No environment,
> capture or credential body is opened; referenced artifacts are typed metadata.

### Execute re-reads approval under native admission, in a fixed lock order

From `internal/act/backup_credential_stage.go:270-271`, `internal/act/credential_password_align.go:289-290`, `internal/act/credential_verify.go:282-283`, `internal/act/runtime_config_install.go:278-279`, `internal/act/source_marker_retirement.go:296-297` (the same text in each):

> Execute takes only an immutable native plan reference, never an allowing
> decision supplied by the caller. Full current approval authority is re-read.

From `internal/act/backup_credential_stage.go:307-309`, `internal/act/credential_password_align.go:324-326`, `internal/act/credential_verify.go:307-309`, `internal/act/runtime_config_install.go:315-317`, `internal/act/source_marker_retirement.go:333-335` (the same text in each):

> Approval consumption and deterministic attempt mint share native admission.
> The work owner then reserves its own lifecycle blocker under the same lock;
> a fresh compare check deliberately fails if anything changed in between.

From `internal/act/backup_credential_stage.go:391-393`, `internal/act/credential_password_align.go:421-423`, `internal/act/credential_verify.go:379-381`, `internal/act/runtime_config_install.go:400-402`, `internal/act/source_marker_retirement.go:417-419` (the same text in each):

> Exact-approval planning already published this metadata-only ActionIntent;
> the native reauthorization API deliberately refuses published actions.
> Read the work owner's validated reservation under native admission instead.

From `internal/act/backup_credential_stage.go:406-407`, `internal/act/credential_password_align.go:436-437`, `internal/act/credential_verify.go:394-395`, `internal/act/runtime_config_install.go:415-416`, `internal/act/source_marker_retirement.go:432-433` (the same text in each):

> Lock order is native autonomy, work/attempt admission, exact OS
> Start. Release after its immediate durable disposition, never Wait.

From `internal/act/backup_credential_stage.go:412`, `internal/act/runtime_config_install.go:421`, `internal/act/source_marker_retirement.go:438` (the same text in each):

> attempted OS start is conservative until native evidence proves no effect

From `internal/act/credential_password_align_fence.go:207-208`:

> Never take the current attempt's lock from inside CommitLaunch's
> callback. The guard separately rechecks its immutable fence bytes.

From `internal/act/credential_password_align_transport.go:124-125`, `internal/act/credential_verify_transport.go:345-346` (the same text in each):

> The owner admits this exact start callback while holding native admission.
> Reap immediately after successful Start, including later evidence failure.

From `internal/act/credential_verify_transport.go:37`, `internal/act/runtime_config_install_transport.go:40` (the same text in each):

> The owner holds native admission while invoking the exact fixed OS start.

### An OS start that may have happened is kept and cleaned up

From `internal/act/backup_credential_stage.go:426-427`, `internal/act/credential_password_align.go:449-450`, `internal/act/credential_verify.go:407-408`, `internal/act/runtime_config_install.go:441-442`, `internal/act/source_marker_retirement.go:452-453` (the same text in each):

> Start may have succeeded before native committed-evidence persistence
> failed. The transport preserves that child so cleanup is unconditional.

From `internal/act/backup_credential_stage.go:479-480`, `internal/act/credential_password_align.go:495-496`, `internal/act/runtime_config_install.go:488-489`, `internal/act/source_marker_retirement.go:496-497` (the same text in each):

> Persistence failure leaves the reservation and nonterminal attempt intact.
> Recovery planning can finish this exact local outcome before a new launch.

From `internal/act/credential_verify.go:441-442`:

> Never run the failed work deadline through this writer. The outer context
> retains the original ten-second cleanup reserve.

### Recovery finishes local proof only

From `internal/act/backup_credential_stage_recovery.go:19-20`:

> BackupCredentialRecoveryOrigin names actual immutable native proof. It never
> supplies a replacement decision, observation or credential projection.

From `internal/act/backup_credential_stage_recovery.go:82-83`, `internal/act/runtime_config_install_recovery.go:82-83`, `internal/act/source_marker_retirement_recovery.go:101-102` (the same text in each):

> PlanRecovery first repairs only interrupted local native finalization. Remote
> recovery still requires a fresh exact approval on a separate claimed Work.

From `internal/act/backup_credential_stage_recovery.go:145-146`, `internal/act/runtime_config_install_recovery.go:145-146`, `internal/act/source_marker_retirement_recovery.go:164-165` (the same text in each):

> The immutable plan carries the actor. Loading through an arbitrary actor
> is forbidden, so recover that public metadata before exact plan validation.

From `internal/act/backup_credential_stage_recovery.go:201-205`, `internal/act/runtime_config_install_recovery.go:201-205`, `internal/act/source_marker_retirement_recovery.go:220-224` (the same text in each):

> The sole production function is native owner finalization. Package tests can
> inject its persistence failure; neither request nor CLI selects an alternative.
> This descriptor-held lock is coordination, never outcome evidence. Its file
> stays in place so a second inode cannot admit a concurrent owner. A crash
> releases the lock; all outcome authority remains in the native receipt chain.

From `internal/act/backup_credential_stage_recovery.go:227-228`, `internal/act/credential_password_align_recovery.go:51-52`, `internal/act/runtime_config_install_recovery.go:227-228`, `internal/act/source_marker_retirement_recovery.go:246-247` (the same text in each):

> Exact retry resumes local proof publication only. It never re-enters transport
> or reuses the already consumed approval for another external operation.

From `internal/act/credential_password_align_fence.go:250-252`:

> Recovery operations share one derived Work. Their immutable predecessor chain
> is minted under native admission; neither wall clocks nor invented Work
> RunAttempt forward links determine which recovery came last.

From `internal/act/credential_password_align_recovery.go:66-68`:

> A completed proof may have cleared its own reservation immediately
> before a crash. Finish only local original-reservation reconciliation;
> never re-enter transport or reuse the consumed grant.

From `internal/act/runtime_config_install_recovery.go:19-20`:

> RuntimeConfigRecoveryOrigin names actual immutable native proof. It never
> supplies a replacement decision, observation or credential projection.

From `internal/act/source_marker_retirement_recovery.go:30-31`:

> SourceMarkerRecoveryOrigin names actual immutable native proof. It never
> supplies a replacement decision, observation or credential projection.

### Historical records are read as they are

From `internal/act/credential_password_align_authority.go:75-77`:

> The existing verifier predates RequiredAttemptCompletion's forward-link
> invariant. Its immutable reverse proof binds this exact Work, Action,
> Receipt and Transition above; never invent a later forward-link repair.

From `internal/act/source_marker_retirement.go:180-182`:

> Historical recovery plans omitted only the transport pin. Validate a copy of
> that exact legacy shape; the immutable bytes and intent remain unchanged and
> are authenticated by loadPlan. Fresh execution still requires a current pin.

From `internal/act/source_marker_retirement_recovery.go:19-20`:

> Only this exact historical request can be reconciled with current transport
> code. New retirement requests always pin the current program.

### Launch fences and their discovery

From `internal/act/credential_password_align_fence.go:18-20`:

> This immutable native launch-intent event is not an outcome. It is published
> under admission before OS start and must be read back by the launch guard.
> Its scoped prefix avoids enumerating unrelated or historical RunAttempts.

From `internal/act/credential_password_align_fence.go:172-173`:

> Enumeration returns the complete ID set without decoding unrelated
> history. Each ID is still freshly read and validated below.

From `internal/act/credential_password_align_fence.go:190-192`:

> Only discovery is optimized. A cursor is never authority for a fence
> or attempt: every known ID is read and validated below on every check.
> Union even non-resumed pages; a stale cursor may re-serve a superset.

From `internal/act/credential_password_align_recovery_test.go:170`:

> A malformed own fence must be rejected before OS start.

From `internal/act/credential_password_align_scan_test.go:110`:

> Losing an ID from discovery must not hide a damaged known attempt.

From `internal/act/credential_password_align_scan_test.go:125`:

> A newly appended malformed fence must also be found after a warm scan.

### What may cross the remote boundary

From `internal/act/credential_password_align_fence.go:62-63`:

> The target installer receives only safe native-derived acceptances. It never
> opens the remote private SCRAM pre/postimages.

From `internal/act/credential_password_align_transport.go:108-109`, `internal/act/credential_verify_transport.go:329-330` (the same text in each):

> Only a finite singleton marker can become failed-only metadata. Raw remote
> diagnostics never become an error message, observation, or artifact.

From `internal/act/credential_verify_observation.go:16-17`:

> Only this closed observation may cross the remote boundary or enter artifacts.
> Passwords, DSNs, password lengths/hashes and native diagnostics have no field.

From `internal/act/credential_verify_observation.go:108-109`:

> False, null and zero are meaningful protocol facts; absence is not evidence
> of those facts. Require the full closed shape before validating values.

From `internal/act/credential_verify_transport.go:72-73`:

> Only canonical lowercase literal DNS names are admitted. OpenSSH's patterns,
> hashes, negation, host lists, ports and markers are outside this grammar.

From `internal/act/credential_verify_transport.go:111-112`:

> Parse the complete supported public-key wire format, including unrelated
> literal rows. A valid type prefix alone is not a valid host key.

From `internal/act/credential_verify_transport.go:207`:

> SSH alone owns private-key bytes. Only the public known-hosts file is read.

From `internal/act/credential_verify_transport.go:246`:

> Darwin and Linux expose the same exact ctime with different field names.

From `internal/act/credential_verify_transport.go:261`:

> No ambient config, proxy, agent, remote command or credential argv.

From `internal/act/credential_verify_transport_test.go:43`:

> A failed process cannot offer even an otherwise valid-looking observation.

From `internal/act/runtime_config_install_transport.go:219-220`:

> An expected regular path may be replaced after lstat. Open nonblocking and
> validate the actual descriptor before reading so FIFOs cannot hold admission.

From `internal/act/source_marker_retirement_transport.go:30`:

> Reuse only the bounded SSH custody reader, never backup admission/effects.

### Runtime config capture custody and qualification

From `internal/act/runtime_config_capture_qualification.go:24-25`:

> Inputs are references and nonsecret profile metadata. The private capture is
> read only by the closed owner; its bytes and selected values are never stored.

From `internal/act/runtime_config_capture_qualification.go:98-99`:

> Evaluate every read path under the existing generic floors. The typed door
> never removes a forbidden path or overrides a security-floor decision.

From `internal/act/runtime_config_capture_qualification.go:121-122`:

> Check floors before reading protected input. The final action below binds
> the computed projection digest as well as every caller-supplied hash.

From `internal/act/runtime_config_capture_qualification.go:181-183`:

> QualifyCapture performs only local qualification. Native exact approval is
> consumed before acceptance artifacts are written; no supplied booleans can
> stand in for the owner's source and custody checks.

From `internal/act/runtime_config_capture_qualification.go:244-245`:

> Recheck after admission too; failures retain consumed authority and never
> close a qualification Work successfully.

From `internal/act/runtime_config_capture_qualification_test.go:70`:

> Do not round-trip nanoseconds through float64.

From `internal/act/runtime_config_capture_validation.go:92-93`:

> The source protocol has five explicit roles; nullable ownership is meaningful.
> Container names come from the protocol prefix, never from observed labels.

From `internal/act/runtime_config_capture_validation.go:151-153`:

> Source receiver canonicalization is sorted compact JSON, without HTML
> escaping. Its closed metadata protocol is ASCII; refuse other strings rather
> than silently invent a different hash. json.Number preserves nanoseconds.

From `internal/act/runtime_config_capture_validation.go:189-190`:

> RawMessage fields carry source stat objects, not JSON arrays. Their closed
> field contract is checked by runtimeSourceStat after this presence check.

From `internal/act/runtime_config_capture_validation.go:338-339`:

> These exact pins were already authorized in the original native action.
> The new approval qualifies their retained output; it never executes code.

From `internal/act/runtime_config_install_custody.go:27-30`:

> RuntimeConfigCaptureQualification is a metadata artifact produced by a real
> source qualification action. Its completed Work/Receipt/Transition must bind
> this exact artifact and the original capture Action/Policy. It cannot create
> source acceptance by presenting an unrelated successful Receipt.

From `internal/act/runtime_config_install_custody.go:207-209`:

> These are frozen metadata bodies only; never store the private capture as
> an artifact. The parent qualification verifies receiver semantics once;
> this owner rechecks every metadata binding and the exact private bytes.

From `internal/act/runtime_config_install_custody.go:239-240`:

> Source metadata used integral nanoseconds; the request retains decimal
> strings to avoid float conversion. Normalize without a float round-trip.

From `internal/act/runtime_config_install_custody.go:267`:

> The frozen artifact has exactly the profile fields except self-reference.

From `internal/act/runtime_config_install_custody.go:296-297`:

> runtimeConfigReadCapture opens every parent descriptor without following a
> symlink. The same anchored chain is re-opened and compared after bounded read.

From `internal/act/runtime_config_install_custody.go:424-425`:

> RuntimeConfigCaptureQualificationDigest excludes the two backreferences to
> the action/decision that attest this manifest, avoiding circular digests.

### How the native tests are built

From `internal/act/backup_credential_stage_test.go:209-214`:

> runSyntheticProgramSuite runs a synthetic Python suite under the inherited
> TMPDIR and again under a TMPDIR whose group is not the caller's egid. BSD
> filesystems (macOS) always give a new entry its parent directory's group,
> so a verifier TMPDIR under root:wheel /private/tmp made every fixture file
> gid 0; Linux does the same under a setgid directory. Owner fences in the
> synthetic suites must hold on both hosts, not only where TMPDIR is egid's.

From `internal/act/backup_credential_stage_test.go:232-234`:

> foreignGroupTempDir returns a private setgid directory owned by a group
> other than the caller's egid, so entries created inside inherit that group
> on BSD and Linux alike.

From `internal/act/backup_credential_stage_test.go:383-384`:

> The swap is complete before the real opened-descriptor seam is called.
> No writer exists; removing O_NONBLOCK deterministically hangs the child.

From `internal/act/credential_password_align_native_test.go:275-276`:

> Select the target before its first genuine capture qualification. The
> unchanged owner freezes it; no caller-written replacement is admitted.

From `internal/act/credential_password_align_native_test.go:378-379`:

> Consume the same real repair/qualification proof through the actual native
> four-file installer, with the source capture fixture owned by this test.

From `internal/act/credential_password_align_scan_test.go:30-31`:

> A separate owner mirrors the two CLI processes. A cold history read costs
> 45s of the real owner's unchanged 80s work budget; incremental reads are fast.

From `internal/act/credential_password_align_scan_test.go:100-101`:

> Deliberately bypass the writer in a disposable fixture: malformed attempts
> cannot be created through its normal API. A cached discovery must reread it.

From `internal/act/credential_password_align_scan_test.go:143-144`:

> Wiring is load-bearing: a separate reader in Start repeats the cold history
> scan even when the installer's earlier checks use an incremental reader.

From `internal/act/credential_verify_test.go:500-501`:

> Temp-home compatibility marker only; this is an intentional corruption
> falsifier. It never touches the operator's native authority.

From `internal/act/credential_verify_test.go:766-767`:

> Block only the forthcoming native committed disposition in synthetic
> storage. No real subprocess, SSH, credential or configuration is used.

From `internal/act/runtime_config_capture_qualification_test.go:77-82`:

> captureFixtureRoot returns a fresh private folder for the capture fixture. Never the package folder: a run
> cut short by a gate's time budget skips cleanup, and leftovers in the source tree tripped the public
> redaction scan (find_c82f5a5feb63). The test temp root is used when every folder above it passes the
> capture custody rule (runtimeConfigReadCapture: owned by root or this user, no group or other write).
> Linux /tmp (1777) fails that rule while macOS per-user temp roots pass it, so on such a host the fixture
> moves to a private folder under the user cache folder, removed at cleanup.

From `internal/act/runtime_config_capture_qualification_test.go:211`:

> These identities have the native sampler's complete closed shape.

From `internal/act/runtime_config_capture_qualification_test.go:403-404`:

> This is the persisted state after metadata publication and Advance, before
> Close completes. Only the real producer may complete its terminal proof.

From `internal/act/runtime_config_capture_qualification_test.go:507-508`:

> The Linux verifier's temp root sits under /tmp (1777). A shared, world-writable TMPDIR recreates that on
> any host: the fixture must still qualify, and the custody rule itself must still refuse that folder.

From `internal/act/source_marker_retirement_test.go:241-242`:

> These fixtures build the pre-repair immutable protocol through native stores.
> They never change production validation, edit ledger bytes or launch a process.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these actions updates the section it changes; a change to the shared shape updates it for all five. No excuse comments were found in this slice, so no issues were filed with this record.
