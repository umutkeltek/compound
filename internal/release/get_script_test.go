package release

import (
	"fmt"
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

const releaseFixture013 = `schema compound.release.v0.2
version 0.1.3
commit 0000000000000000000000000000000000000013
installer install-release.sh
artifact darwin arm64 compound_0.1.3_darwin_arm64.tar.gz compound_0.1.3_darwin_arm64.cdx.json compound_0.1.3_darwin_arm64_compound-breadth-engine.cdx.json
artifact linux amd64 compound_0.1.3_linux_amd64.tar.gz compound_0.1.3_linux_amd64.cdx.json compound_0.1.3_linux_amd64_compound-breadth-engine.cdx.json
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

func newGetScriptRun(t *testing.T) getScriptRun {
	t.Helper()
	return getScriptRun{home: t.TempDir(), tmp: t.TempDir(), dir: t.TempDir(), marker: filepath.Join(t.TempDir(), "installer-ran")}
}

func runGetScript(t *testing.T, script, stubs string, env ...string) getScriptRun {
	t.Helper()
	return newGetScriptRun(t).exec(t, script, stubs, env...)
}

func (run getScriptRun) exec(t *testing.T, script, stubs string, env ...string) getScriptRun {
	t.Helper()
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

type testReleaseKey struct {
	path, public, signers, fingerprint string
}

func newTestReleaseKey(t *testing.T, comment string) testReleaseKey {
	t.Helper()
	key := filepath.Join(t.TempDir(), "key")
	if output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("generate key: %v\n%s", err, output)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(public))
	listed, err := exec.Command("ssh-keygen", "-lf", key+".pub").Output()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	return testReleaseKey{
		path:        key,
		public:      fields[0] + " " + fields[1],
		signers:     "compound-release namespaces=\"compound-release\" " + fields[0] + " " + fields[1] + "\n",
		fingerprint: strings.Fields(string(listed))[1],
	}
}

func (key testReleaseKey) sign(t *testing.T, sums string) string {
	t.Helper()
	sumsPath := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(sumsPath, []byte(sums), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("ssh-keygen", "-q", "-Y", "sign", "-f", key.path, "-n", "compound-release", sumsPath).CombinedOutput(); err != nil {
		t.Fatalf("sign: %v\n%s", err, output)
	}
	sig, err := os.ReadFile(sumsPath + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	return string(sig)
}

func otherSigningKey(t *testing.T, sums string) (signers, signature string) {
	t.Helper()
	key := newTestReleaseKey(t, "other@example.invalid")
	return key.signers, key.sign(t, sums)
}

const fixtureArchive = "compound_0.1.3_linux_amd64.tar.gz"

func signedGetDir(t *testing.T, key testReleaseKey, signers, installer string, listed ...string) string {
	t.Helper()
	files := map[string]string{"RELEASE": releaseFixture013, "install-release.sh": installer, fixtureArchive: "fixture archive\n"}
	if len(listed) == 0 {
		listed = []string{"RELEASE", "install-release.sh", fixtureArchive}
	}
	var sums strings.Builder
	for _, name := range listed {
		sums.WriteString(testSHA256String(files[name]) + "  " + name + "\n")
	}
	files["SHA256SUMS"] = sums.String()
	files["SHA256SUMS.sig"] = key.sign(t, sums.String())
	files["allowed_signers"] = signers
	return writeGetDir(t, files)
}

func compoundReleasePublicKey(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../../release/allowed_signers")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(body))
	if len(fields) != 4 {
		t.Fatalf("release/allowed_signers is not one key line: %q", body)
	}
	return fields[2] + " " + fields[3]
}

func craftedAllowedSigners(real, attacker string) map[string]string {
	return map[string]string{
		"decoy line first":     "decoy namespaces=\"x\" " + real + "\ncompound-release " + attacker + "\n",
		"key inside an option": "compound-release namespaces=\"compound-release,x " + real + " y\" " + attacker + "\n",
	}
}

const markerInstaller = "#!/bin/sh\ntouch \"$INSTALLER_MARKER\"\n"

func TestGetScriptRefusesCraftedAllowedSignersThatHideAnotherKey(t *testing.T) {
	requireSSHKeygen(t)
	attacker := newTestReleaseKey(t, "attacker@example.invalid")
	for name, signers := range craftedAllowedSigners(compoundReleasePublicKey(t), attacker.public) {
		t.Run(name, func(t *testing.T) {
			dir := signedGetDir(t, attacker, signers, markerInstaller)
			run := runGetScript(t, getScriptPath, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
			assertNothingInstalled(t, run)
			if !strings.Contains(run.output, "the signing key does not match: ") || strings.Contains(run.output, "Signature and checksums are good") || strings.Contains(run.output, "do not match the signed checksums") {
				t.Fatalf("crafted allowed_signers was not refused at the key check:\n%s", run.output)
			}
		})
	}
}

func signatureCheckBlock(t *testing.T, path, start, end string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	from := strings.Index(text, start)
	if from < 0 {
		t.Fatalf("%s lacks %q", path, start)
	}
	to := strings.Index(text[from:], end)
	if to < 0 {
		t.Fatalf("%s lacks %q after %q", path, end, start)
	}
	return text[from : from+to+len(end)]
}

func runSignatureCheckBlock(t *testing.T, block string, files map[string]string) error {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", block)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Logf("block refused: %v\n%s", err, output)
	}
	return err
}

func TestDocumentedSignatureChecksVerifyAgainstThePinnedKeyOnly(t *testing.T) {
	requireSSHKeygen(t)
	const pinned = "SHA256:iAb0Eaq9vv9CrfNRy/YbitZVbaSpwqE0wY8uf5jftRE"
	sums := "0000  RELEASE\n"
	attacker := newTestReleaseKey(t, "attacker@example.invalid")
	genuine := newTestReleaseKey(t, "genuine@example.invalid")
	docs := "set -eu\n" + signatureCheckBlock(t, "../../docs/getting-started.md", "rm -f signers.checked\n", "exit 1; }\n")
	printed := signatureCheckBlock(t, "../../scripts/release-publish-local.sh", "  rm -f signers.checked\n", "-s SHA256SUMS.sig < SHA256SUMS\n")
	printed = strings.ReplaceAll(printed, `\$`, `$`)
	for label, block := range map[string]string{"getting-started": docs, "publisher": printed} {
		withPin := func(fingerprint string) string {
			return strings.ReplaceAll(strings.ReplaceAll(block, pinned, fingerprint), "'$fingerprint'", "'"+fingerprint+"'")
		}
		if strings.Count(withPin(pinned), pinned) != 1 {
			t.Fatalf("%s block does not name the pinned fingerprint once:\n%s", label, block)
		}
		for name, signers := range craftedAllowedSigners(compoundReleasePublicKey(t), attacker.public) {
			files := map[string]string{"allowed_signers": signers, "SHA256SUMS": sums, "SHA256SUMS.sig": attacker.sign(t, sums)}
			if runSignatureCheckBlock(t, withPin(pinned), files) == nil {
				t.Errorf("%s block accepted a foreign signature with the %s allowed_signers", label, name)
			}
		}
		reused := map[string]string{"allowed_signers": attacker.signers, "signers.checked": attacker.signers, "SHA256SUMS": sums, "SHA256SUMS.sig": attacker.sign(t, sums)}
		if runSignatureCheckBlock(t, withPin(pinned), reused) == nil {
			t.Errorf("%s block accepted a foreign signature through a signers.checked left in a reused folder", label)
		}
		files := map[string]string{"allowed_signers": genuine.signers, "SHA256SUMS": sums, "SHA256SUMS.sig": genuine.sign(t, sums)}
		if err := runSignatureCheckBlock(t, withPin(genuine.fingerprint), files); err != nil {
			t.Errorf("%s block refused a genuine signature: %v", label, err)
		}
	}
}

func TestGetScriptRefusesAllowedSignersWithAnotherKey(t *testing.T) {
	requireSSHKeygen(t)
	signers, signature := otherSigningKey(t, signedSums012)
	dir := writeGetDir(t, map[string]string{"allowed_signers": signers, "SHA256SUMS.sig": signature})
	run := runGetScript(t, getScriptFirstVersion(t, getScriptPath, "0.1.2"), getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
	assertNothingInstalled(t, run)
	if !strings.Contains(run.output, "the signing key does not match: allowed_signers holds SHA256:") {
		t.Fatalf("foreign allowed_signers refusal was unclear:\n%s", run.output)
	}
}

func TestGetScriptRefusesSignatureByAnotherKey(t *testing.T) {
	requireSSHKeygen(t)
	_, signature := otherSigningKey(t, signedSums012)
	dir := writeGetDir(t, map[string]string{"SHA256SUMS.sig": signature})
	run := runGetScript(t, getScriptFirstVersion(t, getScriptPath, "0.1.2"), getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
	assertNothingInstalled(t, run)
	if !strings.Contains(run.output, "the signing key does not match: SHA256SUMS.sig is not a valid signature") {
		t.Fatalf("foreign signature refusal was unclear:\n%s", run.output)
	}
}

func TestGetScriptRefusesAnArchiveThatDoesNotMatchTheSignedChecksums(t *testing.T) {
	requireSSHKeygen(t)
	dir := writeGetDir(t, nil)
	run := runGetScript(t, getScriptFirstVersion(t, getScriptPath, "0.1.2"), getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir)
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
	text := string(body)
	const opening = "#!/bin/sh\n{\n"
	if !strings.HasPrefix(text, opening) || !strings.HasSuffix(text, "\n}\n\nmain \"$@\"\n}\n") {
		t.Fatal("get.sh must be one brace group after the shebang that ends with the call to main")
	}
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	onlyShell := t.TempDir()
	if err := os.Symlink(shell, filepath.Join(onlyShell, "sh")); err != nil {
		t.Fatal(err)
	}
	complete := len(body) - 1
	offsets := map[int]bool{}
	for cut := 53; cut < complete; cut += 53 {
		offsets[cut] = true
	}
	for _, match := range regexp.MustCompile(`(?m)^([a-z_]+)\(\) \{$`).FindAllStringSubmatch(text, -1) {
		for from := 0; ; {
			at := strings.Index(text[from:], match[1])
			if at < 0 {
				break
			}
			from += at + len(match[1])
			if from < complete {
				offsets[from] = true
			}
		}
	}
	if len(offsets) < 100 {
		t.Fatalf("only %d cut offsets", len(offsets))
	}
	run := newGetScriptRun(t)
	partial := filepath.Join(t.TempDir(), "get.sh")
	for cut := range offsets {
		if err := os.WriteFile(partial, body[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(shell, partial)
		cmd.Dir = run.dir
		cmd.Env = []string{"HOME=" + run.home, "TMPDIR=" + run.tmp, "PATH=" + onlyShell, "INSTALLER_MARKER=" + run.marker}
		output, err := cmd.CombinedOutput()
		if cut >= len(opening)-1 && (err == nil || !strings.Contains(strings.ToLower(string(output)), "syntax error")) {
			t.Fatalf("cut at %d of %d bytes is not a syntax error: %v\n%s", cut, len(body), err, output)
		}
		if strings.Contains(string(output), "not found") {
			t.Fatalf("cut at %d of %d bytes tried to run a program:\n%s", cut, len(body), output)
		}
		for _, dir := range []string{run.home, run.tmp, run.dir} {
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("cut at %d of %d bytes created files in %s: %v %v\n%s", cut, len(body), dir, entries, err, output)
			}
		}
		if _, err := os.Lstat(run.marker); !os.IsNotExist(err) {
			t.Fatalf("cut at %d of %d bytes ran the installer", cut, len(body))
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
		`key=$(awk 'NF { n++; k = $3 " " $4 } END { if (n == 1) print k }' "$work/allowed_signers")`,
		`fingerprint=$(printf '%s\n' "$key" | ssh-keygen -lf - 2>/dev/null | awk '{print $2}')`,
		`printf 'compound-release namespaces="compound-release" %s\n' "$key" >"$work/signers.checked"`,
		`ssh-keygen -Y verify -f signers.checked -I compound-release -n compound-release -s SHA256SUMS.sig < SHA256SUMS`,
		`$2 == "RELEASE" || $2 == "install-release.sh" || $2 == a { print; n[$2]++ }`,
		`END { if (n["RELEASE"] != 1 || n["install-release.sh"] != 1 || n[a] != 1) exit 1 }`,
		`sha256sum -c SHA256SUMS.used`,
		`shasum -a 256 -c SHA256SUMS.used`,
		`must be strict stable SemVer, such as $compound_first_get_version (got: $version).`,
		`sh "$work/install-release.sh" </dev/null`,
		`"$binary" $init_word </dev/null`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("get.sh lacks %q", required)
		}
	}
	var curlCommands []string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "curl ") {
			curlCommands = append(curlCommands, strings.TrimSpace(line))
		}
	}
	if len(curlCommands) != 1 || curlCommands[0] != `curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 20 --speed-limit 1024 --speed-time 60 "$@"` {
		t.Errorf("get.sh must run curl in one place, with https only and time limits: %q", curlCommands)
	}
	main := script[strings.Index(script, "\nmain() {"):]
	if !(strings.Index(main, "fetch_release_files") < strings.Index(main, "check_release_files") && strings.Index(main, "check_release_files") < strings.Index(main, "run_installer")) {
		t.Fatal("get.sh must check the signature and checksums before it runs the installer")
	}
	for _, forbidden := range []string{"sudo", ".bashrc", ".zshrc", ".profile", "api.github.com", "jq ", "-f allowed_signers", "{print $3, $4}", "--check", "say "} {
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
		"0.1.1":  "Compound 0.1.1 is older than 0.1.3, the first release this script installs. Pick 0.1.3 or newer.",
		"0.1.2":  "Compound 0.1.2 is older than 0.1.3, the first release this script installs. Pick 0.1.3 or newer.",
		"0.1.3":  "",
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

const stubInstaller = `#!/bin/sh
printf 'ran\n' >>"$INSTALLER_MARKER"
bin=${GOBIN:-$HOME/.local/bin}
mkdir -p "$bin"
printf '#!/bin/sh\n[ "$1" = init ] || exit 64\ncat "$INIT_OUTPUT"\nexit "${INIT_EXIT:-0}"\n' >"$bin/compound"
chmod +x "$bin/compound"
printf '%s\n' "- binary: $bin/compound" "- home: $HOME/.compound"
`

const initWiredCodex = `Compound home: /fixture/.compound (ready)
Claude Code: not found
Codex: wired (/fixture/.codex/hooks.json)
OpenCode: not found
oh-my-pi: not found

Next: start Codex in any project. Compound gives it context when the session starts
and writes a receipt when it ends.
Check: compound init --check   Last session: compound receipt last   Undo: compound hook uninstall --harness codex
`

const initWiredTwo = `Compound home: /fixture/.compound (ready)
Claude Code: wired (/fixture/.claude/settings.json)
Codex: already wired (/fixture/.codex/hooks.json)
OpenCode: not found
oh-my-pi: not found

Next: start Claude Code in any project. Compound gives it context when the session starts
and writes a receipt when it ends.
Check: compound init --check   Last session: compound receipt last   Undo: compound hook uninstall --harness claude-code
`

const initWiredNothing = `Compound home: /fixture/.compound (ready)
Claude Code: not found
Codex: not found
OpenCode: not found
oh-my-pi: not found

No supported harness found. Install Claude Code, Codex, OpenCode or oh-my-pi, open it once, then run ` + "`compound init`" + ` again.
`

func getScriptFirstVersion(t *testing.T, script, version string) string {
	t.Helper()
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	floor := regexp.MustCompile(`(?m)^compound_first_get_version=[0-9.]+$`)
	if n := len(floor.FindAll(body, -1)); n != 1 {
		t.Fatalf("%s has %d first-version constants, want 1", script, n)
	}
	path := filepath.Join(t.TempDir(), "get.sh")
	if err := os.WriteFile(path, floor.ReplaceAllLiteral(body, []byte("compound_first_get_version="+version)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func getScriptForKey(t *testing.T, fingerprint string) string {
	t.Helper()
	body, err := os.ReadFile(getScriptPath)
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(?m)^compound_release_fingerprint='SHA256:[A-Za-z0-9+/]+'$`)
	if n := len(pin.FindAllIndex(body, -1)); n != 1 {
		t.Fatalf("get.sh has %d fingerprint constants, want 1", n)
	}
	path := filepath.Join(t.TempDir(), "get.sh")
	if err := os.WriteFile(path, pin.ReplaceAllLiteral(body, []byte("compound_release_fingerprint='"+fingerprint+"'")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeInitOutput(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "init-output")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertInstallerRanOnce(t *testing.T, run getScriptRun) {
	t.Helper()
	ran, err := os.ReadFile(run.marker)
	if err != nil || string(ran) != "ran\n" {
		t.Fatalf("installer ran %q times (%v):\n%s", ran, err, run.output)
	}
	if entries, err := os.ReadDir(run.tmp); err != nil || len(entries) != 0 {
		t.Fatalf("the temporary folder was not removed: %v %v", entries, err)
	}
}

func TestGetScriptInstallsAValidReleaseAndSummarizesWhatInitWired(t *testing.T) {
	requireSSHKeygen(t)
	key := newTestReleaseKey(t, "release@example.invalid")
	script := getScriptForKey(t, key.fingerprint)
	dir := signedGetDir(t, key, key.signers, stubInstaller)
	for _, tc := range []struct {
		name, init     string
		want, unwanted []string
	}{
		{"codex wired", initWiredCodex,
			[]string{"Next: start a new chat with your assistant in any folder and work as usual.\n", "Remove Compound's connection:    ~/.local/bin/compound hook uninstall --harness codex\nTurn it off for every assistant: ~/.local/bin/compound hook uninstall\n"},
			[]string{"claude-code", "install a supported coding agent"}},
		{"two wired", initWiredTwo,
			[]string{"Next: start a new chat with your assistant in any folder and work as usual.\n", "Remove Compound's connection:    ~/.local/bin/compound hook uninstall --harness claude-code\n                                 ~/.local/bin/compound hook uninstall --harness codex\nTurn it off for every assistant: ~/.local/bin/compound hook uninstall\n"},
			[]string{"install a supported coding agent"}},
		{"nothing wired", initWiredNothing,
			[]string{"Next: install a supported coding agent (Claude Code, Codex, OpenCode or oh-my-pi), open it once, then run: ~/.local/bin/compound init\n"},
			[]string{"Remove Compound's connection", "start a new chat with your assistant", "Turn it off for every assistant"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runGetScript(t, script, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir, "INIT_OUTPUT="+writeInitOutput(t, tc.init))
			if run.err != nil {
				t.Fatalf("valid release refused: %v\n%s", run.err, run.output)
			}
			assertInstallerRanOnce(t, run)
			for _, want := range append([]string{
				"Signature and checksums are good. Installing ...\n",
				tc.init,
				"Compound 0.1.3 is installed.\n  program: ~/.local/bin/compound\n  data:    ~/.compound   (everything stays on this computer)\n",
				"See what the last session did:   ~/.local/bin/compound receipt last\n",
				"Short help:                      ~/.local/bin/compound help\n",
			}, tc.want...) {
				if !strings.Contains(run.output, want) {
					t.Errorf("output lacks %q:\n%s", want, run.output)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(run.output[strings.Index(run.output, "Compound 0.1.3 is installed."):], unwanted) {
					t.Errorf("summary contains %q:\n%s", unwanted, run.output)
				}
			}
		})
	}
}

func TestGetScriptSaysCompoundIsInstalledWhenInitFails(t *testing.T) {
	requireSSHKeygen(t)
	key := newTestReleaseKey(t, "release@example.invalid")
	run := runGetScript(t, getScriptForKey(t, key.fingerprint), getScriptStubs(t, "Linux", "x86_64"),
		"COMPOUND_GET_DIR="+signedGetDir(t, key, key.signers, stubInstaller),
		"INIT_OUTPUT="+writeInitOutput(t, "error: wire hooks: fixture failure\n"), "INIT_EXIT=3")
	if exitErr, ok := run.err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("want exit 1, got %v:\n%s", run.err, run.output)
	}
	assertInstallerRanOnce(t, run)
	if !strings.Contains(run.output, "error: wire hooks: fixture failure\n\ncompound install: Compound 0.1.3 is installed, but connecting your coding agents did not finish; the reason is above.\nWhen that is fixed, run: ~/.local/bin/compound init\n") {
		t.Fatalf("init failure message:\n%s", run.output)
	}
	if strings.Contains(run.output, "again to see why") || strings.Contains(run.output, "Compound 0.1.3 is installed.\n") {
		t.Fatalf("init failure printed the old advice or the success summary:\n%s", run.output)
	}
}

func TestGetScriptSummaryCommandsWorkWithAndWithoutTheFolderOnPath(t *testing.T) {
	requireSSHKeygen(t)
	key := newTestReleaseKey(t, "release@example.invalid")
	script := getScriptForKey(t, key.fingerprint)
	dir := signedGetDir(t, key, key.signers, stubInstaller)
	stubs := getScriptStubs(t, "Linux", "x86_64")
	off := runGetScript(t, script, stubs, "COMPOUND_GET_DIR="+dir, "COMPOUND_NO_INIT=1")
	on := newGetScriptRun(t)
	on = on.exec(t, script, stubs, "COMPOUND_GET_DIR="+dir, "COMPOUND_NO_INIT=1",
		"PATH="+filepath.Join(on.home, ".local", "bin")+string(os.PathListSeparator)+stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		run     getScriptRun
		program string
	}{{off, "~/.local/bin/compound"}, {on, "compound"}} {
		if tc.run.err != nil {
			t.Fatalf("install failed: %v\n%s", tc.run.err, tc.run.output)
		}
		assertInstallerRanOnce(t, tc.run)
		for _, want := range []string{
			"Connect your coding agents:      " + tc.program + " init\n",
			"See what the last session did:   " + tc.program + " receipt last\n",
			"Short help:                      " + tc.program + " help\n",
		} {
			if !strings.Contains(tc.run.output, want) {
				t.Errorf("output lacks %q:\n%s", want, tc.run.output)
			}
		}
		if strings.Contains(tc.run.output, "Remove Compound's connection") {
			t.Errorf("summary offers to remove a connection nobody made:\n%s", tc.run.output)
		}
	}
	if strings.Contains(on.output, "~/.local/bin/compound init") {
		t.Errorf("summary names the full path although the folder is on PATH:\n%s", on.output)
	}
}

func TestGetScriptRefusesChecksumsThatDoNotListEachFileOnce(t *testing.T) {
	requireSSHKeygen(t)
	key := newTestReleaseKey(t, "release@example.invalid")
	script := getScriptForKey(t, key.fingerprint)
	for _, listed := range [][]string{
		{"RELEASE", "RELEASE", "install-release.sh"},
		{"RELEASE", "install-release.sh", fixtureArchive, fixtureArchive},
		{"RELEASE", "install-release.sh"},
	} {
		run := runGetScript(t, script, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+signedGetDir(t, key, key.signers, markerInstaller, listed...))
		assertNothingInstalled(t, run)
		if !strings.Contains(run.output, "does not list RELEASE, install-release.sh and "+fixtureArchive+" exactly once each") {
			t.Fatalf("checksums listing %v were not refused plainly:\n%s", listed, run.output)
		}
	}
}

func TestGetScriptNamesWhereABadVersionCameFrom(t *testing.T) {
	stubs := getScriptStubs(t, "Linux", "x86_64")
	writeExecutable(t, filepath.Join(stubs, "curl"), "#!/bin/sh\nprintf 'https://github.com/example-owner/example-repo/releases/tag/v0.1.2\\n9.9.9'\n")
	badRelease := writeGetDir(t, map[string]string{"RELEASE": "schema compound.release.v0.2\nversion 0.1.2x\n"})
	for _, tc := range []struct {
		env  []string
		want string
	}{
		{[]string{"COMPOUND_VERSION=0.1.2\n9.9.9"}, "the version from COMPOUND_VERSION must be strict stable SemVer"},
		{[]string{"COMPOUND_GET_DIR=" + badRelease}, "the version from the RELEASE file in " + badRelease + " must be strict stable SemVer"},
		{nil, "the version from the newest-release lookup (https://github.com/example-owner/example-repo/releases/latest) must be strict stable SemVer"},
	} {
		run := runGetScript(t, getScriptPath, stubs, append(tc.env, "COMPOUND_RELEASE_REPOSITORY=example-owner/example-repo")...)
		if run.err == nil || !strings.Contains(run.output, tc.want) {
			t.Errorf("%v: want refusal %q, got %v:\n%s", tc.env, tc.want, run.err, run.output)
		}
		if entries, err := os.ReadDir(run.tmp); err != nil || len(entries) != 0 {
			t.Errorf("%v: created temporary files: %v %v", tc.env, entries, err)
		}
	}
}

func TestGetScriptBoundsEveryDownload(t *testing.T) {
	stubs := getScriptStubs(t, "Linux", "x86_64")
	log := filepath.Join(t.TempDir(), "curl.log")
	writeExecutable(t, filepath.Join(stubs, "curl"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >>\"$CURL_LOG\"\nexit 22\n")
	lookup := runGetScript(t, getScriptPath, stubs, "CURL_LOG="+log, "COMPOUND_RELEASE_REPOSITORY=example-owner/example-repo")
	if lookup.err == nil || !strings.Contains(lookup.output, "could not find the newest release") {
		t.Fatalf("failed lookup: %v\n%s", lookup.err, lookup.output)
	}
	pinned := runGetScript(t, getScriptPath, stubs, "CURL_LOG="+log, "COMPOUND_RELEASE_REPOSITORY=example-owner/example-repo", "COMPOUND_VERSION=0.1.3")
	if pinned.err == nil || !strings.Contains(pinned.output, "could not download RELEASE") {
		t.Fatalf("failed download: %v\n%s", pinned.err, pinned.output)
	}
	body, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	if len(calls) != 2 || !strings.HasSuffix(calls[0], " https://github.com/example-owner/example-repo/releases/latest") || !strings.HasSuffix(calls[1], " https://github.com/example-owner/example-repo/releases/download/v0.1.3/RELEASE") {
		t.Fatalf("curl calls: %q", calls)
	}
	for _, call := range calls {
		if !strings.HasPrefix(call, "-fsSL --proto =https --proto-redir =https --connect-timeout 20 --speed-limit 1024 --speed-time 60 ") {
			t.Errorf("curl call lacks https-only and time limits: %q", call)
		}
	}
}

func TestSecurityAndSupportPointAtTheInstallerForDownloadChecks(t *testing.T) {
	guide, err := os.ReadFile("../../docs/getting-started.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(guide), "\n### Option A: prebuilt binary\n") || !strings.Contains(string(guide), "\n**A machine with no network.**") {
		t.Fatal("Getting started lost the heading or the offline steps that SECURITY.md and SUPPORT.md point at")
	}
	if _, err := os.Stat("../../scripts/get.sh"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../../SECURITY.md", "../../SUPPORT.md"} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(body)), " ")
		for _, want := range []string{"[`scripts/get.sh`](scripts/get.sh)", `follow "A machine with no network" in [Getting started](docs/getting-started.md#option-a-prebuilt-binary)`} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
		for _, stale := range []string{"has the exact commands", "has the commands to verify", "single copy"} {
			if strings.Contains(text, stale) {
				t.Errorf("%s still says Getting started %q", path, stale)
			}
		}
	}
}

func TestGetScriptReadsTheAgentLinesInitPrints(t *testing.T) {
	requireSSHKeygen(t)
	setup, err := os.ReadFile("../../internal/hookplan/setup.go")
	if err != nil {
		t.Fatal(err)
	}
	roster := regexp.MustCompile(`\{name: "([^"]+)", label: "([^"]+)"`).FindAllStringSubmatch(string(setup), -1)
	if len(roster) < 4 {
		t.Fatalf("cannot read the init roster from internal/hookplan/setup.go: %q", roster)
	}
	cli, err := os.ReadFile("../../internal/hook/setup_cli.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`fmt.Fprintf(stdout, "%s: not found\n", h.Label)`,
		`fmt.Fprintf(stdout, "%s: %s (%s)\n", h.Label, state, e.ConfigPath)`,
	} {
		if !strings.Contains(string(cli), line) {
			t.Fatalf("init no longer prints its per-agent line as %s; update scripts/get.sh and this test together", line)
		}
	}
	stateMap := regexp.MustCompile(`state := map\[string\]string\{([^}]*)\}\[e\.Action\]`).FindStringSubmatch(string(cli))
	if stateMap == nil {
		t.Fatal("cannot read init's per-agent state words from internal/hook/setup_cli.go")
	}
	states := map[string]string{}
	for _, pair := range regexp.MustCompile(`"([a-z]+)": "([^"]*)"`).FindAllStringSubmatch(stateMap[1], -1) {
		states[pair[1]] = pair[2]
	}
	wiredActions, unwiredActions := []string{"installed", "updated", "ok"}, []string{"absent", "drift"}
	for _, action := range append(append([]string{}, wiredActions...), unwiredActions...) {
		if states[action] == "" {
			t.Fatalf("init has no state word for %q: %v", action, states)
		}
	}
	var wired, unwired, removes strings.Builder
	for i, harness := range roster {
		fmt.Fprintf(&wired, "%s: %s (/fixture/%s)\n", harness[2], states[wiredActions[i%len(wiredActions)]], harness[1])
		fmt.Fprintf(&unwired, "%s: %s (/fixture/%s)\n", harness[2], states[unwiredActions[i%len(unwiredActions)]], harness[1])
		label := ""
		if i == 0 {
			label = "Remove Compound's connection:"
		}
		fmt.Fprintf(&removes, "%-33s~/.local/bin/compound hook uninstall --harness %s\n", label, harness[1])
	}
	key := newTestReleaseKey(t, "release@example.invalid")
	script := getScriptForKey(t, key.fingerprint)
	dir := signedGetDir(t, key, key.signers, stubInstaller)
	removes.WriteString("Turn it off for every assistant: ~/.local/bin/compound hook uninstall\n")
	run := runGetScript(t, script, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir, "INIT_OUTPUT="+writeInitOutput(t, wired.String()))
	if run.err != nil || !strings.HasSuffix(run.output, removes.String()) {
		t.Fatalf("get.sh does not name every agent init reports as wired (%v); want the summary to end with:\n%s\ngot:\n%s", run.err, removes.String(), run.output)
	}
	run = runGetScript(t, script, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir, "INIT_OUTPUT="+writeInitOutput(t, unwired.String()))
	if run.err != nil || strings.Contains(run.output, "Remove Compound's connection") || !strings.Contains(run.output, "Next: install a supported coding agent") {
		t.Fatalf("get.sh read an agent that init did not wire as wired (%v):\n%s", run.err, run.output)
	}
}

func TestGetScriptQuotesProgramPathsAShellWouldChange(t *testing.T) {
	requireSSHKeygen(t)
	key := newTestReleaseKey(t, "release@example.invalid")
	script := getScriptForKey(t, key.fingerprint)
	dir := signedGetDir(t, key, key.signers, stubInstaller)
	for _, tc := range []struct {
		gobin, want string
	}{
		{"~root/x", "'~root/x/compound'"},
		{"HOME/a~b", "'HOME/a~b/compound'"},
		{"HOME/odd dir", "'HOME/odd dir/compound'"},
		{"HOME/plain", "~/plain/compound"},
	} {
		run := newGetScriptRun(t)
		gobin := strings.Replace(tc.gobin, "HOME", run.home, 1)
		run = run.exec(t, script, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir, "COMPOUND_NO_INIT=1", "GOBIN="+gobin)
		if run.err != nil {
			t.Fatalf("GOBIN=%s: %v\n%s", gobin, run.err, run.output)
		}
		want := "Connect your coding agents:      " + strings.Replace(tc.want, "HOME", run.home, 1) + " init\n"
		if !strings.Contains(run.output, want) {
			t.Errorf("GOBIN=%s: summary lacks %q:\n%s", gobin, want, run.output)
		}
	}
}

func TestGetScriptLinksAProgramInAnotherFolderSoItMayConnect(t *testing.T) {
	requireSSHKeygen(t)
	key := newTestReleaseKey(t, "release@example.invalid")
	script := getScriptForKey(t, key.fingerprint)
	dir := signedGetDir(t, key, key.signers, stubInstaller)
	install := func(run getScriptRun) getScriptRun {
		return run.exec(t, script, getScriptStubs(t, "Linux", "x86_64"), "COMPOUND_GET_DIR="+dir, "COMPOUND_NO_INIT=1", "GOBIN="+filepath.Join(run.home, "tools"))
	}

	fresh := install(newGetScriptRun(t))
	standard := filepath.Join(fresh.home, ".local", "bin", "compound")
	if target, err := os.Readlink(standard); fresh.err != nil || err != nil || target != filepath.Join(fresh.home, "tools", "compound") {
		t.Fatalf("link %q (%v, %v):\n%s", target, err, fresh.err, fresh.output)
	}

	taken := newGetScriptRun(t)
	standard = filepath.Join(taken.home, ".local", "bin", "compound")
	if err := os.MkdirAll(filepath.Dir(standard), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standard, []byte("another program"), 0o755); err != nil {
		t.Fatal(err)
	}
	taken = install(taken)
	if body, err := os.ReadFile(standard); taken.err != nil || err != nil || string(body) != "another program" {
		t.Fatalf("existing program changed: %q (%v, %v)", body, err, taken.err)
	}
	if !strings.Contains(taken.output, "Another Compound is at ~/.local/bin/compound.") {
		t.Fatalf("output does not name the other program:\n%s", taken.output)
	}
}
