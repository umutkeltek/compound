package home

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaw_HomeResolution_OnlyExplicitInputsOverrideGlobal(t *testing.T) {
	rng, trials := hmlawTrials(t, 48)
	root := hmlawTemp(t)
	global := filepath.Join(root, "global")
	workspace := filepath.Join(root, "workspace")
	parentMarker := filepath.Join(workspace, ".compound")
	child := filepath.Join(workspace, "child")
	childMarker := filepath.Join(child, ".compound")
	for _, marker := range []string{parentMarker, childMarker} {
		hmlawOK(t, os.MkdirAll(marker, 0o700))
		hmlawOK(t, os.WriteFile(filepath.Join(marker, ManifestName), []byte("schema_version: compound.home.v0.1\nhome_kind: local\n"), 0o600))
	}
	t.Chdir(child)
	t.Setenv("HOME", global)
	if got := DiscoverAncestorHome(); got != childMarker {
		t.Fatalf("fixture does not expose the nearest local marker: %q", got)
	}
	type choice struct {
		input string
		path  string
	}
	choices := []choice{
		{}, {" \t", ""},
		{" choice/../selected/ ", filepath.Join(child, "selected")},
		{"Selected", filepath.Join(child, "Selected")},
		{parentMarker, parentMarker},
		{childMarker + "/", childMarker},
	}
	for i := range trials {
		flag, environment := rng.IntN(len(choices)), rng.IntN(len(choices))
		if i < len(choices)*len(choices) {
			flag, environment = i/len(choices), i%len(choices)
		}
		t.Setenv("COMPOUND_HOME", choices[environment].input)
		want := Resolution{Path: filepath.Join(global, ".compound"), Source: ResolutionSourceGlobalDefault}
		if path := choices[environment].path; path != "" {
			want = Resolution{Path: path, Source: ResolutionSourceEnvironment}
		}
		if path := choices[flag].path; path != "" {
			want = Resolution{Path: path, Source: ResolutionSourceFlag}
		}
		for range 2 {
			got, err := ResolveHome(choices[flag].input)
			if err != nil || got != want {
				hmlawFail(t, i, "flag=%q env=%q resolved to %v (%v), want %v", choices[flag].input, choices[environment].input, got, err, want)
			}
		}
		if got := os.Getenv("COMPOUND_HOME"); got != choices[environment].input {
			hmlawFail(t, i, "resolution rewrote the environment to %q", got)
		}
	}
}

func TestLaw_HomeManifest_IncompatibleIdentityRefusesMutationWithoutWrites(t *testing.T) {
	rng, trials := hmlawTrials(t, 36)
	root := hmlawTemp(t)
	homePath := filepath.Join(root, "home")
	t.Setenv("COMPOUND_HOME", homePath)
	hmlawOK(t, os.Mkdir(homePath, 0o700))
	path := filepath.Join(homePath, ManifestName)
	schema := []string{"compound.home.v0.1", "", " ", "compound.home.v0.1 ", "COMPOUND.home.v0.1", "compound.home.v0.2"}
	kind := []string{"compound_home", "", " ", "compound_home ", "Compound_home"}
	profiles := []string{"local", " test ", "", " \t", "new-profile"}
	extras := []string{"", "created_at: x\n", "future_identity: x\n", "---\nschema_version: compound.home.v0.1\n", "Kind: compound_home\n"}
	for i := range trials {
		version, identity, profile, extra := rng.IntN(len(schema)), rng.IntN(len(kind)), rng.IntN(len(profiles)), rng.IntN(len(extras))
		base := len(schema) + len(kind) + len(profiles)
		switch {
		case i < len(schema):
			version, identity, profile, extra = i, 0, 0, 0
		case i < len(schema)+len(kind):
			version, identity, profile, extra = 0, i-len(schema), 0, 0
		case i < base:
			version, identity, profile, extra = 0, 0, i-len(schema)-len(kind), 0
		case i < base+len(extras):
			version, identity, profile, extra = 0, 0, 0, i-base
		}
		missing := i == trials-1
		body := fmt.Sprintf("schema_version: %q\nkind: %q\nhome_kind: %q\n%s", schema[version], kind[identity], profiles[profile], extras[extra])
		if i == 6 {
			body = "schema_version: compound.home.v0.1\nhome_kind: local\n"
		}
		if missing {
			hmlawOK(t, os.Remove(path))
		} else {
			hmlawOK(t, os.WriteFile(path, []byte(body), 0o640))
		}
		want := !missing && (i == 6 || (version == 0 && identity <= 1 && strings.TrimSpace(profiles[profile]) != "" && extra <= 1))
		for range 2 {
			err := RequireMutationCompatible(homePath)
			if (err == nil) != want {
				hmlawFail(t, i, "manifest %q missing=%t admitted=%t, want %t: %v", body, missing, err == nil, want, err)
			}
			if !want {
				var compatibility *CompatibilityError
				if !errors.As(err, &compatibility) || compatibility.CompatibilitySurface() != "home_manifest" {
					hmlawFail(t, i, "refusal lacks manifest recovery identity: %v", err)
				}
			}
			entries, err := os.ReadDir(homePath)
			hmlawOK(t, err)
			if missing {
				if len(entries) != 0 {
					hmlawFail(t, i, "missing manifest check created %v", entries)
				}
				continue
			}
			got, err := os.ReadFile(path)
			hmlawOK(t, err)
			info, err := os.Stat(path)
			hmlawOK(t, err)
			if len(entries) != 1 || string(got) != body || info.Mode().Perm() != 0o640 {
				hmlawFail(t, i, "manifest admission changed bytes, mode, or directory entries")
			}
		}
	}
}
