package skills

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

const (
	pluginRoot          = "../plugins/compound"
	pluginBundlesDir    = "bundles"
	pluginBundlesSync   = "COMPOUND_PLUGIN_BUNDLES_SYNC"
	pluginBundlesSyncMe = "COMPOUND_PLUGIN_BUNDLES_SYNC=1 go test ./skills -run 'TestPluginBundlesMatchTheSkillBundles$'"
)

func pluginBundleFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	root := filepath.Join(pluginRoot, pluginBundlesDir)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && p == root {
				return fs.SkipDir
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func offeredBundleFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, bundle := range OfferedBundles() {
		err := fs.WalkDir(BundleFiles(), bundle, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := fs.ReadFile(BundleFiles(), p)
			files[p] = data
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func syncPluginBundles(t *testing.T, want map[string][]byte) {
	t.Helper()
	root := filepath.Join(pluginRoot, pluginBundlesDir)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	for rel, data := range want {
		target := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if Executable(path.Base(rel)) {
			mode = 0o755
		}
		if err := os.WriteFile(target, data, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPluginBundlesMatchTheSkillBundles(t *testing.T) {
	want := offeredBundleFiles(t)
	if os.Getenv(pluginBundlesSync) == "1" {
		syncPluginBundles(t, want)
	}
	got := pluginBundleFiles(t)
	var problems []string
	for rel, data := range want {
		copied, ok := got[rel]
		switch {
		case !ok:
			problems = append(problems, "missing in the plugin: "+rel)
		case !bytes.Equal(copied, data):
			problems = append(problems, "differs from skills/"+rel+": plugins/compound/bundles/"+rel)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			problems = append(problems, "only in the plugin: plugins/compound/bundles/"+rel)
		}
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Fatalf("the plugin's copy of the skill bundles is out of date (%d file(s)). skills/ is the one source; copy it into the plugin with:\n  %s\n%s", len(problems), pluginBundlesSyncMe, strings.Join(problems, "\n"))
	}
}

func TestPluginOffersEveryUserBundleAndNoCeremony(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(pluginRoot, ".claude-plugin", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Name   string   `json:"name"`
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, entry := range manifest.Skills {
		rel := strings.TrimSuffix(strings.TrimPrefix(entry, "./"), "/")
		bundle, ok := strings.CutPrefix(rel, pluginBundlesDir+"/")
		if !ok || strings.Contains(bundle, "/") {
			t.Fatalf("plugin skills entry %q must name one folder under ./%s/", entry, pluginBundlesDir)
		}
		listed = append(listed, bundle)
	}
	offered := OfferedBundles()
	slices.Sort(listed)
	slices.Sort(offered)
	if manifest.Name != "compound" || !slices.Equal(listed, offered) {
		t.Fatalf("plugin %q lists skill bundles %v; it must list exactly what `compound skills` offers: %v", manifest.Name, listed, offered)
	}
	own, err := os.ReadDir(filepath.Join(pluginRoot, "skills"))
	if err != nil || len(own) != 1 || own[0].Name() != "compound-setup" {
		t.Fatalf("the plugin's own skills/ folder holds only compound-setup (it loads next to the listed bundles): %v %v", own, err)
	}
	setup, err := os.ReadFile(filepath.Join(pluginRoot, "skills", "compound-setup", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(setup), "---\nname: compound-setup\n") {
		t.Fatalf("compound-setup must be a skill named compound-setup: %v", err)
	}
	for _, ceremony := range []string{"compound-execute", "compound-land", "compound-verify", "extract-approach", "delete-comment", "corpus-audit", "memory-injection-rules"} {
		if slices.Contains(offered, ceremony) {
			t.Fatalf("ceremony %s must never be a user bundle", ceremony)
		}
	}
}
