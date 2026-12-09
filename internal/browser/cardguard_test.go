package browser

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFakeBrowser(t *testing.T, snapshot string) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake browser is a shell script")
	}
	dir := t.TempDir()
	snapPath := filepath.Join(dir, "snapshot.txt")
	if err := os.WriteFile(snapPath, []byte(snapshot), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + logPath + "'\n" +
		"for a in \"$@\"; do case \"$a\" in\n" +
		"snapshot|eval) cat '" + snapPath + "'; exit 0;;\n" +
		"screenshot|pdf) echo 'Screenshot saved to /tmp/shot.png'; exit 0;;\n" +
		cardFixture("fail) echo 'card <VISA_SPACED> rejected' >&2; exit 7;;\n") +
		"value) echo '123'; echo '{\"data\":{\"value\":\"987\"},\"success\":true}'; echo '90210'; exit 0;;\n" +
		"esac; done\n" +
		"exit 0\n"
	bin := filepath.Join(dir, "fake-browser")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, logPath
}

func runGuardForTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	handled, code := runCardGuardCLI(args, strings.NewReader(""), &out, &errOut)
	if !handled {
		t.Fatalf("guard did not handle %v", args)
	}
	return code, out.String(), errOut.String()
}

func TestCardGuardMasksSnapshotOutput(t *testing.T) {
	bin, _ := writeFakeBrowser(t, filledCheckoutSnapshot)
	code, out, errOut := runGuardForTest(t, "guard", "--real", bin, "--", "--session", "pay", "snapshot")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	assertNoCardValue(t, out)
	if !strings.Contains(out, `textbox "ZIP" [ref=e5]: 90210`) || !strings.Contains(errOut, "card-guard: masked") {
		t.Fatalf("unexpected output:\n%s\nstderr: %s", out, errOut)
	}
}

func TestCardGuardMasksStderrAndKeepsExitCode(t *testing.T) {
	bin, _ := writeFakeBrowser(t, "")
	code, _, errOut := runGuardForTest(t, "guard", "--real", bin, "--", "fail")
	if code != 7 {
		t.Fatalf("exit %d, want 7", code)
	}
	if strings.Contains(errOut, "4242") || !strings.Contains(errOut, "card [CARD-MASKED] rejected") {
		t.Fatalf("stderr not masked: %s", errOut)
	}
}

func TestCardGuardMasksGetValueOfCardField(t *testing.T) {
	bin, logPath := writeFakeBrowser(t, filledCheckoutSnapshot)
	code, out, errOut := runGuardForTest(t, "guard", "--real", bin, "--", "--session", "pay", "get", "value", "@e4")
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, errOut)
	}
	want := "[CARD-MASKED]\n{\"data\":{\"value\":\"[CARD-MASKED]\"},\"success\":true}\n90210\n"
	if out != want {
		t.Fatalf("get value output %q, want %q", out, want)
	}
	calls, _ := os.ReadFile(logPath)
	if !strings.HasPrefix(string(calls), "--session pay snapshot\n") {
		t.Fatalf("get value did not check the page first: %q", calls)
	}
}

func TestCardGuardRefusesScreenshotOfFilledCardForm(t *testing.T) {
	bin, logPath := writeFakeBrowser(t, filledCheckoutSnapshot)
	code, out, errOut := runGuardForTest(t, "guard", "--real", bin, "--", "--session", "pay", "--json", "screenshot", "/tmp/shot.png", "--full")
	if code != cardGuardRefuseCode {
		t.Fatalf("exit %d, want %d; stderr %s", code, cardGuardRefuseCode, errOut)
	}
	if out != "" || !strings.Contains(errOut, "refused") || strings.Contains(errOut, "4242") {
		t.Fatalf("unexpected refusal output %q / %q", out, errOut)
	}
	calls, _ := os.ReadFile(logPath)
	if strings.TrimSpace(string(calls)) != "--session pay snapshot" {
		t.Fatalf("precheck call was %q, want only the snapshot check", calls)
	}
}

func TestCardGuardAllowsScreenshotOfPricePage(t *testing.T) {
	bin, _ := writeFakeBrowser(t, pricePageSnapshot)
	code, out, errOut := runGuardForTest(t, "guard", "--real", bin, "--", "screenshot", "/tmp/shot.png")
	if code != 0 || !strings.Contains(out, "Screenshot saved") {
		t.Fatalf("exit %d out %q err %q", code, out, errOut)
	}
}

