package routeevidence

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"compound/internal/envelope"
)

const (
	CapabilityTaskClassifierSchemaVersion = "compound.capability_task_classifier.v0.1"
	CapabilityTaskClassifierAuthorityRef  = "contract://capability-task-classifier"
)

// TaskClassification is the deterministic task-to-route-class decision used
// before planning against the Compound-owned model-router authority.
type TaskClassification struct {
	SchemaVersion      string `json:"schema_version"`
	AuthorityRef       string `json:"authority_ref"`
	AuthorityRevision  string `json:"authority_revision"`
	RuleID             string `json:"rule_id"`
	CapabilityClass    string `json:"capability_class"`
	DeterministicFirst string `json:"deterministic_first"`
	EvaluationMethod   string `json:"evaluation_method"`
}

type taskClassificationRule struct {
	id                 string
	capabilityClass    string
	pattern            *regexp.Regexp
	deterministicFirst string
	evaluationMethod   string
}

var taskClassificationRules = []taskClassificationRule{
	taskRule("mechanical-edit", "mechanical-edit", `\b(format|rename|move|bulk|mechanical|lint|cleanup|codemod)\b`, "formatter/linter/codemod/script first", "diff + formatter/test output"),
	taskRule("tests-from-spec", "tests-from-spec", `\b(test|tdd|spec|coverage|regression|fixture)\b`, "test runner first; LLM only drafts tests from explicit behavior", "failing-then-passing test evidence"),
	taskRule("localization", "localization", `\b(locali[sz]e|translate|locale|i18n|language)\b`, "string catalog/export tooling first", "spot check + UI length/meaning review"),
	taskRule("credential-certification", "certify", `\b(invalid_grant|auth lanes?|gog auth|auth doctor|oauth refresh|refresh .*oauth|refresh token|expired credential|revoked credential|credential (repair|recovery|refresh)|re-?auth|force-consent)\b`, "doctor/auth CLI first; user consent gates persistent auth changes", "doctor output + prompt/receipt evidence"),
	taskRule("compound-control-plane", "plan-decompose", `\b(compound|context[- ]pack(?:et)?|capability/context|adaptive capability (?:os|runtime)|capability runtime|capability loop|context packet loop)\b`, "existing capability/context owners first, then bounded proof packet", "context packet + resolver acceptance + run receipt evidence"),
	taskRule("frontend-build", "build-implement", `\b(frontend|front end|ui|ux|interface|visual polish|visuals?|screenshots?|image generation|generate .*image|mockups?|store visuals?|app store .*screenshots?|product surface|make .*better|improve .*frontend|frontend .*generic)\b`, "capture current surface/screenshot or target component first; then visual audit or scoped implementation", "before/after screenshot, diff, and runtime/test evidence"),
	taskRule("spend-change", "certify", `\b(bids?|bidding|budgets?|ad spend|apple search ads|apple ads|search ads|ad campaigns?|campaigns?|cpi|cpt|negative keywords?|refunds?|price changes?|(?:change|raise|lower|set|update|adjust) (?:the )?(?:\w+ )?prices?)\b`, "the spend gate first (ads_write.py check, spend guard); never a free model", "gate verdict + receipt + undo"),
	taskRule("distribution-direction", "plan-decompose", `\b(seo|aso|geo|distribution|store search|ai answers|keyword research)\b`, "tries.py board, then recipe distribution-director", "director orders in the Due list + per-channel recipe read-back"),
	taskRule("classify-extract", "classify-extract", `\b(extract|classify|cluster|tag|summari[sz]e|mine|ingest|parse|scrape|crawl|stats|metrics)\b`, "parser/API/CLI first; small model for bounded classification", "schema validation + sampled source checks"),
	taskRule("draft-prose", "draft-prose", `\b(copy|email|reply|reddit|post|metadata|sales|proposal|description|write|rewrite|marketing|draft|prose|headline|tagline|wording|blurb)\b`, "source facts + template/checklist first", "fact check + tone/approval gate"),
	taskRule("judge-critique", "judge-critique", `\b(review|audit|critique|evaluate|compare|score|risk|red.?team|decision)\b`, "existing checklist/eval first", "finding list with evidence; free lanes tripwire only"),
	taskRule("plan-decompose", "plan-decompose", `\b(plan|architecture|design|pipeline|roadmap|prioriti[sz]e|strategy|synthesis|system)\b`, "existing contract/registry first, then plan", "clear next packet + acceptance tests"),
	taskRule("release-certification", "certify", `\b(certify|ship|release|publish|validate|approval|qa|app store|production)\b`, "release/checklist/test gates first", "receipt + release gate evidence"),
	taskRule("build-implement", "build-implement", `\b(build|implement|fix|debug|feature|refactor|code|patch)\b`, "reproduce/run tests before LLM code work", "tests + diff + runtime verification"),
}

