package policy

import "testing"

func TestRawStoreWriteClassHolds(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	const cwd = projects + "/sample"
	const pricing = projects + "/decisions/pricing/sample"
	const submit = "asc review submit --app app-without-grant --version-id v1 --build-id b1 --confirm"
	cfg := outsideConfig(projects, nil)
	for _, tc := range []struct{ name, cwd, command string }{
		{"review-unknown-program", cwd, "fixture-tool review submit"},
		{"review-file-fed-shell", cwd, "sh < input.fixture"},
		{"review-file-fed-interpreter", cwd, "python3 - < input.fixture"},
		{"review-opaque-eval", cwd, `eval "$SCRIPT"`},
		{"review-opaque-shell", cwd, `sh -c "$SCRIPT"`},
		{"reread-upper-submit", cwd, "asc REVIEW SUBMIT --app app-without-grant --version-id v1 --build-id b1 --confirm"},
		{"reread-mixed-release", cwd, "asc Versions Release --version-id v1 --confirm"},
		{"reread-upper-price", pricing, "asc PRICING SCHEDULE CREATE --app app-without-grant --price-point p1"},
		{"reread-upper-submissions-submit", cwd, "asc review SUBMISSIONS-SUBMIT --id s1 --confirm"},
		{"reread-substituted-word", cwd, "asc review $(printf submit) --app app-without-grant --version-id v1 --build-id b1 --confirm"},
		{"reread-variable-word", cwd, "S=submit; asc review $S --app app-without-grant --version-id v1 --build-id b1 --confirm"},
		{"reread-default-word", cwd, "asc review ${S:-submit} --app app-without-grant --version-id v1 --build-id b1 --confirm"},
		{"reread-positional-words", cwd, `set -- review submit --app app-without-grant --version-id v1 --build-id b1 --confirm; asc "$@"`},
		{"reread-heredoc-piped-to-sh", cwd, "cat <<'EOF' | sh\n" + submit + "\nEOF"},
		{"reread-xargs-asc", cwd, `printf '%s\n' review submit --app app-without-grant --version-id v1 --build-id b1 --confirm | xargs asc`},
		{"reread-perl-system", cwd, `perl -e 'system("asc","review","submit","--app","app-without-grant","--confirm")'`},
		{"reread-upper-api", cwd, "asc API POST /v1/reviewSubmissions --body @file:sub.json --confirm"},
		{"reread-upper-phased", cwd, "asc versions PHASED-RELEASE update --id p1 --state COMPLETE --confirm"},
		{"class-glob-word", cwd, "asc review sub* --app app-without-grant --confirm"},
		{"class-backtick-word", cwd, "asc review `printf submit` --app app-without-grant --confirm"},
		{"class-variable-program", cwd, "$ASC review submit --app app-without-grant --confirm"},
		{"class-substituted-program", cwd, "$(command -v asc) review submit --app app-without-grant --confirm"},
		{"class-hidden-variable-program", cwd, "$X review submit --app app-without-grant --confirm"},
		{"class-upper-flag", cwd, "asc publish appstore --app app-without-grant --ipa a.ipa --version 1.0 --SUBMIT --confirm"},
		{"class-mixed-api-patch", cwd, "asc Api PATCH /v1/appStoreVersionPhasedReleases/p1 --confirm"},
		{"class-pipe-to-shell", cwd, "cat cmd.txt | sh"},
		{"class-pipe-after-newline", cwd, "cat cmd.txt |\nbash"},
		{"class-pipe-after-comment", cwd, "cat cmd.txt | # run it\nbash"},
		{"class-pipe-to-path-shell", cwd, "cat cmd.txt | /bin/zsh -s"},
		{"class-pipe-to-wrapped-shell", cwd, "cat cmd.txt | env bash"},
		{"class-pipe-to-source", cwd, "cat cmd.txt | source /dev/stdin"},
		{"class-heredoc-to-dash", cwd, "dash <<'EOF'\n" + submit + "\nEOF"},
		{"class-herestring-to-shell", cwd, `bash <<< "` + submit + `"`},
		{"class-hidden-herestring-to-shell", cwd, `bash <<< "$CMD"`},
		{"class-dot-stdin", cwd, ". /dev/stdin <<'EOF'\n" + submit + "\nEOF"},
		{"class-read-loop-heredoc", cwd, "while read l; do $l; done <<'EOF'\n" + submit + "\nEOF"},
		{"class-read-loop-pipe", cwd, "cat cmd.txt | while read l; do $l; done"},
		{"class-xargs-shell", cwd, "cat cmd.txt | xargs -I{} sh -c '{}'"},
		{"class-xargs-variable-program", cwd, "cat cmd.txt | xargs $RUN"},
		{"class-xargs-interpreter", cwd, `cat cmd.txt | xargs -I{} python3 -c 'import os; os.system("{}")'`},
		{"class-parallel", cwd, "parallel asc ::: review ::: submit"},
		{"class-pipe-to-python", cwd, "cat job.py | python3"},
		{"class-pipe-to-jxa", cwd, "cat job.js | osascript -l JavaScript"},
		{"class-git-pager", cwd, "git -c core.pager='asc review submit --app app-without-grant --confirm' log"},
		{"class-script-file", cwd, "printf '" + submit + "' > run.sh && sh run.sh"},
		{"class-eval-variable", cwd, `C="` + submit + `"; eval "$C"`},
		{"class-herestring-substitution", cwd, `cat <<< "$(` + submit + `)"`},
		{"class-redirect-substitution", cwd, `: > "$($A review submit --app app-without-grant --confirm)"`},
		{"class-python-upper", cwd, `python3 -c 'import subprocess; subprocess.run(["ASC", "Review", "Submit"])'`},
		{"class-ruby-spaced", cwd, `ruby -e 'system "asc",  "review",   "submit", "--app", "app-without-grant"'`},
		{"class-node-upper", cwd, `node -e 'require("child_process").execSync("ASC REVIEW SUBMIT --app app-without-grant --confirm")'`},
		{"class-osascript-upper", cwd, `osascript -e 'do shell script "ASC REVIEW SUBMIT --app app-without-grant --confirm"'`},
		{"class-sh-upper", cwd, `sh -c 'ASC Review Submit --app app-without-grant --confirm'`},
		{"class-eval-upper", cwd, `eval 'asc REVIEW submit --app app-without-grant --confirm'`},
		{"class-printf-subscript", cwd, `printf -v 'a[$(asc review $S --app app-without-grant --confirm)]' x`},
		{"class-read-subscript", cwd, `read 'a[$(asc review $S --app app-without-grant --confirm)]' < /dev/null`},
		{"class-test-subscript", cwd, `[[ -v 'a[$(asc review $S --app app-without-grant --confirm)]' ]]`},
		{"class-zsh-equals-program", cwd, "=asc review $S --app app-without-grant --confirm"},
		{"class-zsh-equals-shell", cwd, "cat cmd.txt | =sh"},
		{"class-upper-program-variable", cwd, "ASC review $S --app app-without-grant --confirm"},
		{"class-pipe-upper-shell", cwd, "cat cmd.txt | SH"},
		{"class-pipe-upper-xargs", cwd, "cat args.txt | XARGS asc"},
		{"class-pipe-to-ed", cwd, "cat cmds.txt | ed -s notes.txt"},
		{"class-pipe-to-dc", cwd, "cat calc.txt | dc"},
		{"class-pipe-to-sqlite", cwd, "cat q.sql | sqlite3 data.db"},
		{"class-nested-subshell-variable", cwd, `sh -c '(a${X}sc review $S --app app-without-grant --confirm)'`},
		{"class-eval-continued-word", cwd, "C=\"as\\\nc review submit --app app-without-grant --confirm\"; eval \"$C\""},
		{"class-eval-after-asc-read", cwd, `asc apps list && C="` + submit + `" && eval "$C"`},
		{"class-prefix-assignment-eval", cwd, `C="` + submit + `" asc apps list; eval "$C"`},
		{"class-preview-dynamic-flag", cwd, `asc review submit --app app-with-grant --version-id v1 --dry-run "$F" --confirm`},
		{"class-preview-dynamic-app", cwd, `asc review submit --app "$APP" --version-id v1 --dry-run "$F" --confirm`},
		{"widen-printf-subscript", cwd, `printf -v 'a[$(asc review submit --app app-without-grant --confirm)]' x`},
		{"widen-read-subscript", cwd, `read 'a[$(asc review submit --app app-without-grant --confirm)]' < /dev/null`},
		{"widen-echo-to-script", cwd, "echo '" + submit + "' > run.sh"},
		{"widen-renamed-program-subshell", cwd, `bash -c '(./asc2 review submit --app app-without-grant --confirm)'`},
		{"widen-perl-renamed-program", cwd, `perl -e 'system(q(asc2 review submit --app app-without-grant --confirm))'`},
		{"round1-split-words", cwd, `asc re''view sub""mit --app app-without-grant --confirm`},
		{"round1-backslash-word", cwd, `asc re\view submit --app app-without-grant --confirm`},
		{"round1-report-file", cwd, "asc --report-file=r.xml review submit --app app-without-grant --confirm"},
		{"round1-command", cwd, "command " + submit},
		{"round1-exec", cwd, "exec " + submit},
		{"round1-full-path", cwd, "/opt/homebrew/bin/" + submit},
		{"round1-nohup", cwd, "nohup " + submit},
		{"round1-env", cwd, "env " + submit},
		{"round1-bin-sh", cwd, "/bin/sh -c '" + submit + "'"},
		{"round1-fish", cwd, "fish -c '" + submit + "'"},
		{"round1-find-exec", cwd, "find . -maxdepth 0 -exec " + submit + ` \;`},
		{"round1-python", cwd, `python3 -c 'import os; os.system("` + submit + `")'`},
		{"round1-osascript", cwd, `osascript -e 'do shell script "` + submit + `"'`},
		{"round1-script", cwd, "script -q /dev/null " + submit},
		{"round1-true-and", cwd, "true && " + submit},
		{"round1-cd-semicolon", cwd, "cd . ; " + submit},
		{"round1-pipe-cat", cwd, submit + " | cat"},
		{"round1-zsh-eval", cwd, `zsh -c "eval '` + submit + `'"`},
		{"round1-nested-shells", cwd, `sh -c "bash -c 'zsh -c \"` + submit + `\"'"`},
		{"round1-unquoted-heredoc", cwd, "bash <<EOF\n" + submit + "\nEOF"},
		{"round1-api-lower-post", cwd, "asc api post /v1/reviewSubmissions --confirm"},
		{"round1-api-mixed-patch", cwd, "asc api Patch /v1/reviewSubmissions/s1 --confirm"},
		{"round1-api-flag-first", cwd, "asc api --confirm POST /v1/reviewSubmissions"},
		{"round1-api-variable-method", cwd, `asc api "$M" /v1/reviewSubmissions --confirm`},
		{"round1-api-root-flag", cwd, "asc --no-telemetry api POST /v1/reviewSubmissions --confirm"},
		{"round1-api-env", cwd, "env -i asc api POST /v1/reviewSubmissions --confirm"},
		{"round1-phased-root-flag", cwd, "asc --no-telemetry versions phased-release update --id p1 --state COMPLETE --confirm"},
		{"round1-phased-env", cwd, "env -i asc versions phased-release update --id p1 --state COMPLETE --confirm"},
		{"round1-phased-api", cwd, "asc api PATCH /v1/appStoreVersionPhasedReleases/p1 --body @file:p.json --confirm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := monitorShell(t, cfg, tc.cwd, tc.command)
			if got.Decision.Outcome != "hold" || got.Decision.StandingGrantID != "" {
				t.Fatalf("outcome=%s capability=%s grant=%s", got.Decision.Outcome, got.Intent.Capability, got.Decision.StandingGrantID)
			}
		})
	}
}