func TestCardGuardAllowsScreenshotWithOnlyAPickedExpiryMonth(t *testing.T) {
	blank := "- textbox \"Card number\" [ref=e2]\n- combobox \"Expiration month\" [expanded=false, ref=e7]: 12\n  - option \"12\" [selected, ref=e10]\n"
	bin, _ := writeFakeBrowser(t, blank)
	code, out, errOut := runGuardForTest(t, "guard", "--real", bin, "--", "screenshot")
	if code != 0 || !strings.Contains(out, "Screenshot saved") {
		t.Fatalf("exit %d out %q err %q", code, out, errOut)
	}
	if masked, n := maskCardText(blank); n == 0 || strings.Contains(masked, ": 12") {
		t.Fatalf("picked month should still be masked in text: %s", masked)
	}
}

func TestCardGuardBrowseScreenshotProbe(t *testing.T) {
	filled, _ := writeFakeBrowser(t, `{"result":"{\"filled\":2,\"frames\":0}"}`)
	code, _, errOut := runGuardForTest(t, "guard", "--engine", "browse", "--real", filled, "--", "screenshot", "--tab", "12")
	if code != cardGuardRefuseCode || !strings.Contains(errOut, "2 filled card field") {
		t.Fatalf("exit %d stderr %s", code, errOut)
	}
	clean, _ := writeFakeBrowser(t, `{"result":"{\"filled\":0,\"frames\":1}"}`)
	code, _, errOut = runGuardForTest(t, "guard", "--engine", "browse", "--real", clean, "--", "screenshot", "--tab", "12")
	if code != 0 || !strings.Contains(errOut, "payment frame") {
		t.Fatalf("exit %d stderr %s", code, errOut)
	}
}

func TestCardGuardFailsClosedWithoutRealBinary(t *testing.T) {
	code, _, errOut := runGuardForTest(t, "guard", "--real", filepath.Join(t.TempDir(), "missing"), "--", "snapshot")
	if code != 127 || !strings.Contains(errOut, "refusing to run unguarded") {
		t.Fatalf("exit %d stderr %s", code, errOut)
	}
	code, _, _ = runGuardForTest(t, "guard", "--", "snapshot")
	if code != 2 {
		t.Fatalf("missing --real exit %d, want 2", code)
	}
}

func TestAgentBrowserCaptureDetection(t *testing.T) {
	cases := map[string]bool{
		"screenshot":                         true,
		"--session s --profile p screenshot": true,
		"--cdp 9222 pdf out.pdf":             true,
		"record start out.webm":              true,
		"record stop":                        false,
		"diff screenshot --baseline a.png":   true,
		"diff snapshot":                      false,
		"snapshot -i":                        false,
		"--session screenshot snapshot":      false,
		"batch open,screenshot":              true,
		"open https://shop.example":          false,
	}
	for line, want := range cases {
		args := strings.Fields(line)
		idx := agentBrowserCommandIndex(args)
		got := idx >= 0 && agentBrowserIsCapture(args, idx)
		if got != want {
			t.Errorf("%q capture=%v, want %v", line, got, want)
		}
	}
	args := strings.Fields("--session s --json --max-output 100 screenshot a.png --annotate --profile p")
	got := strings.Join(agentBrowserPrecheckArgs(args, agentBrowserCommandIndex(args)), " ")
	if got != "--session s --profile p snapshot" {
		t.Fatalf("precheck args %q", got)
	}
}

func TestCardGuardStatusSeesGuardShims(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell shims")
	}
	dir := t.TempDir()
	for _, engine := range []string{"agent-browser", "browse"} {
		var shimOut, shimErr bytes.Buffer
		if code := printCardGuardShim([]string{"--engine", engine}, &shimOut, &shimErr); code != 0 {
			t.Fatalf("shim exit %d: %s", code, shimErr.String())
		}
		shim := shimOut.String()
		if err := os.WriteFile(filepath.Join(dir, engine), []byte(shim), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	var out, errOut bytes.Buffer
	if code := runCardGuardStatus(nil, &out, &errOut); code != 0 {
		t.Fatalf("status exit %d: %s %s", code, out.String(), errOut.String())
	}
	if err := os.Remove(filepath.Join(dir, "browse")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/sh", filepath.Join(dir, "browse")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runCardGuardStatus([]string{"--json"}, &out, &errOut); code != 1 || !strings.Contains(out.String(), `"ok": false`) {
		t.Fatalf("status should fail for an unguarded link: %s", out.String())
	}
}
