package authority

import (
	"reflect"
	"strings"
	"testing"
)

func launchctlPrintFixture(args []string) string {
	var b strings.Builder
	b.WriteString("gui/501/com.example.job = {\n")
	b.WriteString("\tactive count = 0\n")
	b.WriteString("\tpath = /Users/example/Library/LaunchAgents/com.example.job.plist\n")
	b.WriteString("\ttype = LaunchAgent\n")
	b.WriteString("\tstate = not running\n\n")
	b.WriteString("\tprogram = " + args[0] + "\n")
	b.WriteString("\targuments = {\n")
	for _, a := range args {
		b.WriteString("\t\t" + a + "\n")
	}
	b.WriteString("\t}\n\n")
	b.WriteString("\tworking directory = /Users/example\n\n")
	b.WriteString("\tenvironment = {\n\t\tXPC_SERVICE_NAME => com.example.job\n\t}\n\n")
	b.WriteString("\tdomain = gui/501 [100002]\n")
	b.WriteString("\tlast exit code = 0\n")
	b.WriteString("}\n")
	return b.String()
}

func TestParseLaunchdServiceMultilineArguments(t *testing.T) {
	cases := map[string][]string{
		"python wrapper with trailing newline": {
			"/opt/homebrew/bin/python3", "-I", "-c",
			"# job note\nimport signal, subprocess, sys\np = subprocess.Popen(sys.argv[1:])\ndef fwd(sig, _f):\n    try:\n        p.send_signal(sig)\n    except ProcessLookupError:\n        pass\nsys.exit(p.wait())\n",
			"/bin/zsh", "-lc", `exec "${HOME}/.local/bin/compound" console serve >>"${HOME}/Library/Logs/out.log"`,
		},
		"inline script last": {
			"/usr/bin/python3", "-c",
			"import sys\nif x:\n end=1\n while True:\n  break\nsys.exit(0)\n",
			"/Users/example/.local/scripts/backup.sh",
		},
		"shell script with blank lines and braces": {
			"/bin/sh", "-c",
			"S=/tmp\nf() { echo hi; }\n\ng() {\n  echo x\n}\n\ttabbed line\nexit 0\n",
		},
		"single line arguments": {"/bin/sh", "/Users/example/.local/scripts/doors_refresh.sh"},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			path, program, got, err := parseLaunchdService(launchctlPrintFixture(want), "gui/501", "com.example.job")
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if path != "/Users/example/Library/LaunchAgents/com.example.job.plist" || program != want[0] {
				t.Fatalf("identity: path %q program %q", path, program)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("arguments:\n got %q\nwant %q", got, want)
			}
		})
	}
}

func TestParseLaunchdServiceMultilineRefusals(t *testing.T) {
	good := launchctlPrintFixture([]string{"/bin/sh", "-c", "echo a\necho b\n"})
	for name, body := range map[string]string{
		"carriage return in continuation": strings.Replace(good, "echo b\n", "echo b\r\n", 1),
		"empty element":                   strings.Replace(good, "\t\t-c\n", "\t\t\n", 1),
		"null byte in continuation":       strings.Replace(good, "echo b\n", "echo \x00b\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, got, err := parseLaunchdService(body, "gui/501", "com.example.job"); err == nil {
				t.Fatalf("accepted malformed body, arguments %q", got)
			}
		})
	}
}
