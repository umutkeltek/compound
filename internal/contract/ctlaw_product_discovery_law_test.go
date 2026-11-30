package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/mem"
)

func TestLaw_ProductDiscovery_OnlyTrustedCanonicalContractBindsOwner(t *testing.T) {
	c := ctlawStart(t)
	home := c.dir()
	t.Setenv("COMPOUND_HOME", home)
	stem := fmt.Sprintf("fixture%d", c.rng.IntN(1000))
	slug := stem + "-alpha"
	own, compact := "product:"+stem+"_alpha", "product:"+stem+"alpha"
	twin, twinUpper, lookalike := "product:"+stem+"_beta", "product:"+strings.ToUpper(stem)+"_BETA", "product:"+stem+"-gamma"
	store, err := mem.Open(home)
	if err != nil {
		c.fail("open memory: %v", err)
	}
	promoteProductFenceCandidates(t, store, []mem.Candidate{
		productFenceCandidate(own, "fact", "own fixture", "product", "status", ""),
		productFenceCandidate(compact, "fact", "compact lookalike", "product", "status", ""),
		productFenceCandidate(twin, "lower_twin", "lower case twin", "product", "status", ""),
		productFenceCandidate(twinUpper, "upper_twin", "upper case twin", "product", "status", ""),
		productFenceCandidate(lookalike, "lookalike", "separator lookalike", "product", "status", ""),
	})
	view, err := store.CurrentView()
	if err != nil {
		c.fail("read memory snapshot: %v", err)
	}

	states := []string{"absent", "escaped", "invalid", "direct", "local-link", "nearest", "compact-only", "case-twin", "separator-lookalike", "untrusted"}
	for trial := 0; trial < c.cases(30); trial++ {
		state := states[trial%len(states)]
		parent := c.dir()
		root := filepath.Join(parent, fmt.Sprintf("repo%d", c.rng.IntN(50)))
		if state == "untrusted" {
			for dir := parent; ; dir = filepath.Dir(dir) {
				for _, marker := range []string{".git", repoMarker} {
					if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
						c.fail("trial %d: temporary folder %s sits under a repository marker", trial, dir)
					}
				}
				if filepath.Dir(dir) == dir {
					break
				}
			}
		} else {
			writeProductProjectContract(t, parent, slug)
		}
		child := root
		for depth := range 1 + c.rng.IntN(3) {
			child = filepath.Join(child, fmt.Sprintf("nested%d", depth))
		}
		if err := os.MkdirAll(child, 0o755); err != nil {
			c.fail("make nested workspace: %v", err)
		}
		switch marker := trial / len(states) % 3; {
		case state == "untrusted":
		case marker == 0:
			markProductTestRepo(t, root)
		case marker == 1:
			c.write(filepath.Join(root, ".git"), "gitdir: ../fixture-worktrees/product\n")
		default:
			c.write(filepath.Join(root, repoMarker), "schema_version: 1\nkind: product\n")
		}
		link := func(target, path string) {
			if err := os.Symlink(target, path); err != nil {
				c.fail("make fixture symlink: %v", err)
			}
		}
		project := filepath.Join(root, "project.yaml")
		writeProject := func(path, projectSlug string) {
			c.write(path, fmt.Sprintf("schema_version: 1\nproject:\n  slug: %s\n  name: %s\n  aliases: [%s]\nsource:\n  authority:\n    path: %s\n    repo: https://example.invalid/%s\n", projectSlug, slug, slug, root, slug))
		}

		wantStatus, wantEntity := "resolved", own
		switch state {
		case "absent":
			wantStatus, wantEntity = "contract-absent", ""
		case "escaped":
			link(filepath.Join(parent, "project.yaml"), project)
			wantStatus, wantEntity = "contract-invalid", ""
		case "invalid":
			writeProject(project, slug)
			c.write(filepath.Join(child, "project.yaml"), "project: [invalid")
			wantStatus, wantEntity = "contract-invalid", ""
		case "direct":
			writeProject(project, slug)
		case "local-link":
			target := filepath.Join(root, "metadata", "project.yaml")
			writeProject(target, slug)
			link(target, project)
		case "nearest":
			writeProject(project, stem+"alpha")
			writeProject(filepath.Join(child, "project.yaml"), slug)
		case "compact-only":
			writeProject(project, stem+"-al-pha")
			wantStatus, wantEntity = "unresolved", ""
		case "case-twin":
			writeProject(project, stem+"-beta")
			wantStatus, wantEntity = "ambiguous", ""
		case "separator-lookalike":
			writeProject(project, stem+"-gamma")
			wantStatus, wantEntity = "unresolved", ""
		case "untrusted":
			writeProject(project, slug)
			wantStatus, wantEntity = "contract-untrusted", ""
		}
		cwd := child
		if trial%2 == 1 {
			cwd = filepath.Join(parent, "workspace-link")
			link(child, cwd)
		}
		fence := resolveProductRecallFence(Input{RepoKind: " Product ", Cwd: cwd}, view)
		if !fence.Required || fence.Status != wantStatus || fence.Entity != wantEntity {
			c.fail("trial %d (%s): required=%t status=%q owner=%q, want required, %q, %q", trial, state, fence.Required, fence.Status, fence.Entity, wantStatus, wantEntity)
		}
	}
}
