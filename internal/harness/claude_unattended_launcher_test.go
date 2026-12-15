package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/routeevidence"
	"compound/internal/runattempt"
	"compound/internal/work"
)

const governedLauncherHeader = "#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 14\nPROTOCOL\n"

func governedLauncherScript(script string) []byte {
	return []byte(strings.Replace(script, "#!/bin/sh\n", governedLauncherHeader, 1))
}

func writeClaudeLauncherAuthority(t *testing.T, home string) string {
	t.Helper()
	t.Setenv("HOME", home)
	profile := filepath.Join(home, ".claude")
	writePermissionFixture(t, home, filepath.Join(profile, "settings.json"), permissionFixture([]string{"Read"}))
	return profile
}

func TestClaudeAdapterStartsThroughUnattendedLauncherBesideClaude(t *testing.T) {
	directLog := filepath.Join(t.TempDir(), "direct.log")
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	binDir := fakeBinaryPath(t, "claude", directLog, 0)
	launcher := filepath.Join(binDir, routeevidence.ClaudeUnattendedLauncher)
	script := "#!/bin/sh\necho \"$@\" >> " + launcherLog + "\nexit 0\n"
	if err := os.WriteFile(launcher, governedLauncherScript(script), 0o755); err != nil {
		t.Fatalf("write fake launcher: %v", err)
	}
	withPATH(t, binDir)

	home := t.TempDir()
	writeClaudeLauncherAuthority(t, home)
	out, err := NewClaudeAdapter(runattempt.Open(home)).Run(context.Background(), RunInput{
		WorkID:    "work_claude_unattended",
		Workspace: home,
		Prompt:    "hello through the seat launcher",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.RunAttempt.Status != runattempt.StatusSucceeded {
		t.Fatalf("status = %q, want succeeded", out.RunAttempt.Status)
	}
	if out.RunAttempt.Command != launcher {
		t.Fatalf("command = %q, want %q", out.RunAttempt.Command, launcher)
	}
	if _, err := os.Stat(directLog); !os.IsNotExist(err) {
		t.Fatalf("direct claude ran; want only the unattended launcher (stat err %v)", err)
	}
	argv, err := os.ReadFile(launcherLog)
	if err != nil {
		t.Fatalf("read launcher argv: %v", err)
	}
	got := strings.TrimSpace(string(argv))
	for _, want := range []string{"--print", "--permission-mode plan", "--session-id", "hello through the seat launcher"} {
		if !strings.Contains(got, want) {
			t.Fatalf("launcher argv %q missing %q", got, want)
		}
	}
}

func TestClaudeCodeLaunchRefusesNonExecutableLauncher(t *testing.T) {
	binDir := fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0)
	if err := os.WriteFile(filepath.Join(binDir, routeevidence.ClaudeUnattendedLauncher), []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	t.Setenv("PATH", binDir)
	if got, err := routeevidence.ClaudeCodeLaunch("claude"); err == nil {
		t.Fatalf("ClaudeCodeLaunch = %+v, want a refusal", got)
	}
}

func TestClaudeCodeLaunchPinsDirectClaudeBesideLauncher(t *testing.T) {
	claudeDir := fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0)
	launcher := filepath.Join(claudeDir, routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	t.Setenv("PATH", claudeDir)
	launch, err := routeevidence.ClaudeCodeLaunch("claude")
	if err != nil || launch.Command != launcher || launch.Executable != filepath.Join(claudeDir, "claude") {
		t.Fatalf("launch = %+v, want launcher %q pinning %q", launch, launcher, filepath.Join(claudeDir, "claude"))
	}
}

func TestClaudeCodeLaunchRefusesPlainClaudeWithoutLauncher(t *testing.T) {
	binDir := fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0)
	t.Setenv("PATH", binDir)
	if got, err := routeevidence.ClaudeCodeLaunch("claude"); err == nil {
		t.Fatalf("ClaudeCodeLaunch(claude) = %+v, want a refusal without the launcher", got)
	}
	if got, err := routeevidence.ClaudeCodeLaunch("claude-fable"); err != nil || got.Command != "claude-fable" {
		t.Fatalf("ClaudeCodeLaunch(claude-fable) = %+v, %v; want the wrapper kept", got, err)
	}
}

func TestClaudeAdapterRefusesWithoutUnattendedLauncher(t *testing.T) {
	directLog := filepath.Join(t.TempDir(), "direct.log")
	withPATH(t, fakeBinaryPath(t, "claude", directLog, 0))
	home := t.TempDir()
	writeClaudeLauncherAuthority(t, home)
	_, err := NewClaudeAdapter(runattempt.Open(home)).Run(context.Background(), RunInput{
		WorkID:    "work_no_launcher",
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err == nil || !strings.Contains(err.Error(), routeevidence.ClaudeUnattendedLauncher) {
		t.Fatalf("Run error = %v, want a missing launcher refusal", err)
	}
	if _, statErr := os.Stat(directLog); !os.IsNotExist(statErr) {
		t.Fatalf("plain claude ran without the unattended launcher (stat err %v)", statErr)
	}
}

func withGovernedClaudeLauncher(t *testing.T, binDir, home string) {
	t.Helper()
	launcher := filepath.Join(binDir, routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(launcher, governedLauncherScript("#!/bin/sh\nexec \"$CLAUDE_SEAT_EXECUTABLE\" \"$@\"\n"), 0o755); err != nil {
		t.Fatalf("write pass-through launcher: %v", err)
	}
	writeClaudeLauncherAuthority(t, home)
}

func claudeTupleLaneHome(t *testing.T, lane, launcherScript string) (string, string) {
	t.Helper()
	directLog := filepath.Join(t.TempDir(), "direct.log")
	binDir := fakeBinaryPath(t, "claude", directLog, 0)
	launcher := filepath.Join(binDir, routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(launcher, governedLauncherScript(launcherScript), 0o755); err != nil {
		t.Fatalf("write fake launcher: %v", err)
	}
	withPATH(t, binDir)
	home := t.TempDir()
	writeClaudeLauncherAuthority(t, home)
	if err := os.MkdirAll(filepath.Join(home, "registries"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `version: 1
purpose: fixture
capability_classes: [build-implement]
models:
  fixture-claude:
    lane: fixture claude lane
    harness: ` + lane + `
    provider_route: claude
    tier: premium
    packet_ceiling: repo-scoped
    aliases: [claude]
    capabilities:
      build-implement: {level: primary, evidence: fixture}
routing_defaults:
  build-implement: [fixture-claude]
`
	if err := os.WriteFile(filepath.Join(home, "registries", "model-capabilities.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, directLog
}

func claudeTupleLaneRun(t *testing.T, lane string) (string, string, string) {
	t.Helper()
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	home, directLog := claudeTupleLaneHome(t, lane, "#!/bin/sh\necho \"$@\" >> "+launcherLog+"\nexit 0\n")
	adapter, ok := NewAdapterRegistry(runattempt.Open(home)).AdapterByName(lane)
	if !ok {
		t.Fatalf("%s adapter is not enrolled", lane)
	}
	out, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_tuple_" + lane,
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.RunAttempt.Status != runattempt.StatusSucceeded {
		t.Fatalf("status = %q, want succeeded", out.RunAttempt.Status)
	}
	return out.RunAttempt.Command, directLog, launcherLog
}

func TestClaudeCodeTupleLaneStartsThroughUnattendedLauncher(t *testing.T) {
	command, directLog, launcherLog := claudeTupleLaneRun(t, "claude_code")
	if filepath.Base(command) != routeevidence.ClaudeUnattendedLauncher {
		t.Fatalf("command = %q, want the %s launcher", command, routeevidence.ClaudeUnattendedLauncher)
	}
	if _, err := os.Stat(directLog); !os.IsNotExist(err) {
		t.Fatalf("direct claude ran; want only the unattended launcher (stat err %v)", err)
	}
	if _, err := os.Stat(launcherLog); err != nil {
		t.Fatalf("launcher did not run: %v", err)
	}
}

func TestOtherClaudeTupleLaneKeepsItsAlias(t *testing.T) {
	command, directLog, launcherLog := claudeTupleLaneRun(t, "claude_minimax")
	if filepath.Base(command) != "claude" {
		t.Fatalf("command = %q, want the tuple alias claude", command)
	}
	if _, err := os.Stat(launcherLog); !os.IsNotExist(err) {
		t.Fatalf("launcher ran for a non claude_code lane (stat err %v)", err)
	}
	if _, err := os.Stat(directLog); err != nil {
		t.Fatalf("tuple alias did not run: %v", err)
	}
}

func TestClaudeCodeReadinessAcceptsDelegateResolverCommand(t *testing.T) {
	home, _ := claudeTupleLaneHome(t, "claude_code", "#!/bin/sh\nexit 0\n")
	now := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC)
	resolution, err := work.DelegateHarnessResolver(work.DelegateHarnessResolveRequest{HomePath: home, Harness: "claude_code", Now: now})
	if err != nil {
		t.Fatalf("DelegateHarnessResolver: %v", err)
	}
	if filepath.Base(resolution.Command) != routeevidence.ClaudeUnattendedLauncher {
		t.Fatalf("delegate resolver command = %q, want the launcher", resolution.Command)
	}
	problems := ReadOnlyLaunchReadiness(home, RunInput{
		WorkID:                 "work_readiness",
		Harness:                resolution.Harness,
		Workspace:              home,
		Command:                resolution.Command,
		LaneID:                 resolution.LaneID,
		RequestedModelID:       resolution.RequestedModelID,
		RequestedProviderRoute: resolution.RequestedProviderRoute,
		Now:                    now,
	})
	if len(problems) != 0 {
		t.Fatalf("readiness refused the delegate resolver command: %v", problems)
	}
}

func TestClaudeCodeLauncherRunPinsCheckedProfileAndExecutable(t *testing.T) {
	envLog := filepath.Join(t.TempDir(), "env.log")
	t.Setenv("CLAUDE_SEAT_PROFILE", "/tmp/inherited-profile")
	t.Setenv("CLAUDE_SEAT_EXECUTABLE", "/tmp/inherited-claude")
	t.Setenv("CLAUDE_UNATTENDED_GOVERNED", "0")
	home, _ := claudeTupleLaneHome(t, "claude_code", "#!/bin/sh\nprintf 'profile=[%s] exe=[%s] governed=[%s]' \"$CLAUDE_SEAT_PROFILE\" \"$CLAUDE_SEAT_EXECUTABLE\" \"$CLAUDE_UNATTENDED_GOVERNED\" > "+envLog+"\nexit 0\n")
	direct, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewAdapterRegistry(runattempt.Open(home)).AdapterByName("claude_code")
	if _, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_seat_profile",
		Workspace: home,
		Prompt:    "execute the packet",
		Env:       []string{"CLAUDE_SEAT_PROFILE=/tmp/caller-profile", "CLAUDE_SEAT_EXECUTABLE=/tmp/caller-claude"},
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatalf("read env log: %v", err)
	}
	if want := "profile=[" + filepath.Join(home, ".claude") + "] exe=[" + direct + "] governed=[1]"; string(got) != want {
		t.Fatalf("launcher saw %s, want %s", got, want)
	}
}

func TestClaudeCodeLauncherRefusesWithoutPermissionAuthority(t *testing.T) {
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	home, directLog := claudeTupleLaneHome(t, "claude_code", "#!/bin/sh\necho ran > "+launcherLog+"\nexit 0\n")
	if err := os.Remove(PermissionAuthorityPath(home, "claude_code")); err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewAdapterRegistry(runattempt.Open(home)).AdapterByName("claude_code")
	_, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_no_authority",
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err == nil || !strings.Contains(err.Error(), "launcher environment") {
		t.Fatalf("Run error = %v, want a launcher environment refusal", err)
	}
	for _, log := range []string{launcherLog, directLog} {
		if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
			t.Fatalf("%s exists; nothing may start without the profile authority", log)
		}
	}
}

func TestClaudeCodeLauncherRefusesUncheckedSettingsTarget(t *testing.T) {
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	home, directLog := claudeTupleLaneHome(t, "claude_code", "#!/bin/sh\necho ran > "+launcherLog+"\nexit 0\n")
	writePermissionFixture(t, home, filepath.Join(home, "elsewhere", "settings.json"), permissionFixture([]string{"Read"}))
	adapter, _ := NewAdapterRegistry(runattempt.Open(home)).AdapterByName("claude_code")
	_, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_unchecked_target",
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err == nil || !strings.Contains(err.Error(), "not the settings file readiness checks") {
		t.Fatalf("Run error = %v, want an unchecked settings refusal", err)
	}
	for _, log := range []string{launcherLog, directLog} {
		if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
			t.Fatalf("%s exists; nothing may start against an unchecked settings file", log)
		}
	}
}

func TestClaudeLauncherEnvironmentRefusesUnpinnedExecutable(t *testing.T) {
	home := t.TempDir()
	writeClaudeLauncherAuthority(t, home)
	for _, executable := range []string{"", "claude", filepath.Join(home, "missing", "claude"), filepath.Join(home, "bin", "node")} {
		if _, err := ClaudeLauncherEnvironment(home, governedLauncherFile(t), executable); err == nil {
			t.Fatalf("ClaudeLauncherEnvironment(%q) succeeded, want refusal", executable)
		}
	}
}

func TestClaudeLauncherEnvironmentAcceptsCheckedSettingsThroughLink(t *testing.T) {
	compoundHome := t.TempDir()
	profile := writeClaudeLauncherAuthority(t, compoundHome)
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	harnessHome := t.TempDir()
	if err := os.Symlink(profile, filepath.Join(harnessHome, ".claude")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", harnessHome)
	executable := filepath.Join(fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0), "claude")
	launcher := governedLauncherFile(t)
	env, err := ClaudeLauncherEnvironment(compoundHome, launcher, executable)
	if err != nil {
		t.Fatalf("ClaudeLauncherEnvironment: %v", err)
	}
	want, err := filepath.EvalSymlinks(profile)
	if err != nil {
		t.Fatal(err)
	}
	if env["CLAUDE_SEAT_PROFILE"] != want {
		t.Fatalf("CLAUDE_SEAT_PROFILE = %q, want the real folder behind the checked link %q", env["CLAUDE_SEAT_PROFILE"], want)
	}
	if err := os.Remove(filepath.Join(profile, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaudeLauncherEnvironment(compoundHome, launcher, executable); err == nil {
		t.Fatal("a missing settings file behind a different path was accepted")
	}
}

func governedLauncherFile(t *testing.T) string {
	t.Helper()
	launcher := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(launcher, governedLauncherScript("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return launcher
}

func TestClaudeLauncherEnvironmentRefusesLauncherWithoutGovernedProtocol(t *testing.T) {
	home := t.TempDir()
	writeClaudeLauncherAuthority(t, home)
	executable := filepath.Join(fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0), "claude")
	old := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(old, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundSix := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundSix, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 2\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundEight := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundEight, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 3\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundNine := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundNine, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 4\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundTen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundTen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 5\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundEleven := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundEleven, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 6\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundTwelve := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundTwelve, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 7\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundThirteen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundThirteen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 8\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundFourteen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundFourteen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 9\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundFifteen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundFifteen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 10\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundSixteen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundSixteen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 11\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundSeventeen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundSeventeen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 12\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roundEighteen := filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(roundEighteen, []byte("#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 13\nPROTOCOL\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, launcher := range []string{old, roundSix, roundEight, roundNine, roundTen, roundEleven, roundTwelve, roundThirteen, roundFourteen, roundFifteen, roundSixteen, roundSeventeen, roundEighteen, routeevidence.ClaudeUnattendedLauncher, filepath.Join(t.TempDir(), routeevidence.ClaudeUnattendedLauncher)} {
		if _, err := ClaudeLauncherEnvironment(home, launcher, executable); err == nil {
			t.Fatalf("ClaudeLauncherEnvironment accepted launcher %q without governed protocol 14", launcher)
		}
	}
	if _, err := ClaudeLauncherEnvironment(home, governedLauncherFile(t), executable); err != nil {
		t.Fatalf("ClaudeLauncherEnvironment refused a governed launcher: %v", err)
	}
}

func TestClaudeCodeLauncherRefusesLauncherWithoutGovernedProtocol(t *testing.T) {
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	home, directLog := claudeTupleLaneHome(t, "claude_code", "#!/bin/sh\necho ran > "+launcherLog+"\nexit 0\n")
	launcher := filepath.Join(filepath.Dir(directLogClaude(t)), routeevidence.ClaudeUnattendedLauncher)
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\necho ran > "+launcherLog+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewAdapterRegistry(runattempt.Open(home)).AdapterByName("claude_code")
	_, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_old_launcher",
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err == nil || !strings.Contains(err.Error(), "governed protocol 14") {
		t.Fatalf("Run error = %v, want an old launcher refusal", err)
	}
	for _, log := range []string{launcherLog, directLog} {
		if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
			t.Fatalf("%s exists; an old launcher may not start a governed run", log)
		}
	}
}

func directLogClaude(t *testing.T) string {
	t.Helper()
	direct, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	return direct
}

func TestClaudeCodeLauncherStartGuardRefusesProfileLinkSwap(t *testing.T) {
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	home, directLog := claudeTupleLaneHome(t, "claude_code", "#!/bin/sh\necho ran > "+launcherLog+"\nexit 0\n")
	profileA := filepath.Join(t.TempDir(), "profile-a")
	profileB := filepath.Join(t.TempDir(), "profile-b")
	for _, profile := range []string{profileA, profileB} {
		if err := os.MkdirAll(profile, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(profile, "settings.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	harnessHome := t.TempDir()
	link := filepath.Join(harnessHome, ".claude")
	if err := os.Symlink(profileA, link); err != nil {
		t.Fatal(err)
	}
	writePermissionFixture(t, home, filepath.Join(link, "settings.json"), permissionFixture([]string{"Read"}))
	t.Setenv("HOME", harnessHome)
	swapped := false
	adapter, _ := NewAdapterRegistry(runattempt.Open(home)).AdapterByName("claude_code")
	out, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_profile_swap",
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
		StartGuard: func(_ context.Context, start func() error) error {
			if err := os.Remove(link); err != nil {
				return err
			}
			if err := os.Symlink(profileB, link); err != nil {
				return err
			}
			swapped = true
			return start()
		},
	})
	if !swapped {
		t.Fatalf("start guard never ran (err %v)", err)
	}
	if err == nil && out.RunAttempt.Status == runattempt.StatusSucceeded {
		t.Fatal("run succeeded after the profile link moved between preflight and start")
	}
	if err != nil && !strings.Contains(err.Error(), "launcher environment changed before start") {
		t.Fatalf("Run error = %v, want a launcher environment change refusal", err)
	}
	for _, log := range []string{launcherLog, directLog} {
		if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
			t.Fatalf("%s exists; nothing may start after the profile link moved", log)
		}
	}
}
