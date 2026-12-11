package policy

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
)

// The envelope was drawn for local work inside a project tree: builds, tests,
// file edits, local commands. It must never be the thing that sends an app to
// review, releases a version, changes a store price or makes a payment. Those
// are decided by a standing grant written for that capability and destination,
// or they stay held -- whatever path the intent happens to carry, and whether
// the operator is present or away.
//
// The defect these tests pin: while presence was "present", any held intent
// whose target path sat under the scope grant was cleared by the envelope, so
// an app the operator had deliberately left without a submit grant could be
// submitted simply by putting a project path into the intent.

const (
	outsideAppWithGrant    = "asc-app:app-with-grant"
	outsideAppWithoutGrant = "asc-app:app-without-grant"
)

// outsideConfig is the live shape: L3 envelope with its authority, a broad
// path-only scope grant over the projects tree, and per-app grants for ONE app.
// The other app deliberately has no submit, release or price grant.
func outsideConfig(projects string, presence *OperatorPresence) Config {
	cfg := liveShapedProjectsConfig(projects)
	cfg.OperatorPresence = presence
	decisions := filepath.ToSlash(filepath.Join(projects, "decisions", "pricing")) + "/**"
	cfg.StandingGrants = append(cfg.StandingGrants,
		StandingGrant{ID: "grant_submit_app_with_grant", Capability: "app_store.review.submit",
			MutationClass: "external_side_effect", ReversibilityCeiling: "irreversible",
			BlastRadius: "one_app_version", Destination: outsideAppWithGrant},
		StandingGrant{ID: "grant_release_app_with_grant", Capability: "app_store.version.release",
			MutationClass: "external_side_effect", ReversibilityCeiling: "irreversible",
			BlastRadius: "one_app_version", Destination: outsideAppWithGrant},
		StandingGrant{ID: "grant_price_app_with_grant", Capability: "app_store.price.write",
			MutationClass: "external_side_effect", ReversibilityCeiling: "irreversible",
			BlastRadius: "one_app_price", Destination: outsideAppWithGrant, TargetPath: decisions},
	)
	return cfg
}

func outsideIntent(name, capability, class, blast, destination, path string) envelope.ActionIntent {
	return envelope.ActionIntent{
		Header:        envelope.Header{ID: "act_outside_" + name, IDs: envelope.IDs{WorkID: "work_outside"}},
		Actor:         "lane",
		Capability:    capability,
		Action:        name,
		Target:        envelope.ActionTarget{Kind: "asc_app", ID: strings.TrimPrefix(destination, "asc-app:"), Path: path},
		Destination:   destination,
		MutationClass: class,
		Reversibility: "irreversible",
		BlastRadius:   blast,
	}
}