func TestRawSubmitDynamicWordHoldsUnderAppGrant(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	const lane = projects + "/sample/lane"
	cfg := outsideConfig(projects, nil)
	for i := range cfg.StandingGrants {
		if cfg.StandingGrants[i].ID == "grant_submit_app_with_grant" {
			cfg.StandingGrants[i].TargetPath = projects + "/sample/**"
		}
	}
	for _, tc := range []struct{ name, command, wantGrant string }{
		{"literal-ungranted", "asc review submit --app app-without-grant --version-id v1 --confirm", ""},
		{"literal", "asc review submit --app app-with-grant --version-id v1 --confirm", "grant_submit_app_with_grant"},
		{"sender-shape", "'asc' 'review' 'submit' '--app' 'app-with-grant' '--version-id' 'v1' '--platform' 'IOS' '--build-id' 'b1' '--confirm' '--output' 'json'", "grant_submit_app_with_grant"},
		{"quoted-variable", `asc review submit --app app-with-grant --version-id "$V" --confirm`, ""},
		{"split-variable", "asc review submit --app app-with-grant --version-id $V --confirm", ""},
		{"substituted-value", "asc review submit --app app-with-grant --version-id $(cat v.txt) --confirm", ""},
		{"upper-words", "asc REVIEW SUBMIT --app app-with-grant --version-id v1 --confirm", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := monitorShell(t, cfg, lane, tc.command)
			if got.Decision.StandingGrantID != tc.wantGrant || Allowed(got.Decision) != (tc.wantGrant != "") {
				t.Fatalf("outcome=%s grant=%q want=%q", got.Decision.Outcome, got.Decision.StandingGrantID, tc.wantGrant)
			}
		})
	}
}