var defaultTaskClassificationRule = taskClassificationRule{
	id:                 "default-classify-extract",
	capabilityClass:    "classify-extract",
	deterministicFirst: "deterministic tool/script first",
	evaluationMethod:   "schema/sample validation",
}

var capabilityTaskClassifierRevision = taskClassifierRevision(taskClassificationRules, defaultTaskClassificationRule)

func taskRule(id, capabilityClass, pattern, deterministicFirst, evaluationMethod string) taskClassificationRule {
	return taskClassificationRule{
		id:                 id,
		capabilityClass:    capabilityClass,
		pattern:            regexp.MustCompile(`(?i)` + pattern),
		deterministicFirst: deterministicFirst,
		evaluationMethod:   evaluationMethod,
	}
}

// ClassifyCapabilityTask applies the first matching owned rule. The default is
// bounded classification/extraction, matching the prior compatibility surface.
func ClassifyCapabilityTask(task string) TaskClassification {
	task = strings.TrimSpace(task)
	for _, rule := range taskClassificationRules {
		if rule.pattern.MatchString(task) {
			return TaskClassification{
				SchemaVersion:      CapabilityTaskClassifierSchemaVersion,
				AuthorityRef:       CapabilityTaskClassifierAuthorityRef,
				AuthorityRevision:  capabilityTaskClassifierRevision,
				RuleID:             rule.id,
				CapabilityClass:    rule.capabilityClass,
				DeterministicFirst: rule.deterministicFirst,
				EvaluationMethod:   rule.evaluationMethod,
			}
		}
	}
	fallback := defaultTaskClassificationRule
	return TaskClassification{
		SchemaVersion:      CapabilityTaskClassifierSchemaVersion,
		AuthorityRef:       CapabilityTaskClassifierAuthorityRef,
		AuthorityRevision:  capabilityTaskClassifierRevision,
		RuleID:             fallback.id,
		CapabilityClass:    fallback.capabilityClass,
		DeterministicFirst: fallback.deterministicFirst,
		EvaluationMethod:   fallback.evaluationMethod,
	}
}

// KnownCapabilityClasses is the one vocabulary of capability classes a close may declare
// (work close --capability-class) and a posterior may be read for: every class the owned
// classifier rules (and their default) can emit, plus every routing_defaults class in homePath's
// model-capabilities manifest that has the Receipt capability_class shape (a dotted policy
// capability such as work.continue.unattended is not a task class and is left out). An empty
// homePath, or a home with no readable manifest, yields the classifier vocabulary alone. Sorted,
// deduplicated, and a fresh slice on every call.
func KnownCapabilityClasses(homePath string) []string {
	seen := map[string]bool{defaultTaskClassificationRule.capabilityClass: true}
	for _, rule := range taskClassificationRules {
		seen[rule.capabilityClass] = true
	}
	if strings.TrimSpace(homePath) != "" {
		if manifest, _, err := LoadModelCapabilitiesFromHome(homePath); err == nil {
			for class := range manifest.RoutingDefaults {
				if envelope.ValidCapabilityClassSlug(class) {
					seen[class] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for class := range seen {
		out = append(out, class)
	}
	sort.Strings(out)
	return out
}

// CheckKnownCapabilityClass refuses a class outside KnownCapabilityClasses, naming the flag, the
// bad value, and every valid class, so a typo never opens a silent new posterior cell.
func CheckKnownCapabilityClass(homePath, flagName, class string) error {
	known := KnownCapabilityClasses(homePath)
	if slices.Contains(known, class) {
		return nil
	}
	return fmt.Errorf("%s %q is not a known capability class; valid classes: %s", flagName, class, strings.Join(known, ", "))
}

func taskClassifierRevision(rules []taskClassificationRule, fallback taskClassificationRule) string {
	var contract strings.Builder
	contract.WriteString(CapabilityTaskClassifierSchemaVersion)
	contract.WriteByte('\n')
	for _, rule := range rules {
		fmt.Fprintf(&contract, "%s\x00%s\x00%s\x00%s\x00%s\n", rule.id, rule.capabilityClass, rule.pattern.String(), rule.deterministicFirst, rule.evaluationMethod)
	}
	fmt.Fprintf(&contract, "default\x00%s\x00%s\x00%s\x00%s\n", fallback.id, fallback.capabilityClass, fallback.deterministicFirst, fallback.evaluationMethod)
	sum := sha256.Sum256([]byte(contract.String()))
	return fmt.Sprintf("sha256:%x", sum)
}