func TestAutonomyEnvelopeLeavesOutsideActionsToGrants(t *testing.T) {
	projects := "/srv/op/Projects"
	appDir := projects + "/products/some-app"
	decision := projects + "/decisions/pricing/some-app/decision.md"
	now := envelopeNow()

	presences := map[string]*OperatorPresence{
		"present": nil,
		"away":    awayWindow(now.Add(-time.Hour), now.Add(24*time.Hour)),
	}
	for presenceName, presence := range presences {
		cfg := outsideConfig(projects, presence)
		for _, tc := range []struct {
			name, capability, class, blast, destination, path string
			wantGrant                                         string // "" = must stay held
		}{
			// Blocked app: held with or without a path, whatever the path.
			{"submit_no_path", "app_store.review.submit", "external_side_effect", "one_app_version", outsideAppWithoutGrant, "", ""},
			{"submit_project_path", "app_store.review.submit", "external_side_effect", "one_app_version", outsideAppWithoutGrant, appDir, ""},
			{"release_project_path", "app_store.version.release", "external_side_effect", "one_app_version", outsideAppWithoutGrant, appDir, ""},
			{"price_decision_path", "app_store.price.write", "external_side_effect", "one_app_price", outsideAppWithoutGrant, decision, ""},
			// A form that leaves the destination out must not slip through either.
			{"submit_no_destination_project_path", "app_store.review.submit", "external_side_effect", "one_app_version", "", appDir, ""},
			// A payment has no grant at all here.
			{"payment_project_path", "spend.experiment.charge", "financial", "one_experiment", "", appDir, ""},
			// Granted app: allowed as today, by its own grant, never by the scope.
			{"granted_submit_no_path", "app_store.review.submit", "external_side_effect", "one_app_version", outsideAppWithGrant, "", "grant_submit_app_with_grant"},
			{"granted_submit_project_path", "app_store.review.submit", "external_side_effect", "one_app_version", outsideAppWithGrant, appDir, "grant_submit_app_with_grant"},
			{"granted_release_project_path", "app_store.version.release", "external_side_effect", "one_app_version", outsideAppWithGrant, appDir, "grant_release_app_with_grant"},
			{"granted_price_decision_path", "app_store.price.write", "external_side_effect", "one_app_price", outsideAppWithGrant, decision, "grant_price_app_with_grant"},
		} {
			t.Run(presenceName+"/"+tc.name, func(t *testing.T) {
				pd := Evaluate(outsideIntent(tc.name, tc.capability, tc.class, tc.blast, tc.destination, tc.path), cfg, now)
				if tc.wantGrant == "" {
					if Allowed(pd) {
						t.Fatalf("outcome=%q grant=%q reasons=%v; an outside action with no matching grant must stay held",
							pd.Outcome, pd.StandingGrantID, pd.Reasons)
					}
					if pd.Outcome != "hold" {
						t.Fatalf("outcome=%q, want hold (the operator can still approve it once)", pd.Outcome)
					}
					return
				}
				if !Allowed(pd) || pd.StandingGrantID != tc.wantGrant {
					t.Fatalf("outcome=%q grant=%q reasons=%v; want allowed by %s",
						pd.Outcome, pd.StandingGrantID, pd.Reasons, tc.wantGrant)
				}
			})
		}
	}
}

// TestAutonomyEnvelopeStillClearsLocalProjectWork: the fix must not turn local
// work into prompts. Builds, tests and local commands inside the projects tree
// clear exactly as before while the operator is present.
func TestAutonomyEnvelopeStillClearsLocalProjectWork(t *testing.T) {
	projects := t.TempDir()
	cfg := outsideConfig(filepath.ToSlash(projects), nil)
	cwd := filepath.Join(projects, "products", "some-app")
	for _, command := range []string{
		"go test ./...",
		"xcodebuild -scheme App build",
		"swift test",
		"python3 -m example_module",
		"git commit -am x",
		"echo hi > out.txt",
	} {
		t.Run(command, func(t *testing.T) {
			got := monitorShell(t, cfg, cwd, command)
			if !Allowed(got.Decision) {
				t.Fatalf("outcome=%q class=%q reasons=%v; local work inside the projects tree must stay allowed",
					got.Decision.Outcome, got.Classification.MutationClass, got.Decision.Reasons)
			}
		})
	}
}

