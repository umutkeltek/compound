package policy

import "testing"

func TestRawStoreWriteHolds(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	const cwd = projects + "/sample"
	const outside = "/srv/elsewhere/lane"
	const submit = "asc review submit --app app-without-grant --version-id v1 --build-id b1 --confirm"
	cfg := outsideConfig(projects, nil)
	for _, tc := range []struct{ name, cwd, command string }{
		{"flag-submit", cwd, "asc --no-telemetry review submit --app app-without-grant --version-id v1 --build-id b1 --confirm"},
		{"flag-release", cwd, "asc --no-telemetry versions release --version-id v1 --confirm"},
		{"flag-price", projects + "/decisions/pricing/sample", "asc --no-telemetry pricing schedule create --app app-without-grant --price-point p1"},
		{"unknown-flag-value", cwd, "asc --fixture-mode example review --future-option example submit --app app-with-grant --confirm"},
		{"empty-env", cwd, "env -i " + submit},
		{"env-path", cwd, "env -i PATH=/opt/homebrew/bin " + submit},
		{"nice", cwd, "nice -5 " + submit},
		{"timeout", cwd, "timeout -s KILL 60 " + submit},
		{"caffeinate", cwd, "caffeinate -i " + submit},
		{"xargs", cwd, "xargs " + submit},
		{"xargs-replace", cwd, "echo app-without-grant | xargs -I{} asc review submit --app {} --version-id v1 --build-id b1 --confirm"},
		{"sh", cwd, "sh -c '" + submit + "'"},
		{"bash", cwd, "bash -lc \"" + submit + "\""},
		{"eval", cwd, "eval '" + submit + "'"},
		{"heredoc", cwd, "zsh <<'EOF'\n" + submit + "\nEOF"},
		{"api-create-review", cwd, "asc api POST /v1/reviewSubmissions --body @file:sub.json --confirm"},
		{"api-submit-review", cwd, "asc api PATCH /v1/reviewSubmissions/s1 --body @file:sub.json --confirm"},
		{"api-release", cwd, "asc api POST /v1/appStoreVersionReleaseRequests --body @file:rel.json --confirm"},
		{"api-price", cwd, "asc api POST /v1/appPriceSchedules --body @file:p.json --confirm"},
		{"api-put", cwd, "asc api PUT /v1/fixture --confirm"},
		{"api-delete", cwd, "asc api DELETE /v1/fixture --confirm"},
		{"api-unknown-method", cwd, "asc api OTHER /v1/fixture --confirm"},
		{"phased-complete", cwd, "asc versions phased-release update --id p1 --state COMPLETE --confirm"},
		{"phased-create", cwd, "asc versions phased-release create --version-id v1 --confirm"},
		{"outside-submit", outside, "asc review submit --app app-with-grant --version-id v1 --build-id b1 --confirm"},
		{"outside-publish", outside, "asc publish appstore --app app-with-grant --ipa sample.ipa --version 1.0 --submit --confirm"},
		{"outside-release-run", outside, "asc release run --app app-with-grant --confirm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := monitorShell(t, cfg, tc.cwd, tc.command)
			if got.Decision.Outcome != "hold" || got.Decision.StandingGrantID != "" {
				t.Fatalf("outcome=%s capability=%s grant=%s", got.Decision.Outcome, got.Intent.Capability, got.Decision.StandingGrantID)
			}
			if tc.cwd != outside && got.Intent.Capability != "app_store.version.release" && !got.Classification.OperatorGated {
				t.Errorf("unresolved write did not reach the operator: %+v", got.Classification)
			}
		})
	}
}

func TestStoreWriteFallbackLeavesReadsAlone(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	cfg := outsideConfig(projects, nil)
	for _, command := range []string{
		"asc api GET /v1/apps --query limit=1", "asc api /v1/apps",
		"asc versions phased-release get --id p1", "cat <<'EOF'\nasc review submit --confirm\nEOF",
	} {
		got := monitorShell(t, cfg, projects+"/sample", command)
		if !Allowed(got.Decision) {
			t.Errorf("%q: %s %v", command, got.Decision.Outcome, got.Decision.Reasons)
		}
	}
}

func TestRawSubmitUnderAppGrantPath(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	const allowedDir = projects + "/sample"
	const app = " --app app-with-grant"
	const submit = "asc review submit"
	cfg := outsideConfig(projects, nil)
	for i := range cfg.StandingGrants {
		if cfg.StandingGrants[i].ID == "grant_submit_app_with_grant" {
			cfg.StandingGrants[i].TargetPath = allowedDir + "/**"
		}
	}
	for _, tc := range []struct {
		cwd, command, wantGrant string
	}{
		{allowedDir + "/lane", submit + app + " --dry-run=0 --confirm", "grant_submit_app_with_grant"},
		{allowedDir + "/lane", submit + " --app app-without-grant" + app + " --dry-run --dry-run=false --confirm", "grant_submit_app_with_grant"},
		{allowedDir + "/lane", "asc publish appstore" + app + " --submit=1", "grant_submit_app_with_grant"},
		{allowedDir + "/lane", "asc publish appstore" + app + " --submit=true", "grant_submit_app_with_grant"},
		{projects + "/sample-other/lane", submit + app + " --confirm", ""},
		{"/srv/elsewhere/lane", submit + app + " --confirm", ""},
		{allowedDir + "/lane", submit + app + " --app app-without-grant --confirm", ""},
		{allowedDir + "/lane", submit + app + " --report-file report.xml --confirm", ""},
		{allowedDir + "/lane", submit + " --app @env:APP --confirm", ""},
		{allowedDir + "/lane", submit + " --app @file:app.txt --confirm", ""},
		{allowedDir + "/lane", submit + " --app '' --confirm", ""},
		{allowedDir + "/lane", submit + app + " -- --confirm", ""},
		{allowedDir + "/lane", "cd /srv/elsewhere && " + submit + app + " --confirm", ""},
		{allowedDir + "/lane", "env -i " + submit + app + " --confirm", ""},
		{allowedDir + "/lane", "asc versions phased-release update --id p1" + app + " --confirm", ""},
	} {
		got := monitorShell(t, cfg, tc.cwd, tc.command)
		if got.Decision.StandingGrantID != tc.wantGrant || Allowed(got.Decision) != (tc.wantGrant != "") {
			t.Errorf("%s in %s: %s, grant %q; want %q", tc.command, tc.cwd, got.Decision.Outcome, got.Decision.StandingGrantID, tc.wantGrant)
		}
	}
}