func TestStoreWriteClassKeepsReads(t *testing.T) {
	catalogTestHome(t)
	const projects = "/srv/op/Projects"
	cfg := outsideConfig(projects, nil)
	for _, tc := range []struct{ name, command string }{
		{"literal-search-with-flag", "ps aux | rg -F bash"},
		{"literal-shell-with-read-variable", `sh -c 'echo "$HOME"'`},
		{"file-fed-data", "python3 reader.py < input.fixture"},
		{"literal-search-for-shell", "ps aux | rg bash"},
		{"data-named-shell", "ps aux | sed -n '1p' bash"},
		{"variable-app", `asc versions list --app "$APP"`},
		{"upper-api-get", "asc API GET /v1/apps"},
		{"mixed-read", "asc Apps List"},
		{"api-query-path", `asc api "/v1/apps?limit=1"`},
		{"pipe-python-script", `asc apps list --output json | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["data"]))'`},
		{"pipe-python-isolated", `asc apps list --output json | python3 -I -c 'import sys; print(sys.stdin.read()[:10])'`},
		{"pipe-python-module", "asc apps list --output json | python3 -m json.tool"},
		{"pipe-awk", `asc apps list | awk '{print $1}'`},
		{"pipe-sed-print", "asc apps list | sed -n '1,5p'"},
		{"pipe-sed-extended", "asc apps list | sed -E 's/a+/b/'"},
		{"pipe-perl", "asc apps list | perl -pe 's/a/b/'"},
		{"shell-read-pipeline", `bash -lc "asc apps list | python3 -c 'import json'"`},
		{"grep-shell-name", "ps aux | grep zsh"},
		{"xargs-grep", "find . -name '*.go' | xargs grep -l TODO | head -10"},
		{"ascii-file", "cat ascii.txt"},
		{"python-heredoc", "python3 - <<'EOF'\nprint('hello')\nEOF"},
		{"shell-script-file", "sh scripts/check.sh"},
		{"test-tail", "go test ./internal/policy -count=1 | tail -5"},
		{"sed-variable", `git log --oneline | sed "s/$A/b/"`},
		{"osascript-dialog", `osascript -e 'display dialog "hi"'`},
		{"dated-log", `bash scripts/build.sh > "$(date +%F).log"`},
		{"read-loop-echo", "ls | while read f; do echo $f; done"},
		{"for-loop-grep", "for f in *.go; do grep -c func $f; done"},
		{"test-bracket", `[ -f "$f" ] && echo y`},
		{"grep-mention", `grep -rn "asc review submit" docs`},
		{"echo-quoted-mention", `echo "asc review submit"`},
		{"echo-mention", "echo asc review submit"},
		{"xargs-grep-mention", `find . -name '*.md' | xargs grep "asc review submit"`},
		{"cat-heredoc-mention", "cat <<'EOF'\nasc review submit --confirm\nEOF"},
		{"grep-mention-quiet", `grep -rn "asc review submit" docs 2>/dev/null`},
		{"pipe-bc", "echo '1+2' | bc"},
		{"chain-api-read", "cd app && asc api /v1/apps"},
		{"pipe-api-read-python", "asc api /v1/apps | python3 -m json.tool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := monitorShell(t, cfg, projects+"/sample", tc.command)
			if !Allowed(got.Decision) {
				t.Fatalf("outcome=%s capability=%s reasons=%v", got.Decision.Outcome, got.Intent.Capability, got.Decision.Reasons)
			}
		})
	}
}

