package hookplan

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
)

// opencode_plugin.ts is the OpenCode plugin `compound init` installs. It is byte-identical to
// adapters/opencode/compound.ts plus the ownership marker on line one; a hookplan test fails
// when the two drift, so the adapter folder stays the place to change the plugin and this
// copy is what a release binary carries. OpenCode loads every .ts file under
// ~/.config/opencode/plugins/ on its own, so the install writes no OpenCode config.
//
//go:embed opencode_plugin.ts
var openCodePluginSource string

// OpenCodePluginMarker is the ownership line Compound writes at the top of the plugin.
const OpenCodePluginMarker = "// compound-owned: opencode-plugin@2"

// OpenCodePluginRelPath is the plugin's location under the user's home folder.
const OpenCodePluginRelPath = ".config/opencode/plugins/compound.ts"

// openCodePluginFile is the whole-file installer for OpenCode. The plugin uses the OpenCode 2.x
// definition shape (`export default { id, setup }`): it starts the session briefing on
// session.created, adds it and the per-prompt context to the system prompt through the session
// `prompt` and `context` hooks, and records tool calls through the tool `execute.after` hook.
// OpenCode has no session-end callback, so no receipt binding exists.
// The copy that `bun adapters/opencode/install.ts` wrote before this marker existed is adopted
// as compound-owned, so the first `compound init` after an upgrade refreshes it in place.
func openCodePluginFile() ownedFile {
	return ownedFile{
		harness:       "opencode",
		marker:        OpenCodePluginMarker,
		legacyMarkers: []string{"// compound-owned: opencode-plugin@1"},
		source:        openCodePluginSource,
		legacyRevisions: []string{
			hookConfigRevision([]byte(strings.TrimPrefix(openCodePluginSource, OpenCodePluginMarker+"\n"))),
			"sha256:bf3dab3cf5abb303035f0b62b293bb81b754d81cea4d4503af9150fab8475ff4",
			"sha256:5a336fa53dbcb6a2e02622028c73d0c5f70a493012c62da6fc8c2e4a84e1f95a",
			"sha256:41a9a6304b51efbfef11b6a91a240424ab76486abdb1a34440ea9c20362182e8",
			"sha256:3be85a622d6a2d39a35db0ccd116292baf091b7a9a2b01089c2925b3728b9d38",
			"sha256:490d7393f2085217d7c485b59c30c7ca11e7d9888d655ec707ce926ff03fbd17",
		},
		bindings: []HookInstallBinding{
			{Event: "SessionStart", Matcher: "*", Command: "opencode plugin: session.created → compound hook session-start", Blocking: false},
			{Event: "UserPromptSubmit", Matcher: "*", Command: "opencode plugin: session prompt + context hooks → compound hook user-prompt-submit", Blocking: false},
			{Event: "PostToolUse", Matcher: "*", Command: "opencode plugin: tool execute.after hook → compound hook post-tool-use", Blocking: false},
		},
	}
}

// InstallOpenCodePlugin writes the plugin under baseDir (the user's home folder), with binary
// as the program's full path, or with check=true only reports. A foreign file fails closed.
func InstallOpenCodePlugin(baseDir, binary string, check bool) (HookInstallReport, error) {
	if strings.TrimSpace(baseDir) == "" {
		return HookInstallReport{Check: check, Scope: "global"}, fmt.Errorf("base dir required")
	}
	return openCodePluginFile().forBinary(binary).install(filepath.Join(baseDir, OpenCodePluginRelPath), check)
}
