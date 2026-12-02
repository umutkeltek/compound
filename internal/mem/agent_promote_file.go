package mem

// agent_promote_file.go — the verdict file the agent promote door reads.
//
// The door promotes ONLY on evidence Compound reads itself: a verdict file
// that names the candidate and its current content hash, carries at least two
// promote verdicts at the bar from different canonical providers, each naming
// its model and the time it was made, and answers the contradiction question
// for every decision of his the candidate's statement matches.
//
// Free --judge flags are not evidence: an agent can type any provider string
// into them, and two spellings of one provider (zai, z.ai) used to count as
// two. The file is still agent-written, so a hand-written file with made-up
// verdicts passes THIS DOOR ONLY AS FAR AS IT IS AUDITABLE: the promote
// records the file's hash and the agent, and one command undoes it. The file
// check is a falsification gate, not proof the judges ran.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	// agentPromoteFileSchema is the verdict file schema version the door reads.
	agentPromoteFileSchema = 1
	// agentPromoteFileMaxBytes bounds one verdict file.
	agentPromoteFileMaxBytes = 64 << 10
	// agentPromoteFileHashKey stamps the verdict file's sha256 on the
	// promoted candidate and claim, so the decision can be audited later.
	agentPromoteFileHashKey = "agent_promote_file_sha256"
)

// agentPromoteVerdictFile is the on-disk verdict file shape. The nightly
// judge tool (agent_promote.py apply) writes it; the door reads it.
type agentPromoteVerdictFile struct {
	SchemaVersion    int                     `json:"schema_version"`
	Candidate        string                  `json:"candidate"`
	ContentSHA256    string                  `json:"content_sha256"`
	DecisionsChecked []string                `json:"decisions_checked"`
	Judges           []agentPromoteFileJudge `json:"judges"`
}

// agentPromoteFileJudge is one judge's answer in the file.
type agentPromoteFileJudge struct {
	Provider    string  `json:"provider"`
	Model       string  `json:"model"`
	Verdict     string  `json:"verdict"`
	Confidence  float64 `json:"confidence"`
	Contradicts string  `json:"contradicts"`
	At          string  `json:"at"`
}