func TestShellASCAppWritesRequireMatchingGrants(t *testing.T) {
	catalogTestHome(t)
	projects := "/srv/op/Projects"
	now := envelopeNow()
	for presenceName, presence := range map[string]*OperatorPresence{
		"present": nil,
		"away":    awayWindow(now.Add(-time.Hour), now.Add(time.Hour)),
	} {
		cfg := outsideConfig(projects, presence)
		for _, tc := range []struct {
			command, cwd, capability, grant string
		}{
			{"asc --profile fixture review submit --app app-without-grant --version-id v1 --build-id b1 --confirm", projects + "/sample", "app_store.review.submit", ""},
			{"asc review submit --app app-with-grant --version-id v1 --build-id b1 --confirm", projects + "/sample", "app_store.review.submit", "grant_submit_app_with_grant"},
			{"asc publish appstore --app app-with-grant --ipa sample.ipa --version 1.0 --submit --confirm", projects + "/sample", "app_store.review.submit", "grant_submit_app_with_grant"},
			{"asc submit create --app app-without-grant", projects + "/sample", "app_store.review.submit", ""},
			{"asc versions release --version-id v1 --confirm", projects + "/sample", "app_store.version.release", ""},
			{"asc pricing schedule create --app app-without-grant --price-point p1", projects + "/decisions/pricing/sample", "app_store.price.write", ""},
			{"asc pricing schedule create --app app-with-grant --price-point p1", projects + "/decisions/pricing/sample", "app_store.price.write", "grant_price_app_with_grant"},
			{"asc pricing schedule create --app app-with-grant --price-point p1 --end-date 2032-01-01 --return-price-point p2 --confirm", projects + "/decisions/pricing/sample", "app_store.price.write", "grant_price_app_with_grant"},
			{"asc pricing schedule create --app app-with-grant --price-point p1", projects + "/sample", "app_store.price.write", ""},
		} {
			t.Run(presenceName+"/"+tc.command+"/"+tc.cwd, func(t *testing.T) {
				got := monitorShell(t, cfg, tc.cwd, tc.command)
				if got.Intent.Capability != tc.capability || Allowed(got.Decision) != (tc.grant != "") || got.Decision.StandingGrantID != tc.grant {
					t.Fatalf("capability=%q outcome=%q grant=%q reasons=%v; want capability=%q grant=%q",
						got.Intent.Capability, got.Decision.Outcome, got.Decision.StandingGrantID, got.Decision.Reasons, tc.capability, tc.grant)
				}
			})
		}
	}
}

func TestShellASCAppWritesNeedAnExplicitAppEvenWithABroadGrant(t *testing.T) {
	catalogTestHome(t)
	cfg := outsideConfig("/srv/op/Projects", nil)
	cfg.StandingGrants = append(cfg.StandingGrants, StandingGrant{
		ID: "grant_all_apps_fixture", Capability: "app_store.review.submit",
		MutationClass: "external_side_effect", ReversibilityCeiling: "irreversible", BlastRadius: "one_app_version",
	})
	for _, command := range []string{
		"asc review submit --version-id v1 --build-id b1 --confirm",
		"asc review submit --app \"$APP\" --version-id v1 --build-id b1 --confirm",
		"asc review submit --app app-with-grant --build-id b1 --confirm extra --app other",
		"asc review submissions-update --submitted=1 --id s1 --confirm",
	} {
		got := monitorShell(t, cfg, "/srv/op/Projects/sample", command)
		if got.Intent.Capability != "app_store.review.submit" || got.Intent.Destination != "" || Allowed(got.Decision) {
			t.Errorf("%q => capability=%q destination=%q outcome=%q", command, got.Intent.Capability, got.Intent.Destination, got.Decision.Outcome)
		}
	}
}

func TestStoreReleaseGrantsNameTheApp(t *testing.T) {
	catalogTestHome(t)
	cfg := outsideConfig("/srv/op/Projects", nil)
	cfg.StandingGrants = append(cfg.StandingGrants, StandingGrant{
		ID: "fixture", Capability: "app_store.review.submit", MutationClass: "external_side_effect",
		BlastRadius: "one_app_version", ReversibilityCeiling: "irreversible",
	})
	for _, command := range []string{
		"asc review submit --app app-without-grant --confirm",
		"asc --report-file report.xml review submit --app app-with-grant --dry-run",
		"asc review submit --app app-without-grant --confirm > result.json",
		"asc review submit --app $APP --confirm",
	} {
		if got := monitorShell(t, cfg, "/srv/op/Projects/sample", command); Allowed(got.Decision) {
			t.Errorf("store release authorized without an app-specific grant: %+v", got.Decision)
		}
	}
}

func TestShellASCPriceRequiresLiteralAppAndNoReportFile(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	cfg := outsideConfig(projects, nil)
	for _, command := range []string{
		"asc pricing schedule create --app=@env:APP_ID --free",
		"asc --report-file report.xml pricing schedule create --app app-with-grant --free",
	} {
		got := monitorShell(t, cfg, projects+"/decisions/pricing/sample", command)
		if got.Intent.Capability != "app_store.price.write" || got.Intent.Destination != "" || Allowed(got.Decision) {
			t.Errorf("%q: destination %q, capability %q, outcome %q", command, got.Intent.Destination, got.Intent.Capability, got.Decision.Outcome)
		}
	}
}

