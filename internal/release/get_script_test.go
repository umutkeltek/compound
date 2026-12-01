package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const getScriptPath = "../../scripts/get.sh"

const signedRelease012 = `schema compound.release.v0.2
version 0.1.2
commit 3b75a6e985125b1ad0b6a843b0e2ea7b38535036
installer install-release.sh
artifact darwin arm64 compound_0.1.2_darwin_arm64.tar.gz compound_0.1.2_darwin_arm64.cdx.json compound_0.1.2_darwin_arm64_compound-breadth-engine.cdx.json
artifact linux amd64 compound_0.1.2_linux_amd64.tar.gz compound_0.1.2_linux_amd64.cdx.json compound_0.1.2_linux_amd64_compound-breadth-engine.cdx.json
`

const signedSums012 = `1caf9cc5eb6406d17a2660563ac885aa89416ea495f0bc2b8e9e5f9dce30c1af  RELEASE
249831ea2ff34ba1fd6239e7b146905db874a6e032a615bd3e3394381fc4095f  compound_0.1.2_darwin_arm64.cdx.json
b9392665e4b4a74d9df9905dfce625fc1cc38c3a3e347a0413f33f5e4e11f6f9  compound_0.1.2_darwin_arm64.tar.gz
32d4b2e92553544afe9ba748081e51fb6af8e280d1cb9120559b483c99fdde69  compound_0.1.2_darwin_arm64_compound-breadth-engine.cdx.json
2952a9d1c3e59621de260771fee077cef0ad4c025707859eb004489a8f9516d3  compound_0.1.2_linux_amd64.cdx.json
7306b52c871a04ffbdb5c53c4de33149a3dc2bce6095ba62ce913482220410d7  compound_0.1.2_linux_amd64.tar.gz
d4ba9c116b79f920e219cde53eceed7285b1e96e2af0cb1e3eb81e13d2af4039  compound_0.1.2_linux_amd64_compound-breadth-engine.cdx.json
d97433f0549beb051bd819547422770fea8f6eaecba1bda31cdc40fdeb78c5ae  install-release.sh
`

const signedSumsSig012 = `-----BEGIN SSH SIGNATURE-----
U1NIU0lHAAAAAQAAADMAAAALc3NoLWVkMjU1MTkAAAAgPcyhPs72FQCINcNQzVm5cThNNZ
NiTrIOzl5r6i6/hyIAAAAQY29tcG91bmQtcmVsZWFzZQAAAAAAAAAGc2hhNTEyAAAAUwAA
AAtzc2gtZWQyNTUxOQAAAED1kx6uJEyRkj1mFmI/Abk/ZqrMtco80ao9wz8s65nRonTX2G
95Fz1RiPrAuHnwAkEbrCtT31X7lamPpe88iBQK
-----END SSH SIGNATURE-----
`

type getScriptRun struct {
	home, tmp, dir, marker string
	output                 string
	err                    error
}

func getScriptStubs(t *testing.T, unameOS, unameArch string) string {
	t.Helper()
	stubs := t.TempDir()
	writeExecutable(t, filepath.Join(stubs, "uname"), "#!/bin/sh\ncase \"$1\" in -s) echo "+unameOS+" ;; -m) echo "+unameArch+" ;; *) echo "+unameOS+" ;; esac\n")
	return stubs
}

func runGetScript(t *testing.T, script, stubs string, env ...string) getScriptRun {
	t.Helper()
	run := getScriptRun{home: t.TempDir(), tmp: t.TempDir(), dir: t.TempDir()}
	run.marker = filepath.Join(run.tmp, "installer-ran")
	script, err := filepath.Abs(script)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Dir = run.dir
	cmd.Env = append([]string{
		"HOME=" + run.home,
		"TMPDIR=" + run.tmp,
		"PATH=" + stubs + string(os.PathListSeparator) + os.Getenv("PATH"),
		"INSTALLER_MARKER=" + run.marker,
	}, env...)
	output, err := cmd.CombinedOutput()
	run.output, run.err = string(output), err
	return run
}

func assertNothingInstalled(t *testing.T, run getScriptRun) {
	t.Helper()
	if run.err == nil {
		t.Fatalf("get.sh succeeded:\n%s", run.output)
	}
	for _, path := range []string{filepath.Join(run.home, ".local"), filepath.Join(run.home, ".compound"), run.marker} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("get.sh created %s although a check failed:\n%s", path, run.output)
		}
	}
	if !strings.Contains(run.output, "Nothing was installed. The files are kept in "+run.tmp) {
		t.Fatalf("failure does not say nothing was installed and where the files are:\n%s", run.output)
	}
}

func writeGetDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	base := map[string]string{
		"RELEASE":                           signedRelease012,
		"SHA256SUMS":                        signedSums012,
		"SHA256SUMS.sig":                    signedSumsSig012,
		"install-release.sh":                "#!/bin/sh\ntouch \"$INSTALLER_MARKER\"\n",
		"compound_0.1.2_linux_amd64.tar.gz": "not the signed archive\n",
	}
	signers, err := os.ReadFile("../../release/allowed_signers")
	if err != nil {
		t.Fatal(err)
	}
	base["allowed_signers"] = string(signers)
	for name, body := range files {
		base[name] = body
	}
	for name, body := range base {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func requireSSHKeygen(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed")
	}
}

func otherSigningKey(t *testing.T, sums string) (signers, signature string) {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "other")
	if output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "other@example.invalid", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("generate key: %v\n%s", err, output)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(public))
	sumsPath := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sumsPath, []byte(sums), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("ssh-keygen", "-q", "-Y", "sign", "-f", key, "-n", "compound-release", sumsPath).CombinedOutput(); err != nil {
		t.Fatalf("sign: %v\n%s", err, output)
	}
	sig, err := os.ReadFile(sumsPath + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	return "compound-release namespaces=\"compound-release\" " + fields[0] + " " + fields[1] + "\n", string(sig)
}

