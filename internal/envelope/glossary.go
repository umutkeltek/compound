package envelope

import "sort"

type PlainPlace struct {
	Name  string
	Plain string
}

var PlainPlaces = []PlainPlace{
	{
		Name:  "door",
		Plain: "Everything that enters — a task, an observation, a model's output — arrives as a typed envelope and is validated before it can matter.",
	},
	{
		Name:  "ledger",
		Plain: "Meaning lives in one adjudicated home: nothing becomes ambient truth without a recorded verdict, and supersession is a record, never a prose edit.",
	},
	{
		Name:  "edge",
		Plain: "Executors — models, harnesses, engines — are rented: they propose, extract, and execute, but never own truth, promotion, or policy.",
	},
	{
		Name:  "gate",
		Plain: "Every mutation asks policy first; destructive and irreversible actions stay with the human by construction.",
	},
	{
		Name:  "receipt",
		Plain: "After action, a receipt records what actually ran, and a transition records what it means for future behavior.",
	},
}

var MoveTypePlain = map[string]string{
	"outward_delta":        "Shipped a real product change — the outward-facing move.",
	"memory_delta":         "Wrote new memory the system can recall later.",
	"rule_delta":           "Changed a rule, contract, or doctrine the system follows.",
	"control_plane_repair": "Fixed the control plane itself — no product or memory change.",
	"audit_only":           "Recorded for the audit trail; no state moved.",
}

var MoveTypeLabel = map[string]string{
	"outward_delta":        "Outward delta",
	"memory_delta":         "Memory delta",
	"rule_delta":           "Rule delta",
	"control_plane_repair": "Control-plane repair",
	"audit_only":           "Audit only",
}

var TermPlain = map[string]string{
	"ContextPack":    "The briefing: what the agent is told, and what was left out.",
	"WorkEnvelope":   "The job: one stable identity for one unit of work.",
	"ActionIntent":   "The gate's input: what an executor wants to do and what it will cost.",
	"PolicyDecision": "The gate's answer: allow, deny, or hold.",
	"Receipt":        "Proof a job ran: what was touched, what it cost, what came out.",
	"Transition":     "The ledger entry: the system moved from state A to B because of this work.",
}

func PlainPlaceNames() []string {
	out := make([]string, 0, len(PlainPlaces))
	for _, p := range PlainPlaces {
		out = append(out, p.Name)
	}
	return out
}

func SortedMoveTypes() []string {
	out := make([]string, len(MoveTypes))
	copy(out, MoveTypes)
	sort.Strings(out)
	return out
}
