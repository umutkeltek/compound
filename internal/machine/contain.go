package machine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/policy"
	"compound/internal/work"
)

const (
	ActionSimulatorShutdown = "simulator_shutdown"
	ActionHelperTerminate   = "helper_terminate"
	ActionProcessBackground = "process_background"
	ActionModelUnload       = "model_unload"
	ActionServiceRestart    = "service_restart"
	containCapability       = "machine.capacity.contain"
	containActor            = "compound.machine"
	containMutationClass    = "local_reversible"
	containReversibility    = "easy"
	maxStepsPerAction       = 8
)

type Step struct {
	Action   string   `json:"action"`
	Target   string   `json:"target"`
	Label    string   `json:"label"`
	Why      string   `json:"why"`
	Rollback string   `json:"rollback"`
	Command  []string `json:"command,omitempty"`
	Server   string   `json:"server,omitempty"`
	PID      int      `json:"pid,omitempty"`
}

type ModelClient interface {
	Loaded(ctx context.Context, server ModelServer) ([]string, error)
	Unload(ctx context.Context, server ModelServer, model string) error
}

var uuidRE = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)

func Plan(ctx context.Context, s Sample, r Reading, st State, l Limits, models ModelClient, now time.Time) []Step {
	var steps []Step
	for _, p := range s.Processes {
		if !nameIn(p.Name(), l.OrphanHelpers) || p.ElapsedSeconds < int64(l.HelperOrphanMinutes)*60 {
			continue
		}
		udid := uuidRE.FindString(p.Args)
		if udid == "" || s.Booted(udid) {
			continue
		}
		steps = append(steps, Step{Action: ActionHelperTerminate, Target: strconv.Itoa(p.PID),
			Label:    fmt.Sprintf("%s (pid %d)", p.Name(), p.PID),
			Why:      fmt.Sprintf("it serves simulator %s, which is not running, and has been alive %s", udid, age(p.ElapsedSeconds)),
			Rollback: "none needed; the tool starts a new helper when it next drives a simulator",
			Command:  []string{"kill", "-TERM", strconv.Itoa(p.PID)}})
	}
	steps = append(steps, serviceRestarts(s, st, l, now)...)
	pressured := st.Level != LevelOK && (st.Level == LevelOverloaded || st.Streak >= l.PressureTicks)
	planned := map[string]bool{}
	for _, sim := range s.Simulators {
		if sim.Held() || sim.Driven() {
			continue
		}
		since, ok := st.Undriven[sim.UDID]
		if !ok {
			continue
		}
		idle := now.Sub(since)
		why := ""
		switch {
		case idle >= time.Duration(l.IdleSimulatorMinutes)*time.Minute:
			why = fmt.Sprintf("no job has held or driven it for %s", idle.Round(time.Minute))
		case pressured && idle >= time.Duration(l.PressureSimulatorMinutes)*time.Minute:
			why = fmt.Sprintf("the machine is %s and no job has held or driven it for %s", st.Level, idle.Round(time.Minute))
		default:
			continue
		}
		planned[sim.UDID] = true
		steps = append(steps, shutdownStep(sim, why))
	}
	steps = append(steps, overloadShutdowns(s, r, st, l, planned)...)
	if st.Level != LevelOK && (r.Busy("cpu") || st.Level == LevelOverloaded) {
		var hogs []HogTrack
		for _, h := range st.Hogs {
			if h.Ticks >= l.HogTicks {
				hogs = append(hogs, h)
			}
		}
		sort.Slice(hogs, func(i, j int) bool { return hogs[i].PID < hogs[j].PID })
		byPID := map[int]Process{}
		for _, p := range s.Processes {
			byPID[p.PID] = p
		}
		uid := os.Getuid()
		for _, h := range hogs {
			p, ok := byPID[h.PID]
			if !ok || p.UID != uid || st.demoted(p, now) || !hogCandidate(p, l) || !sameStart(h.StartUnix, p.StartUnix(now)) {
				continue
			}
			steps = append(steps, Step{Action: ActionProcessBackground, Target: strconv.Itoa(p.PID),
				Label:    fmt.Sprintf("%s (pid %d)", p.Name(), p.PID),
				Why:      fmt.Sprintf("it has used about %.0f%% CPU for %d checks while the machine is %s", p.CPU, h.Ticks, st.Level),
				Rollback: fmt.Sprintf("taskpolicy -B -p %d", p.PID),
				Command:  []string{"taskpolicy", "-b", "-p", strconv.Itoa(p.PID)}})
		}
	}
	if models != nil && st.Level == LevelOverloaded && (st.Streak >= l.OverloadTicks || wiredOverloaded(r)) {
		for _, server := range l.ModelServers {
			loaded, err := models.Loaded(ctx, server)
			if err != nil {
				continue
			}
			for _, model := range loaded {
				if !nameIn(model, server.Unload) {
					continue
				}
				steps = append(steps, Step{Action: ActionModelUnload, Target: model, Server: server.Name,
					Label:    fmt.Sprintf("model %s on %s", model, server.Name),
					Why:      "the machine is overloaded and a loaded model holds memory that cannot be swapped",
					Rollback: "none needed; the model server loads it again on the next request once the machine has room"})
			}
		}
	}
	return capSteps(steps)
}