func TestGetScriptRefusesAllowedSignersWithAnotherKey(t *testing.T) {
	requireSSHKeygen(t)
	signers, signature := otherSigningKey(t, signedSums012)
	dir := writeGetDir(t, map[string]string{"allowed_signers": signers, "SHA256SUMS.sig": signature})
	run := runGetScript(t, getScriptPath, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
	assertNothingInstalled(t, run)
	if !strings.Contains(run.output, "the signing key does not match: allowed_signers holds SHA256:") {
		t.Fatalf("foreign allowed_signers refusal was unclear:\n%s", run.output)
	}
}

func TestGetScriptRefusesSignatureByAnotherKey(t *testing.T) {
	requireSSHKeygen(t)
	_, signature := otherSigningKey(t, signedSums012)
	dir := writeGetDir(t, map[string]string{"SHA256SUMS.sig": signature})
	run := runGetScript(t, getScriptPath, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
	assertNothingInstalled(t, run)
	if !strings.Contains(run.output, "the signing key does not match: SHA256SUMS.sig is not a valid signature") {
		t.Fatalf("foreign signature refusal was unclear:\n%s", run.output)
	}
}

func TestGetScriptRefusesAnArchiveThatDoesNotMatchTheSignedChecksums(t *testing.T) {
	requireSSHKeygen(t)
	dir := writeGetDir(t, nil)
	run := runGetScript(t, getScriptPath, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
	assertNothingInstalled(t, run)
	_, failed, found := strings.Cut(run.output, "these files do not match the signed checksums: ")
	if !found || !strings.Contains(failed, "compound_0.1.2_linux_amd64.tar.gz") || strings.Contains(strings.SplitN(failed, "\n", 2)[0], "RELEASE") {
		t.Fatalf("checksum refusal does not name exactly the changed files:\n%s", run.output)
	}
	if strings.Contains(run.output, "Signature and checksums are good") {
		t.Fatalf("checksum failure reported success:\n%s", run.output)
	}
}

func TestGetScriptRefusesUnsupportedMachinesPlainly(t *testing.T) {
	for _, machine := range [][2]string{{"Linux", "aarch64"}, {"Darwin", "x86_64"}, {"FreeBSD", "amd64"}} {
		run := runGetScript(t, getScriptPath, getScriptStubs(t, machine[0], machine[1]))
		exitErr, ok := run.err.(*exec.ExitError)
		if !ok || exitErr.ExitCode() != 1 {
			t.Fatalf("%s/%s: want exit 1, got %v:\n%s", machine[0], machine[1], run.err, run.output)
		}
		for _, want := range []string{"macOS on Apple silicon", "Linux on x86-64", "This machine is " + machine[0] + "/" + machine[1], "Option B: build from source", "docs/getting-started.md"} {
			if !strings.Contains(run.output, want) {
				t.Errorf("%s/%s message lacks %q:\n%s", machine[0], machine[1], want, run.output)
			}
		}
		entries, err := os.ReadDir(run.tmp)
		if err != nil || len(entries) != 0 {
			t.Fatalf("%s/%s created temporary files: %v %v", machine[0], machine[1], entries, err)
		}
	}
}

func TestGetScriptCutOffDownloadRunsNothing(t *testing.T) {
	body, err := os.ReadFile(getScriptPath)
	if err != nil {
		t.Fatal(err)
	}
	lastLine := "main \"$@\"\n"
	if !strings.HasSuffix(string(body), "\n}\n\n"+lastLine) {
		t.Fatal("get.sh must end with the main function and call it only on its last line")
	}
	stubs := getScriptStubs(t, "Linux", "x86_64")
	writeExecutable(t, filepath.Join(stubs, "curl"), "#!/bin/sh\ntouch \"$INSTALLER_MARKER\"\nexit 1\n")
	for _, cut := range []int{len(body) / 4, len(body) / 2, 3 * len(body) / 4, len(body) - len(lastLine)} {
		partial := filepath.Join(t.TempDir(), "get.sh")
		if err := os.WriteFile(partial, body[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		run := runGetScript(t, partial, stubs)
		for _, dir := range []string{run.home, run.tmp, run.dir} {
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("cut at %d of %d bytes created files in %s: %v %v\n%s", cut, len(body), dir, entries, err, run.output)
			}
		}
	}
}

func TestGetScriptPinsTheTrustAnchorAndAllChecks(t *testing.T) {
	body, err := os.ReadFile(getScriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(body)
	security, err := os.ReadFile("../../SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	published := regexp.MustCompile("The release SSH key fingerprint is `(SHA256:[A-Za-z0-9+/]+)`").FindStringSubmatch(string(security))
	if published == nil {
		t.Fatal("SECURITY.md no longer publishes the release key fingerprint")
	}
	if !strings.Contains(script, "compound_release_fingerprint='"+published[1]+"'\n") {
		t.Fatalf("get.sh fingerprint differs from SECURITY.md %s", published[1])
	}
	for _, required := range []string{
		`https://raw.githubusercontent.com/$repo/v$version/release/allowed_signers`,
		`https://github.com/$repo/releases/download/v$version`,
		`ssh-keygen -lf -`,
		`ssh-keygen -Y verify -f allowed_signers -I compound-release -n compound-release -s SHA256SUMS.sig < SHA256SUMS`,
		`$2 == "RELEASE" || $2 == "install-release.sh" || $2 == a { print; n++ }`,
		`END { if (n != 3) exit 1 }`,
		`sha256sum --check SHA256SUMS.used`,
		`shasum -a 256 --check SHA256SUMS.used`,
		`VERSION must be strict stable SemVer`,
		`sh "$work/install-release.sh" </dev/null`,
		`"$binary" init </dev/null`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("get.sh lacks %q", required)
		}
	}
	main := script[strings.Index(script, "\nmain() {"):]
	if !(strings.Index(main, "fetch_release_files") < strings.Index(main, "check_release_files") && strings.Index(main, "check_release_files") < strings.Index(main, "run_installer")) {
		t.Fatal("get.sh must check the signature and checksums before it runs the installer")
	}
	for _, forbidden := range []string{"sudo", ".bashrc", ".zshrc", ".profile", "api.github.com", "jq "} {
		if strings.Contains(script, forbidden) {
			t.Errorf("get.sh contains %q", forbidden)
		}
	}
	if output, err := exec.Command("sh", "-n", getScriptPath).CombinedOutput(); err != nil {
		t.Fatalf("get.sh syntax: %v\n%s", err, output)
	}
}

func TestGetScriptRefusesVersionsBeforeTheFirstSupportedRelease(t *testing.T) {
	requireSSHKeygen(t)
	for version, want := range map[string]string{
		"0.1.1":  "Compound 0.1.1 is older than 0.1.2",
		"0.1.10": "",
		"1.0":    "VERSION must be strict stable SemVer",
		"01.2.3": "VERSION must be strict stable SemVer",
	} {
		stubs := getScriptStubs(t, "Linux", "x86_64")
		writeExecutable(t, filepath.Join(stubs, "curl"), "#!/bin/sh\nexit 22\n")
		run := runGetScript(t, getScriptPath, stubs, "COMPOUND_VERSION="+version)
		if run.err == nil {
			t.Fatalf("version %s installed with a failing download:\n%s", version, run.output)
		}
		if want == "" {
			if !strings.Contains(run.output, "could not download RELEASE") {
				t.Errorf("version %s should pass the version checks:\n%s", version, run.output)
			}
			continue
		}
		if !strings.Contains(run.output, want) {
			t.Errorf("version %s message lacks %q:\n%s", version, want, run.output)
		}
	}
}
