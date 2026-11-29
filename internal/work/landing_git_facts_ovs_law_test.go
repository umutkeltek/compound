package work

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func ovsLawRounds(t *testing.T, fallback int) int {
	t.Helper()
	raw := os.Getenv("COMPOUND_LAW_N")
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		t.Fatalf("COMPOUND_LAW_N must be positive, got %q", raw)
	}
	return n
}

func ovsGitRun(t *testing.T, repo, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

type ovsCommitGraphRepo struct {
	repo       string
	shas       []string
	referenced []bool
}

func ovsRandomCommitGraphRepo(t *testing.T, seed uint64, commits int) ovsCommitGraphRepo {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	ovsGitRun(t, repo, "", "init", "-q")
	var stream strings.Builder
	for i := 0; i < commits; i++ {
		fmt.Fprintf(&stream, "commit refs/ovs/c%d\nmark :%d\n", i, i+1)
		fmt.Fprintf(&stream, "committer Example <example@example.com> %d +0000\n", 1700000000+rng.IntN(100000))
		message := fmt.Sprintf("c%d", i)
		fmt.Fprintf(&stream, "data %d\n%s\n", len(message), message)
		if i > 0 && rng.IntN(8) != 0 {
			parents := 1 + rng.IntN(3)
			if rng.IntN(4) == 0 {
				parents = 1
			}
			seen := map[int]bool{}
			for k := 0; k < parents; k++ {
				p := rng.IntN(i)
				if seen[p] {
					continue
				}
				seen[p] = true
				if k == 0 {
					fmt.Fprintf(&stream, "from :%d\n", p+1)
				} else {
					fmt.Fprintf(&stream, "merge :%d\n", p+1)
				}
			}
		}
		stream.WriteString("\n")
	}
	marks := filepath.Join(t.TempDir(), "marks")
	ovsGitRun(t, repo, stream.String(), "fast-import", "--quiet", "--export-marks="+marks)
	raw, err := os.ReadFile(marks)
	if err != nil {
		t.Fatal(err)
	}
	graph := ovsCommitGraphRepo{repo: repo, shas: make([]string, commits), referenced: make([]bool, commits)}
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		mark, err := strconv.Atoi(strings.TrimPrefix(fields[0], ":"))
		if err != nil {
			t.Fatal(err)
		}
		graph.shas[mark-1] = fields[1]
	}
	var refs strings.Builder
	for i := 0; i < commits; i++ {
		if rng.IntN(2) == 0 {
			fmt.Fprintf(&refs, "create refs/heads/b%d %s\n", i, graph.shas[i])
		}
		fmt.Fprintf(&refs, "delete refs/ovs/c%d\n", i)
	}
	ovsGitRun(t, repo, refs.String(), "update-ref", "--stdin")
	reachable := ovsGitRun(t, repo, "", "rev-list", "--all")
	inGraph := map[string]bool{}
	for _, sha := range strings.Fields(reachable) {
		inGraph[sha] = true
	}
	for i, sha := range graph.shas {
		graph.referenced[i] = inGraph[sha]
	}
	return graph
}

func TestLaw_LandingAncestry_GraphAnswerEqualsGit(t *testing.T) {
	rounds := ovsLawRounds(t, 2)
	for round := 0; round < rounds; round++ {
		seed := uint64(20261129 + round)
		const commits = 13
		fixture := ovsRandomCommitGraphRepo(t, seed, commits)
		facts := newLandingGitFacts()
		fallbacks := 0
		answeredTrue, answeredFalse := 0, 0
		for i, ancestor := range fixture.shas {
			for j, descendant := range fixture.shas {
				got, gotErr := facts.isAncestor(fixture.repo, ancestor, descendant)
				want, wantErr := landingIsAncestor(fixture.repo, ancestor, descendant)
				if (gotErr != nil) != (wantErr != nil) || got != want {
					t.Fatalf("seed %d: isAncestor(c%d, c%d) session=(%v, %v) git=(%v, %v)", seed, i, j, got, gotErr, want, wantErr)
				}
				if !fixture.referenced[i] || !fixture.referenced[j] {
					fallbacks++
				} else if got {
					answeredTrue++
				} else {
					answeredFalse++
				}
			}
		}
		if reads := facts.readCount(landingReadCommitGraph); reads != 1 {
			t.Fatalf("seed %d: commit graph reads = %d, want 1", seed, reads)
		}
		if reads := facts.readCount(landingReadAncestry); reads != fallbacks {
			t.Fatalf("seed %d: ancestry git reads = %d, want %d (only commits missing from the graph)", seed, reads, fallbacks)
		}
		if answeredTrue == 0 || answeredFalse == 0 {
			t.Fatalf("seed %d: generated graph answered true=%d false=%d from memory; the law needs both", seed, answeredTrue, answeredFalse)
		}

		base := fixture.shas[0]
		emptyTree := ovsGitRun(t, fixture.repo, "", "mktree")
		late := ovsGitRun(t, fixture.repo, "", "commit-tree", "-p", base, "-m", "late", emptyTree)
		ovsGitRun(t, fixture.repo, "", "update-ref", "refs/heads/late", late)
		missing := strings.Repeat("0", len(base))
		before := facts.readCount(landingReadAncestry)
		for _, pair := range [][2]string{{base, late}, {late, base}, {late, late}, {missing, base}, {base, missing}} {
			got, gotErr := facts.isAncestor(fixture.repo, pair[0], pair[1])
			want, wantErr := landingIsAncestor(fixture.repo, pair[0], pair[1])
			if (gotErr != nil) != (wantErr != nil) || got != want {
				t.Fatalf("seed %d: commit missing from the graph %s -> %s: session=(%v, %v) git=(%v, %v)", seed, pair[0], pair[1], got, gotErr, want, wantErr)
			}
		}
		if got := facts.readCount(landingReadAncestry) - before; got != 5 {
			t.Fatalf("seed %d: commits missing from the graph must fall back to git: %d fallback reads, want 5", seed, got)
		}
		if reads := facts.readCount(landingReadCommitGraph); reads != 1 {
			t.Fatalf("seed %d: commit graph reread inside one request: %d reads", seed, reads)
		}
	}
}