func sustainedOverload(st State, l Limits) bool {
	return st.Level == LevelOverloaded && st.Streak >= l.OverloadTicks
}

func overloadShutdowns(s Sample, r Reading, st State, l Limits, planned map[string]bool) []Step {
	if !sustainedOverload(st, l) {
		return nil
	}
	var rest []Simulator
	for _, sim := range s.Simulators {
		if !planned[sim.UDID] {
			rest = append(rest, sim)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].BootedSeconds > rest[j].BootedSeconds })
	harm := overloadedBeyondCPU(r)
	var steps []Step
	for i, sim := range rest {
		if i == 0 || sim.Held() || (sim.Driven() && !harm) {
			continue
		}
		owner := "no job held or drove it"
		if sim.Driven() {
			owner = "it was in use by " + strings.Join(sim.Drivers, ", ") + ", but " + strings.Join(harmReasons(r), "; ")
		}
		steps = append(steps, shutdownStep(sim, fmt.Sprintf("the machine has been overloaded for %d checks and only the oldest simulator, %s, keeps going; %s", st.Streak, rest[0].Name, owner)))
	}
	return steps
}

func HeldBack(s Sample, st State, l Limits) []string {
	if !sustainedOverload(st, l) {
		return nil
	}
	var out []string
	for _, sim := range s.Simulators {
		if sim.Held() {
			out = append(out, fmt.Sprintf("simulator %s, held by %s", sim.Name, sim.Holder))
		}
	}
	return out
}

func serviceRestarts(s Sample, st State, l Limits, now time.Time) []Step {
	var steps []Step
	for _, rule := range l.ServiceRestarts {
		p, ok := s.process(rule.Name)
		bytes, measured := s.Footprints[rule.Name]
		if !ok || !measured {
			continue
		}
		size := float64(bytes) / float64(gib)
		if size < rule.MaxGB {
			continue
		}
		if last, ok := st.Restarted[rule.Name]; ok && now.Sub(last) < time.Duration(rule.CooldownHours)*time.Hour {
			continue
		}
		why := ""
		switch {
		case rule.UrgentGB > 0 && size >= rule.UrgentGB:
			why = fmt.Sprintf("it holds %.1f GB of memory, past the %.0f GB that cannot wait (limit %.0f GB)", size, rule.UrgentGB, rule.MaxGB)
		case s.InputIdleSeconds >= int64(rule.QuietMinutes)*60:
			why = fmt.Sprintf("it holds %.1f GB of memory (limit %.0f GB) and nobody has used the Mac for %s", size, rule.MaxGB, age(s.InputIdleSeconds))
		default:
			continue
		}
		steps = append(steps, Step{Action: ActionServiceRestart, Target: rule.Name, PID: p.PID,
			Label:    fmt.Sprintf("%s (pid %d)", rule.Name, p.PID),
			Why:      why,
			Rollback: "none needed; macOS starts the service again by itself within seconds",
			Command:  append([]string{}, rule.Command...)})
	}
	return steps
}

func overloadedBeyondCPU(r Reading) bool { return len(harmReasons(r)) > 0 }

func harmReasons(r Reading) []string {
	var out []string
	for _, s := range r.Signals {
		if s.Dimension != "cpu" && s.Level == LevelOverloaded {
			out = append(out, s.Words)
		}
	}
	return out
}

func wiredOverloaded(r Reading) bool {
	for _, s := range r.Signals {
		if s.Name == "memory_wired" && s.Level == LevelOverloaded {
			return true
		}
	}
	return false
}

func shutdownStep(sim Simulator, why string) Step {
	return Step{Action: ActionSimulatorShutdown, Target: sim.UDID, Label: fmt.Sprintf("simulator %s", sim.Name), Why: why,
		Rollback: "xcrun simctl boot " + sim.UDID, Command: []string{"xcrun", "simctl", "shutdown", sim.UDID}}
}