func TestShellASCReviewSubmitPreviewDoesNotNeedASubmitGrant(t *testing.T) {
	catalogTestHome(t)
	cfg := outsideConfig("/srv/op/Projects", nil)
	preview := monitorShell(t, cfg, "/srv/op/Projects/sample", "asc review submit --app app-without-grant --build-id b1 --version-id v1 --dry-run")
	if preview.Intent.Capability != "app_store.read" || !Allowed(preview.Decision) {
		t.Fatalf("read-only preview was not allowed: %+v", preview)
	}
	actual := monitorShell(t, cfg, "/srv/op/Projects/sample", "asc --report-file --dry-run review submit --app app-without-grant --build-id b1 --version-id v1 --confirm")
	if actual.Intent.Capability != "app_store.review.submit" || Allowed(actual.Decision) {
		t.Fatalf("a flag value turned a submit into a preview: %+v", actual)
	}
}

// TestExactSelfRepairGrantsUnchangedByOutsideRule: the exact command-hash
// grants (a run-attempt sweep and launchd kickstarts) allow their exact command
// and nothing else, in both presence states. They are security-class shell
// grants and the outside rule must not touch them.
func TestExactSelfRepairGrantsUnchangedByOutsideRule(t *testing.T) {
	projects := "/srv/op/Projects"
	now := envelopeNow()
	exact := []string{
		"/opt/tool/bin/compound run-attempt sweep --threshold 24h",
		"/bin/launchctl kickstart gui/501/example.agent.one",
		"/bin/launchctl kickstart gui/501/example.agent.two",
	}
	changed := []string{
		"/opt/tool/bin/compound run-attempt sweep --threshold 1h",
		"/bin/launchctl kickstart -k gui/501/example.agent.one",
		"/bin/launchctl kickstart gui/501/example.agent.other",
	}
	intentFor := func(command string) envelope.ActionIntent {
		cl := ClassifyToolAction(ToolActionRequest{Tool: "Bash", Arguments: map[string]any{"command": command}})
		return envelope.ActionIntent{
			Header: envelope.Header{ID: "act_repair", IDs: envelope.IDs{WorkID: "work_repair"}},
			Actor:  "scheduler:repair", Capability: actionCapability(cl), Action: "shell_command",
			Target:        envelope.ActionTarget{Kind: "command", Path: cl.Destination},
			Destination:   cl.Destination,
			MutationClass: cl.MutationClass, Reversibility: cl.Reversibility, BlastRadius: cl.BlastRadius,
		}
	}
	for presenceName, presence := range map[string]*OperatorPresence{
		"present": nil,
		"away":    awayWindow(now.Add(-time.Hour), now.Add(24*time.Hour)),
	} {
		cfg := outsideConfig(projects, presence)
		for i, command := range exact {
			ai := intentFor(command)
			cfg.StandingGrants = append(cfg.StandingGrants, StandingGrant{
				ID: "grant_repair_" + string(rune('a'+i)), Capability: ai.Capability, MutationClass: ai.MutationClass,
				ReversibilityCeiling: "irreversible", BlastRadius: ai.BlastRadius, TargetPath: ai.Target.Path,
			})
		}
		for _, command := range exact {
			if pd := Evaluate(intentFor(command), cfg, now); !Allowed(pd) {
				t.Fatalf("%s: exact repair %q outcome=%q reasons=%v; want allowed by its exact grant",
					presenceName, command, pd.Outcome, pd.Reasons)
			}
		}
		for _, command := range changed {
			if pd := Evaluate(intentFor(command), cfg, now); Allowed(pd) {
				t.Fatalf("%s: changed repair %q outcome=%q grant=%q; only the exact command is granted",
					presenceName, command, pd.Outcome, pd.StandingGrantID)
			}
		}
	}
}