func ovsLandingAncestryReadsForRows(t *testing.T, rows int) (ancestry, graph int) {
	t.Helper()
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	repo, base := sharedLandingBaseRepo(t)
	tips := make([]string, 0, rows)
	for i := 0; i < rows; i++ {
		branch := fmt.Sprintf("ovs-feature-%d", i)
		landingGit(t, repo, "switch", "-c", branch, base)
		writeLandingFile(t, filepath.Join(repo, branch+".txt"), "feature\n")
		landingGit(t, repo, "add", branch+".txt")
		landingGit(t, repo, "commit", "-m", branch)
		tips = append(tips, landingGitOutput(t, repo, "rev-parse", "HEAD"))
	}
	landingGit(t, repo, "switch", "main")
	writeLandingFile(t, filepath.Join(repo, "ovs-main-moved.txt"), "main moved\n")
	landingGit(t, repo, "add", "ovs-main-moved.txt")
	landingGit(t, repo, "commit", "-m", "main moved")
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared := newLandingGitFacts()
	for i, tip := range tips {
		w := landingDeliveryWork(t, store, localGitDelivery(repo, base), fmt.Sprintf("ovs tip %d", i), tip, now)
		report, err := store.evaluateLandCheckWithFacts(w, LandCheckOptions{CandidateTipSHA: tip}, now.Add(10*time.Minute), shared)
		if err != nil {
			t.Fatalf("evaluate row %d: %v", i, err)
		}
		fresh, err := store.evaluateLandCheckWithFacts(w, LandCheckOptions{CandidateTipSHA: tip}, now.Add(10*time.Minute), nil)
		if err != nil {
			t.Fatalf("evaluate row %d fresh: %v", i, err)
		}
		if report.Status != fresh.Status || report.ExpectedBaseAncestorOfCandidate != fresh.ExpectedBaseAncestorOfCandidate ||
			report.CandidateContainedInTarget != fresh.CandidateContainedInTarget || report.TargetAncestorOfCandidate != fresh.TargetAncestorOfCandidate {
			t.Fatalf("row %d: shared session verdict %+v differs from a fresh git read %+v", i, report, fresh)
		}
	}
	return shared.readCount(landingReadAncestry), shared.readCount(landingReadCommitGraph)
}

func TestLaw_LandingAncestry_GitReadsDoNotGrowWithRows(t *testing.T) {
	if testing.Short() {
		t.Skip("fsync-heavy: skipped in -short mode")
	}
	fewAncestry, fewGraph := ovsLandingAncestryReadsForRows(t, 1)
	manyAncestry, manyGraph := ovsLandingAncestryReadsForRows(t, 3)
	if fewAncestry != 0 || manyAncestry != 0 {
		t.Fatalf("ancestry git processes: 1 row=%d, 3 rows=%d; want 0 for both (answered from the commit graph)", fewAncestry, manyAncestry)
	}
	if fewGraph != 1 || manyGraph != 1 {
		t.Fatalf("commit graph reads: 1 row=%d, 3 rows=%d; want exactly 1 per repository per request", fewGraph, manyGraph)
	}
}