func capSteps(steps []Step) []Step {
	count := map[string]int{}
	var out []Step
	for _, s := range steps {
		if count[s.Action] >= maxStepsPerAction {
			continue
		}
		count[s.Action]++
		out = append(out, s)
	}
	return out
}

type Outcome struct {
	Step       Step      `json:"step"`
	At         time.Time `json:"at"`
	Result     string    `json:"result"`
	Error      string    `json:"error,omitempty"`
	ActionID   string    `json:"action_intent_id,omitempty"`
	DecisionID string    `json:"policy_decision_id,omitempty"`
	Decision   string    `json:"policy_outcome,omitempty"`
	ReceiptID  string    `json:"receipt_id,omitempty"`
}

type Executor interface {
	Do(ctx context.Context, step Step) error
}

type CommandExecutor struct {
	Runner Runner
	Models ModelClient
	Limits Limits
	Wait   func(time.Duration)
}

func (e CommandExecutor) Do(ctx context.Context, step Step) error {
	if step.Action == ActionModelUnload {
		for _, server := range e.Limits.ModelServers {
			if server.Name == step.Server && e.Models != nil {
				return e.Models.Unload(ctx, server, step.Target)
			}
		}
		return fmt.Errorf("model server %q is not configured", step.Server)
	}
	if len(step.Command) == 0 {
		return fmt.Errorf("step %s has no command", step.Action)
	}
	runner := e.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	out, err := runner.Run(ctx, 60*time.Second, step.Command[0], step.Command[1:]...)
	if err != nil {
		return fmt.Errorf("%s: %w %s", strings.Join(step.Command, " "), err, strings.TrimSpace(out))
	}
	if step.Action == ActionServiceRestart {
		return e.cameBack(ctx, runner, step)
	}
	return nil
}

func (e CommandExecutor) cameBack(ctx context.Context, runner Runner, step Step) error {
	wait := e.Wait
	if wait == nil {
		wait = time.Sleep
	}
	for i := 0; i < 15; i++ {
		wait(2 * time.Second)
		out, _ := runner.Run(ctx, 10*time.Second, "pgrep", "-x", step.Target)
		for _, f := range strings.Fields(out) {
			if pid, err := strconv.Atoi(f); err == nil && pid != step.PID {
				return nil
			}
		}
	}
	return fmt.Errorf("%s did not come back with a new pid within 30s (old pid %d)", step.Target, step.PID)
}

func Apply(ctx context.Context, home, workID string, steps []Step, ex Executor, now func() time.Time) ([]Outcome, error) {
	if strings.TrimSpace(workID) == "" {
		return nil, fmt.Errorf("containment needs --work: every step is recorded against one work item")
	}
	if err := requireOpenWork(home, workID); err != nil {
		return nil, err
	}
	cfg, _, err := policy.LoadConfig(home)
	if err != nil {
		return nil, err
	}
	store, err := eventstore.Open(home)
	if err != nil {
		return nil, err
	}
	var outcomes []Outcome
	for _, step := range steps {
		at := now().UTC()
		intent := containIntent(workID, step, at)
		if err := intent.Validate(); err != nil {
			return outcomes, err
		}
		var decision envelope.PolicyDecision
		if halted, reason, err := policy.AutonomyHalted(home, intent.MutationClass); err != nil {
			return outcomes, err
		} else if halted {
			decision = policy.AutonomyHaltDecision(intent, reason, at)
		} else {
			decision = policy.Evaluate(intent, cfg, at)
		}
		if _, err := store.PutJSON(intent.ID, &intent, "  "); err != nil {
			return outcomes, err
		}
		if _, err := store.PutJSON(decision.ID, &decision, "  "); err != nil {
			return outcomes, err
		}
		o := Outcome{Step: step, At: at, ActionID: intent.ID, DecisionID: decision.ID, Decision: decision.Outcome}
		if !policy.Allowed(decision) {
			o.Result = "refused_by_policy"
			o.Error = strings.Join(decision.Reasons, "; ")
		} else if err := ex.Do(ctx, step); err != nil {
			o.Result, o.Error = "failed", err.Error()
		} else {
			o.Result = "done"
		}
		o.ReceiptID, err = recordContainStep(store, intent, o)
		if err != nil {
			return outcomes, err
		}
		if err := appendJSONL(filepath.Join(Dir(home), "actions.ndjson"), o); err != nil {
			return outcomes, err
		}
		outcomes = append(outcomes, o)
	}
	return outcomes, nil
}

func requireOpenWork(home, workID string) error {
	store, err := work.OpenReadOnly(home)
	if err != nil {
		return err
	}
	w, err := store.Get(workID)
	if err != nil {
		return fmt.Errorf("containment work %s: %w", workID, err)
	}
	if w.State == "closed" || envelope.IsTerminalWorkState(w.State) {
		return fmt.Errorf("containment work %s is %s; receipts need an open work item", workID, w.State)
	}
	return nil
}

