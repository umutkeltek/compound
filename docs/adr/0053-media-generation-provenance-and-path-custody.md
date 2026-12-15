# ADR-0053: A generated asset takes its provenance from the enrolled config and is ingested only under the output root Compound holds

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/media_generate.go`, `internal/product/media_generate_test.go`, `internal/product/media_generate_containment_test.go`, ADR-0008, ADR-0044

## Context

An enrolled local generator turns a prompt into an image or video that a content draft can carry. The code and tests carried, as comments, the reasons for the provenance rule, path custody, the threat model, enrollment and output bounds. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Media generation lives in this package, with two rules

From `internal/product/media_generate.go:17-46`:

> media_generate.go is the pluggable generator seam: the door that turns a prompt
> into an asset a ContentDraft can carry.
>
> It lives in internal/product rather than a package of its own because what it
> produces is a ContentDraftMedia, which this package already owns. localmodel is
> LLM routing, adapter is read-only foreign normalization, and actuator routes work
> to executions — none of them owns asset generation. If a second consumer appears,
> extract it then.
>
> The seam has one integrity rule that everything downstream depends on: an
> asset's PROVENANCE comes from the enrolled config, never from the generator's own
> output. A generator that could name its own adapter or model could attribute its
> work to another, and every later comparison ("which model actually wins?") would
> be measuring a claim the generator made about itself.
>
> The seam's second rule is PATH CUSTODY. Compound owns a per-run output root,
> opens a descriptor for it BEFORE the generator runs, and only ever ingests a
> file resolved beneath that descriptor. The generator answers with a path
> RELATIVE to the root; an absolute answer, a path whose final component is a
> symlink, a path that traverses a symlink out of the root at ANY component, a
> hard link, and a root whose path was swapped mid-run are each refused.
>
> Honesty about what custody buys, because a reader must not over-trust it: an
> enrolled generator is a trusted local executable running as the user. It can
> read any host file it has permission to read and COPY the bytes into its own
> permitted output directory, and custody will correctly ingest that copy.
> Nothing here is a sandbox, and no path rule can make it one. What custody
> prevents is confused-path INGESTION: the generator naming, linking, or
> swapping its way to a file outside the root Compound handed it, so Compound
> stores and republishes bytes the operator never asked it to render.

### Provenance comes from the enrolled config, never from the generator

From `internal/product/media_generate.go:62-65`:

> MediaGeneratorConfig is one enrolled generator, read from
> $COMPOUND_HOME/actuator/generators/<name>.json. It mirrors the exec transport
> config deliberately: same shape, same safety rule, one more declared field pair
> (kind + model) because an asset carries provenance a text post does not.

From `internal/product/media_generate.go:91-92`:

> generatorAnswer is the generator's control-channel reply. Note what is NOT read
> from it: adapter, model, and kind. Those are the enrolled config's to declare.

From `internal/product/media_generate.go:164`:

> Provenance from the ENROLLED CONFIG, never from the generator's answer.

From `internal/product/media_generate_test.go:72-74`:

> TestGenerateMediaProducesAttachableProvenancedAsset is the falsifier for the
> whole seam: an enrolled generator turns a prompt into an asset that the draft
> door can accept, carrying the provenance needed to reproduce it.

From `internal/product/media_generate_test.go:104-105`:

> The generator must actually receive the request, including params, so a
> seed is reproducible rather than decorative.

From `internal/product/media_generate_test.go:118-119`:

> The produced value must be accepted by the draft door unchanged — the seam
> is only real if its output is attachable.

From `internal/product/media_generate_test.go:135-142`:

> TestGeneratorCannotForgeItsOwnIdentity is the integrity falsifier and the reason
> provenance is trustworthy at all.
>
> The adapter name and the model come from the ENROLLED CONFIG — the registry key
> the operator invoked — never from the generator's own stdout. A generator that
> could name itself could attribute its output to a different adapter or model,
> and every downstream comparison ("which model wins?") would be measuring a claim
> the generator made about itself.

From `internal/product/media_generate_test.go:273-274`:

> TestGenerateMediaRequiresPrompt pins that provenance cannot be empty at the
> source: an asset with no prompt cannot be reproduced or compared later.

### Path custody is enforced against the root descriptor

From `internal/product/media_generate.go:81-82`:

> generatorOutputRootPerm keeps a render-in-progress unreadable by other local
> users. The root is Compound's, not the generator's, and it is removed per run.

From `internal/product/media_generate.go:115-117`:

> Compound owns the output root. A generator that could name any readable path
> could have Compound custody a private key or credential file — this is not
> hypothetical, it was live in 8059782a and confirmed by probe.

From `internal/product/media_generate.go:130-134`:

> Hold a descriptor for the root from BEFORE the generator runs until
> custody completes. Every asset open below resolves beneath THIS
> descriptor, so the generator cannot redirect custody by renaming the
> root away and planting a decoy at its path, or by symlinking the path
> elsewhere: the traversal never re-resolves the root's path.

From `internal/product/media_generate.go:214-239`:

> readGeneratorAsset parses the control-channel answer and loads the asset the
> generator wrote. Every failure here is loud: a generator that produced nothing
> usable must not become an empty asset that later publishes as a blank image.
>
> Custody is enforced against the root DESCRIPTOR, never against a path string.
> The answer must name the asset RELATIVE to the root handed out in the request,
> and every component of it is resolved beneath the descriptor Compound opened
> before the generator ran. That is what closes MEDIA-P0-001: lexical
> containment plus O_NOFOLLOW on the final component let
> <root>/escape/secret.txt through whenever "escape" was itself a symlink to an
> outside directory, because the intermediate link was followed by the kernel
> and the final component was an innocent regular file. os.Root refuses any
> symlink — intermediate or final — that would leave the root, keeps following
> the ones that stay inside it, and pins the root's identity across renames of
> its path.
>
> The final file is stat'ed AND read through the same descriptor that passed
> containment, and its name must still resolve to the same inode after the
> read, so the asset cannot be swapped between the check and the read.
>
> Threat model, restated where it is enforced: an enrolled generator is a
> trusted local executable running as the user. It can copy any file it can
> read into the output root and custody will ingest the copy — this is path
> custody, NOT a sandbox. What is refused here is the confused-path channel:
> naming an outside path (absolute answers, ..), reaching one through a link at
> any component, aliasing one by hard link, or swapping the root's path.

From `internal/product/media_generate.go:253-256`:

> The contract is a RELATIVE path under the output root. Absolute paths are
> refused outright: an absolute answer is a claim about the host filesystem,
> not about the directory Compound owns for this run, and accepting one
> reopens every lexical-containment question this function exists to close.

From `internal/product/media_generate.go:263-266`:

> Containment, enforced by the traversal itself: resolving beneath the root
> descriptor refuses a symlink at ANY component that leaves the root, so
> "escape/secret.txt" with "escape" linked outside fails here even though
> "secret.txt" is a real regular file.

From `internal/product/media_generate.go:290-296`:

> Exclusive custody of the name is exclusive custody of the bytes: a link
> count above one means this inode has at least one other name somewhere
> Compound does not control — the classic case is a generator hard-linking
> a host file into the root instead of rendering one. (This closes the
> alias channel only. It cannot detect a generator that COPIES a readable
> host file into a fresh one; see the threat model above — that line is
> trust in the enrolled executable, not path custody.)

From `internal/product/media_generate.go:327-331`:

> fileLinkCount reports how many directory names reference the opened file's
> inode. A count above one means another name — one Compound does not control,
> typically outside the output root — refers to the same bytes. The second
> return is false on platforms whose stat cannot answer; callers treat that as
> a refusal, because custody that cannot be verified is not custody.

From `internal/product/media_generate_containment_test.go:13-14`:

> pathRunner answers with whatever path the test wants, ignoring the output root
> it was handed. It stands in for a compromised or buggy generator.

From `internal/product/media_generate_containment_test.go:29-40`:

> TestGeneratorCannotIngestFileOutsideOutputRoot is the red-first falsifier for a
> file-disclosure hole shipped in 8059782a and confirmed by live probe: a generator
> returned a path to a file it never created, and Compound ingested those bytes into
> the artifact store and attached them to a draft.
>
> An enrolled generator is operator-installed, but it is still a separate program
> that may be third-party, compromised, or simply wrong. It must not be able to name
> ~/.ssh/id_ed25519, a credential file, or any other readable host file and have
> Compound custody it.
>
> The boundary: Compound owns a private per-run output root, the generator writes
> inside it, and nothing outside it is accepted.

From `internal/product/media_generate_containment_test.go:66-67`:

> TestGeneratorOutputRootIsPrivateAndCleanedUp pins that the root Compound hands out
> is its own, is not world-readable, and does not accumulate on disk across runs.

From `internal/product/media_generate_containment_test.go:107-110`:

> TestGeneratorCannotEscapeOutputRootBySymlink keeps the FINAL-component case
> refused, unchanged from when O_NOFOLLOW handled it: the asset name itself is a
> symlink pointing OUT of the root. The rooted Lstat check refuses it before any
> open happens, so this must never regress while the traversal changes shape.

From `internal/product/media_generate_containment_test.go:182-189`:

> TestGeneratorCannotEscapeOutputRootByIntermediateSymlink is the MEDIA-P0-001
> falsifier. Containment was checked lexically (filepath.Rel) plus O_NOFOLLOW on
> the FINAL component only — and O_NOFOLLOW does not travel. A generator that
> creates an INTERMEDIATE directory entry under the root pointing at an outside
> directory, then returns a path through it, hands Compound a path that is
> lexically inside the root and ends in a real regular file. Both checks pass,
> the kernel follows the intermediate link, and Compound custodies the outside
> file. Confirmed independently by the external release auditor.

From `internal/product/media_generate_containment_test.go:194`:

> A real directory OUTSIDE the output root with a real regular file in it.

From `internal/product/media_generate_containment_test.go:222-229`:

> TestGeneratorCannotIngestHardlinkedOutsideFile closes the alias channel: a
> hard link inside the root IS the outside file's inode — a regular file by
> every stat, with a second name somewhere Compound does not control. Custody
> must require the asset to be exclusively named inside the root.
>
> (This cannot and does not stop a generator from COPYING a readable host
> file's bytes into a fresh file it writes — that is the trusted-executable
> line, not a path rule. This test pins the link-count refusal only.)

From `internal/product/media_generate_containment_test.go:259-262`:

> TestGeneratorCustodySurvivesOutputRootSwap pins identity retention: custody
> must resolve the asset beneath the root descriptor Compound opened, so a
> generator that renames the real root away and plants a decoy root (same path,
> same asset name, different bytes) mid-run cannot redirect what gets ingested.

From `internal/product/media_generate_containment_test.go:284-285`:

> Swap the root: the real render moves away, a decoy root with the
> same asset name appears at the original path.

From `internal/product/media_generate_containment_test.go:312-318`:

> TestGeneratorAbsolutePathAnswerIsRefused pins the control-channel contract on
> its own: the answer must be RELATIVE. Even a perfectly legitimate asset the
> generator really wrote inside the root is refused when named by absolute path —
> an absolute answer is a claim about the host filesystem, and custody never
> re-opens the lexical-containment question the old contract depended on.
> (Pre-fix, the absolute form was the ONLY accepted form — that contract is what
> let the MEDIA-P0-001 intermediate-symlink path through.)

From `internal/product/media_generate_containment_test.go:344-347`:

> TestGeneratorNestedSubdirectoryAssetWorks guards against over-tightening: a
> real renderer often writes into subdirectories it creates under the root
> (render-chunks, intermediates, versioned output folders). A legitimately
> nested asset with a clean relative answer must still be ingested.

From `internal/product/media_generate_test.go:33-34`:

> Write inside the output root Compound created for this run and answer with
> a path RELATIVE to it — the control-channel contract.

### A generator is enrolled by absolute path and run without a shell

From `internal/product/media_generate.go:56-59`:

> generatorAllowedBareNames is empty on purpose: a media generator must be enrolled
> by clean absolute path. Unlike a transport (where "claude" or "codex" is a
> meaningful bare name resolved on PATH), a generator is operator-specific tooling,
> and resolving it through PATH would make which program ran depend on environment.

From `internal/product/media_generate.go:98-101`:

> GenerateContentDraftMedia runs an enrolled generator and returns an asset ready
> to attach to a draft. The returned value is a ContentDraftMediaInput precisely so
> the draft door validates it on the way in — this function has no privileged path
> into a draft.

From `internal/product/media_generate.go:172-173`:

> LoadMediaGeneratorConfig reads and validates one enrolled generator. Everything
> that can be checked before a GPU spends minutes rendering is checked here.

From `internal/product/media_generate.go:202-204`:

> One owner for "may this enrolled config invoke this program?" — shared with
> the act exec transport rather than copied, because a security rule with two
> copies is a rule that drifts.

From `internal/product/media_generate.go:339-342`:

> ExecMediaGeneratorRunner runs the enrolled program directly, handing it the
> request on stdin and reading its bounded control-channel answer from stdout. It
> never uses a shell: the argv is executed as-is, already validated by the shared
> enrolled-executable rule.

From `internal/product/media_generate.go:348-353`:

> The generator's own environment is inherited deliberately: a local renderer
> legitimately needs CUDA/model-path variables the operator has configured.
> Separate buffers, not one shared builder: os/exec writes stdout and stderr
> from different goroutines, so a single unsynchronized strings.Builder is a
> data race AND lets a chatty generator's stderr logs corrupt the JSON contract
> on stdout.

From `internal/product/media_generate_test.go:170-171`:

> TestGenerateMediaRefusesUnenrolledGenerator keeps the registry closed: a
> generator is a deliberately enrolled program, not any name a caller invents.

From `internal/product/media_generate_test.go:183-186`:

> TestGenerateMediaRefusesShellInterpreterGenerator proves the enrolled-executable
> rule is SHARED with the act transport seam rather than reimplemented. A config
> that could name bash or python would turn an enrolled generator into arbitrary
> command execution.

From `internal/product/media_generate_test.go:256-258`:

> TestGenerateMediaRefusesUnknownKind keeps the generator registry aligned with the
> draft media allowlist: a config declaring a kind the draft door would reject must
> fail at enrollment-read time, not after a GPU has spent minutes rendering.

### Output is bounded and an unusable answer fails loudly

From `internal/product/media_generate.go:48-49`:

> MaxGeneratedAssetBytes bounds what one generator may hand back. An unbounded read
> is how a single bad render exhausts memory on the machine that runs every lane.

From `internal/product/media_generate.go:52-53`:

> maxGeneratorStdout bounds the generator's control-channel output. The asset
> itself travels as a file path, so this only needs to hold a small JSON object.

From `internal/product/media_generate.go:369`:

> boundedWriter caps what a generator can push through the control channel.

From `internal/product/media_generate.go:382`:

> Report the full length: a generator must not see a short write and retry.

From `internal/product/media_generate_test.go:205-207`:

> TestGenerateMediaRefusesUnusableGeneratorOutput pins that a generator which
> produces nothing usable fails loudly rather than minting an empty asset. An
> empty asset would attach to a post and publish a blank image.

From `internal/product/media_generate_test.go:230-232`:

> TestGenerateMediaRefusesOversizedAsset bounds what a generator can hand back.
> An unbounded read is how one bad render exhausts memory on the machine that runs
> every other lane.

### How the media tests are built

From `internal/product/media_generate.go:85-86`:

> MediaGeneratorRunner executes an enrolled generator. It is an interface so every
> rule in this file is provable without a GPU, a network, or model weights.

From `internal/product/media_generate_containment_test.go:137-139`:

> TestGeneratedMediaCarriesItsParameters pins the reproducibility claim. The seed
> and other params were sent to the generator but never persisted, so an asset could
> not actually be reproduced from its own record — the claim outran the data.

From `internal/product/media_generate_test.go:14-16`:

> stubRunner stands in for a real generator process. The runner seam exists so
> every rule below is provable without a GPU, a network, or a checkout of somebody
> else's model weights.

From `internal/product/media_generate_test.go:23`:

> asset, when non-empty, is written to a file the stdout JSON points at.

## Consequences

The code carries no comment that points here; this record points at the code. A change to provenance, path custody, enrollment or the bounds updates the section it changes. No excuse comments were found in this part of the slice.