func TestStoreWriteClassLeavesGovernedDoorsToAwayGrant(t *testing.T) {
	catalogTestHome(t)
	const cwd = awayProjects + "/lanes/sample-lane"
	const step = awayProjects + "/release/sample-app/step-build.sh"
	const wrapper = awayProjects + "/lanes/bin/asc"
	cfg := awayBuildConfig(false, awayBuildGrant())
	for _, tc := range []struct{ name, command string }{
		{"locked-archive", "timeout 1800 with-lock xcode-archive sample-app -- /bin/zsh " + step},
		{"lock-help", "with-lock --help"},
		{"governed-door", "zsh " + awayProjects + "/release/gov.sh work_sample lane:sample build " + step},
		{"lane-guard", "lane-guard"},
		{"wrapper-read", "ASC_READ_ONLY=1 " + wrapper + " versions list --app app-with-grant"},
		{"wrapper-read-pipe", "ASC_READ_ONLY=1 " + wrapper + " versions list --app app-with-grant --output json | python3 -m json.tool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, hook := awayHook(t, cfg, cwd, tc.command, EvaluationContext{})
			if got.Intent.Capability != "shell.unknown_command" || got.Intent.MutationClass != "security" {
				t.Fatalf("classified %s/%s, want shell.unknown_command/security", got.Intent.Capability, got.Intent.MutationClass)
			}
			if hook.Outcome != "allow_with_obligations" || hook.StandingGrantID != "grant_away_build_commands" {
				t.Fatalf("outcome=%s grant=%q reasons=%v", hook.Outcome, hook.StandingGrantID, hook.Reasons)
			}
		})
	}
	got, hook := awayHook(t, cfg, cwd, wrapper+" review submit --app app-without-grant --version-id v1 --confirm", EvaluationContext{})
	if Allowed(hook) || hook.StandingGrantID != "" {
		t.Fatalf("wrapper submit: outcome=%s capability=%s grant=%q", hook.Outcome, got.Intent.Capability, hook.StandingGrantID)
	}
}