func containIntent(workID string, step Step, at time.Time) envelope.ActionIntent {
	stamp := at.Format(time.RFC3339Nano)
	digest := sha256.Sum256([]byte(workID + "\x00" + step.Action + "\x00" + step.Target + "\x00" + stamp))
	kind := map[string]string{ActionSimulatorShutdown: "simulator", ActionHelperTerminate: "process",
		ActionProcessBackground: "process", ActionModelUnload: "model", ActionServiceRestart: "service"}[step.Action]
	return envelope.ActionIntent{
		Header: envelope.Header{SchemaVersion: envelope.SVActionIntent, ID: "act_" + hex.EncodeToString(digest[:8]), CreatedAt: stamp,
			Producer: envelope.Producer{Kind: "cli", Name: "compound"}, IDs: envelope.IDs{WorkID: workID},
			Authority: envelope.Authority{SourceClass: "runtime", Status: "current"}, Privacy: "private", Risk: "tier1",
			EvidenceRefs: []string{}, Uncertainty: envelope.Uncertainty{Level: "known"}},
		Actor: containActor, Capability: containCapability, Action: step.Action,
		Target:        envelope.ActionTarget{Kind: kind, ID: step.Target},
		MutationClass: containMutationClass, Reversibility: containReversibility, BlastRadius: "local",
		Preview:      step.Label + ": " + step.Why,
		RollbackPlan: step.Rollback,
	}
}

func recordContainStep(store *eventstore.Store, intent envelope.ActionIntent, o Outcome) (string, error) {
	now := o.At
	digest := sha256.Sum256([]byte(intent.ID + "\x00" + o.Result + "\x00" + now.Format(time.RFC3339Nano)))
	changed := o.Result == "done"
	move := "audit_only"
	if changed {
		move = "outward_delta"
	}
	summary := fmt.Sprintf("%s %s: %s (%s)", o.Step.Action, o.Step.Label, o.Result, o.Step.Why)
	if o.Error != "" {
		summary += "; " + o.Error
	}
	outcome := map[string]string{"done": "completed", "refused_by_policy": "blocked"}[o.Result]
	if outcome == "" {
		outcome = "failed"
	}
	receipt := envelope.Receipt{Header: intent.Header, Outcome: outcome, MoveType: move,
		StateDelta: envelope.StateDelta{Changed: changed, Summary: summary},
		Cost:       envelope.ReceiptCost{ModelCalls: []string{}, USDEstimated: intent.EstimatedCost.USD},
		Skills:     envelope.ReceiptSkills{Used: []string{intent.Capability}, Missed: []string{}, Candidate: []string{}, UsedDeclared: true},
		Memory:     envelope.ReceiptMemory{Candidates: []string{}, Promoted: []string{}, Parked: []string{}},
		Next:       envelope.ReceiptNext{SuggestedWork: []string{}}}
	receipt.SchemaVersion, receipt.ID, receipt.CreatedAt = envelope.SVReceipt, "rec_"+hex.EncodeToString(digest[:8]), now.Format(time.RFC3339Nano)
	if err := receipt.Validate(); err != nil {
		return "", err
	}
	transition := envelope.Transition{Header: intent.Header, BeforeRefs: []string{}, ActionRefs: []string{intent.ID}, AfterRefs: []string{receipt.ID},
		StateDelta: summary, Projections: envelope.Projections{Memory: []string{}, Skill: []string{}, Product: []string{}, Cost: []string{},
			Risk: []string{}, Taste: []string{}, Routing: []string{}, HumanAttention: []string{}}, SecondOrder: envelope.SecondOrder{FutureBehaviorChanged: false}}
	transition.SchemaVersion, transition.ID, transition.CreatedAt = envelope.SVTransition, "tr_"+hex.EncodeToString(digest[:8]), now.Format(time.RFC3339Nano)
	if err := transition.Validate(); err != nil {
		return "", err
	}
	if _, err := store.PutJSON(receipt.ID, &receipt, "  "); err != nil {
		return "", err
	}
	if _, err := store.PutJSON(transition.ID, &transition, "  "); err != nil {
		return receipt.ID, err
	}
	return receipt.ID, nil
}

func nameIn(name string, names []string) bool {
	for _, n := range names {
		if n != "" && name == n {
			return true
		}
	}
	return false
}

func age(seconds int64) string {
	return (time.Duration(seconds) * time.Second).Round(time.Minute).String()
}