// AgentPromoteContentHash is the hash the verdict file must carry for the
// candidate's CURRENT content: sha256 over the entity, predicate, object and
// claim type, one per line. The nightly judge tool computes the same value
// over the same four fields, so a verdict written for an older version of the
// candidate stops matching the moment the candidate's content changes.
func AgentPromoteContentHash(c Candidate) string {
	h := sha256.New()
	for _, field := range []string{c.Entity, c.Predicate, c.Object, c.ClaimType} {
		io.WriteString(h, field)
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// normalizeContradiction turns a judge's contradiction answer into either an
// empty string (checked, none named) or the named decision id.
func normalizeContradiction(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none", "no", "false", "null":
		return ""
	}
	return strings.TrimSpace(raw)
}

// LoadAgentPromoteVerdictFile reads and validates the verdict file for one
// candidate. It returns the parsed file, the file's sha256, the canonicalised
// judges (providers collapsed through the registry/alias table) and the first
// validation error. A file that fails validation refuses the promote and
// changes nothing.
func LoadAgentPromoteVerdictFile(home, ref, candID string, c Candidate) (*agentPromoteVerdictFile, string, []AgentJudge, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, "", nil, fmt.Errorf("agent promote needs --judges-ref <verdict file>; --judge flags alone are not evidence")
	}
	if len(ref) > agentPromoteRefMaxBytes {
		return nil, "", nil, fmt.Errorf("agent promote: judges ref longer than %d bytes", agentPromoteRefMaxBytes)
	}
	info, err := os.Stat(ref)
	if err != nil {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file %s: %w", ref, err)
	}
	if !info.Mode().IsRegular() {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file %s is not a regular file", ref)
	}
	if info.Size() > agentPromoteFileMaxBytes {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file %s is %d bytes, above the %d-byte limit", ref, info.Size(), agentPromoteFileMaxBytes)
	}
	data, err := os.ReadFile(ref)
	if err != nil {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file %s: %w", ref, err)
	}
	fileHash := sha256.Sum256(data)
	var file agentPromoteVerdictFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file %s is not valid JSON: %w", ref, err)
	}
	if file.SchemaVersion != agentPromoteFileSchema {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file schema_version %d, want %d (the judge tool writes %d)", file.SchemaVersion, agentPromoteFileSchema, agentPromoteFileSchema)
	}
	if file.Candidate != candID {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file names candidate %q, want %q", file.Candidate, candID)
	}
	if want := AgentPromoteContentHash(c); file.ContentSHA256 != want {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file content hash %s does not match the candidate's current content %s; the candidate changed since judging — re-judge it", file.ContentSHA256, want)
	}
	judges := make([]AgentJudge, 0, len(file.Judges))
	canonicalProviders := map[string]bool{}
	for i, judge := range file.Judges {
		if strings.TrimSpace(judge.Model) == "" {
			return nil, "", nil, fmt.Errorf("agent promote: verdict file judge %d names no model", i)
		}
		if !strings.EqualFold(strings.TrimSpace(judge.Verdict), "promote") {
			return nil, "", nil, fmt.Errorf("agent promote: verdict file judge %d verdict %q, want promote", i, judge.Verdict)
		}
		if judge.Confidence < AgentPromoteMinConfidence {
			return nil, "", nil, fmt.Errorf("agent promote: verdict file judge %d confidence %.2f, below the %.1f bar", i, judge.Confidence, AgentPromoteMinConfidence)
		}
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(judge.At)); err != nil {
			return nil, "", nil, fmt.Errorf("agent promote: verdict file judge %d has no RFC3339 time (at=%q)", i, judge.At)
		}
		provider, err := CanonicalJudgeProvider(home, judge.Provider, judge.Model)
		if err != nil {
			return nil, "", nil, err
		}
		if provider == "" {
			return nil, "", nil, fmt.Errorf("agent promote: verdict file judge %d names no provider", i)
		}
		canonicalProviders[provider] = true
		judges = append(judges, AgentJudge{Provider: provider, Model: strings.TrimSpace(judge.Model), Confidence: judge.Confidence})
	}
	if len(judges) < 2 {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file carries %d judge(s); the rule needs at least two", len(judges))
	}
	if len(canonicalProviders) < 2 {
		return nil, "", nil, fmt.Errorf("agent promote: verdict file judges collapse to %d provider(s) after canonicalisation (%s); the rule needs two DIFFERENT providers", len(canonicalProviders), strings.Join(sortedKeys(canonicalProviders), ", "))
	}
	return &file, hex.EncodeToString(fileHash[:]), judges, nil
}

// --- contradiction answers against his current decisions ---

// judgeTokens is the same tokenizer the orient brief uses to match memory
// (briefTokens in internal/contract): lowercase words of two or more letters
// or digits, common words dropped, simple plurals and verb endings folded.
// It is COPIED here because internal/contract imports mem (import cycle) and
// the other lane owns the brief's copy; keep both in step.
func judgeTokens(text string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	}) {
		if len(part) < 2 || judgeStopwords[part] {
			continue
		}
		out[judgeStem(part)] = true
	}
	return out
}

func judgeStem(word string) string {
	switch {
	case len(word) > 5 && strings.HasSuffix(word, "ies"):
		return word[:len(word)-3] + "y"
	case len(word) > 5 && strings.HasSuffix(word, "ing"):
		return word[:len(word)-3]
	case len(word) > 4 && strings.HasSuffix(word, "ed"):
		return strings.TrimSuffix(word[:len(word)-2], "e")
	case len(word) > 4 && strings.HasSuffix(word, "es") && !strings.HasSuffix(word, "ses"):
		return strings.TrimSuffix(word[:len(word)-1], "e")
	case len(word) > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss"):
		return strings.TrimSuffix(word[:len(word)-1], "e")
	}
	return strings.TrimSuffix(word, "e")
}

var judgeStopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "by": true, "do": true,
	"for": true, "from": true, "go": true, "he": true, "if": true, "in": true, "into": true, "is": true, "it": true,
	"its": true, "me": true, "my": true, "no": true, "not": true, "of": true, "on": true, "or": true, "so": true,
	"that": true, "the": true, "their": true, "then": true, "there": true, "these": true, "this": true, "to": true,
	"up": true, "us": true, "was": true, "we": true, "what": true, "when": true, "where": true, "which": true,
	"while": true, "who": true, "will": true, "with": true, "you": true, "your": true, "can": true, "could": true,
	"should": true, "would": true, "has": true, "have": true, "had": true, "but": true, "all": true, "any": true,
	"new": true, "next": true, "make": true, "check": true, "run": true, "runs": true, "use": true, "using": true,
	"one": true, "two": true, "get": true, "set": true, "via": true, "per": true, "about": true, "after": true,
	"before": true, "each": true, "every": true, "everything": true, "out": true, "over": true, "than": true,
	"them": true, "they": true, "our": true, "also": true, "only": true, "how": true, "why": true, "now": true,
	"operator": true, "means": true,
}

// agentPromoteRelevantDecisions returns the CURRENT decision claims whose text
// shares two or more words with the candidate's statement, best match first.
// This is the set the judge tool lists for the judges and the set the brief
// would serve as "His decision" for a task about the candidate; the door has
// no task, so the candidate's own statement is the query.
func agentPromoteRelevantDecisions(claims []Claim, c Candidate) []Claim {
	statement := judgeTokens(c.Entity + " " + c.Predicate + " " + c.Object)
	if len(statement) == 0 {
		return nil
	}
	type scored struct {
		claim  Claim
		shared int
	}
	var out []scored
	for _, claim := range claims {
		if claim.ClaimType != "decision" || strings.TrimSpace(claim.Object) == "" {
			continue
		}
		shared := 0
		for token := range judgeTokens(claim.Object) {
			if statement[token] {
				shared++
			}
		}
		if shared >= 2 {
			out = append(out, scored{claim: claim, shared: shared})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].shared != out[j].shared {
			return out[i].shared > out[j].shared
		}
		if out[i].claim.Seq != out[j].claim.Seq {
			return out[i].claim.Seq > out[j].claim.Seq
		}
		return out[i].claim.ID < out[j].claim.ID
	})
	claims = make([]Claim, 0, len(out))
	for _, entry := range out {
		claims = append(claims, entry.claim)
	}
	return claims
}

// agentPromoteContradictionReason checks the verdict file against the
// candidate's current relevant decisions and returns the park reason, or "".
// Two cheap refusals, no model call:
//   - the file carries no contradiction answer for a relevant decision (its id
//     is not in decisions_checked) — the judges never answered for it;
//   - a judge names a contradicted decision — the candidate contradicts one of
//     his rulings and must never become memory an agent is served.
func agentPromoteContradictionReason(claims []Claim, c Candidate, file *agentPromoteVerdictFile) string {
	checked := map[string]bool{}
	for _, id := range file.DecisionsChecked {
		checked[strings.TrimSpace(id)] = true
	}
	var missing []string
	for _, claim := range agentPromoteRelevantDecisions(claims, c) {
		id := DecisionCanonicalID(claim)
		if !checked[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Sprintf("the verdict file carries no contradiction answer for the user's decision(s) %s; re-judge the candidate with those decisions listed, or park it", strings.Join(missing, ", "))
	}
	var named []string
	seen := map[string]bool{}
	for _, judge := range file.Judges {
		if id := normalizeContradiction(judge.Contradicts); id != "" && !seen[id] {
			seen[id] = true
			named = append(named, id)
		}
	}
	if len(named) > 0 {
		sort.Strings(named)
		return fmt.Sprintf("judge(s) name contradicted decision(s): %s; parked for the next agent", strings.Join(named, ", "))
	}
	return ""
}
