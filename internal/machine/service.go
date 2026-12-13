package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/finding"
	"compound/internal/work"
)

type HTTPModelClient struct {
	Client *http.Client
}

func (c HTTPModelClient) do(ctx context.Context, server ModelServer, method, path string, body any) (*http.Response, error) {
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(server.BaseURL, "/")+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if server.KeyFile != "" {
		key, err := os.ReadFile(expandHome(server.KeyFile))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(key)))
	}
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return client.Do(req)
}

func (c HTTPModelClient) Loaded(ctx context.Context, server ModelServer) ([]string, error) {
	resp, err := c.do(ctx, server, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s /models: %s", server.Name, resp.Status)
	}
	var doc struct {
		Data []struct {
			ID     string `json:"id"`
			Status struct {
				Value string `json:"value"`
			} `json:"status"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, err
	}
	var loaded []string
	for _, m := range doc.Data {
		if m.Status.Value == "loaded" {
			loaded = append(loaded, m.ID)
		}
	}
	return loaded, nil
}

func (c HTTPModelClient) Unload(ctx context.Context, server ModelServer, model string) error {
	resp, err := c.do(ctx, server, http.MethodPost, "/models/unload", map[string]string{"model": model})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s unload %s: %s", server.Name, model, resp.Status)
	}
	return nil
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, path[2:])
		}
	}
	return path
}

type Service struct {
	Home   string
	Probe  Probe
	Limits Limits
	Models ModelClient
	Exec   Executor
	Now    func() time.Time
	Sleep  func(time.Duration)
}

func NewService(home string) (Service, error) {
	limits, err := LoadLimits(home)
	if err != nil {
		return Service{}, err
	}
	models := HTTPModelClient{}
	return Service{Home: home, Limits: limits, Models: models,
		Probe: Probe{LocksDir: limits.LocksDir, DataVolume: limits.DataVolume, Services: limits.serviceNames()},
		Exec:  CommandExecutor{Models: models, Limits: limits}}, nil
}

func (svc Service) now() time.Time {
	if svc.Now != nil {
		return svc.Now()
	}
	return time.Now()
}

func (svc Service) sleep(d time.Duration) {
	if svc.Sleep != nil {
		svc.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (svc Service) Observe(ctx context.Context) (Sample, Reading, State, error) {
	probe := svc.Probe
	if probe.Now == nil {
		probe.Now = svc.Now
	}
	s := probe.Sample(ctx)
	r := Assess(s, svc.Limits)
	st, err := UpdateState(svc.Home, func(st *State) error {
		st.Observe(r, s, svc.Limits, svc.now())
		return nil
	})
	return s, r, st, err
}

func (svc Service) Admit(ctx context.Context, kind, holder, device string, wait time.Duration) (Decision, error) {
	if !validKind(kind) {
		return Decision{Kind: kind, Holder: holder, Why: fmt.Sprintf("unknown kind %q; use one of %s", kind, strings.Join(Kinds, ", "))},
			fmt.Errorf("unknown kind %q", kind)
	}
	deadline := svc.now().Add(wait)
	for {
		s := svc.Probe.withNow(svc.Now).Sample(ctx)
		r := Assess(s, svc.Limits)
		var d Decision
		_, err := UpdateState(svc.Home, func(st *State) error {
			now := svc.now()
			st.Observe(r, s, svc.Limits, now)
			d = Decide(kind, holder, device, s, r, *st, svc.Limits, now)
			if kind == "go-test" {
				d = placeGoTest(d, readFleet(svc.Home, now), st.LastAdmit)
			}
			return recordDecision(svc.Home, st, d)
		})
		if err != nil || d.Admit {
			return d, err
		}
		left := deadline.Sub(svc.now())
		if left <= 0 {
			return d, nil
		}
		pause := time.Duration(d.RetryAfterSeconds) * time.Second
		if pause <= 0 || pause > 60*time.Second {
			pause = 60 * time.Second
		}
		if pause > left {
			pause = left
		}
		select {
		case <-ctx.Done():
			return d, ctx.Err()
		default:
		}
		svc.sleep(pause)
	}
}

func (p Probe) withNow(now func() time.Time) Probe {
	if p.Now == nil {
		p.Now = now
	}
	return p
}

type ContainReport struct {
	FleetError string    `json:"fleet_error,omitempty"`
	State      State     `json:"state"`
	Reading    Reading   `json:"reading"`
	Sample     Sample    `json:"sample"`
	Steps      []Step    `json:"steps"`
	HeldBack   []string  `json:"held_back,omitempty"`
	Applied    bool      `json:"applied"`
	Outcomes   []Outcome `json:"outcomes,omitempty"`
	Closed     *Incident `json:"closed_incident,omitempty"`
}

func (svc Service) Contain(ctx context.Context, apply bool, workID string) (ContainReport, error) {
	s, r, st, err := svc.Observe(ctx)
	if err != nil {
		return ContainReport{}, err
	}
	report := ContainReport{State: st, Reading: r, Sample: s, Applied: apply}
	report.Steps = Plan(ctx, s, r, st, svc.Limits, svc.Models, svc.now())
	report.HeldBack = HeldBack(s, st, svc.Limits)
	if !apply {
		return report, nil
	}
	if err := refreshFleet(ctx, svc.Home, svc.now()); err != nil {
		report.FleetError = err.Error()
	}
	if len(report.Steps) > 0 {
		report.Outcomes, err = Apply(ctx, svc.Home, workID, report.Steps, svc.Exec, svc.now)
		if err != nil {
			return report, err
		}
	}
	var closed *Incident
	st, err = UpdateState(svc.Home, func(st *State) error {
		now := svc.now()
		byPID := map[string]Process{}
		for _, p := range s.Processes {
			byPID[strconv.Itoa(p.PID)] = p
		}
		for _, o := range report.Outcomes {
			if o.Step.Action == ActionServiceRestart && o.Result != "refused_by_policy" {
				st.Restarted[o.Step.Target] = o.At
			}
			if o.Result != "done" {
				continue
			}
			switch o.Step.Action {
			case ActionProcessBackground:
				if p, ok := byPID[o.Step.Target]; ok {
					st.Demoted[o.Step.Target] = p.StartUnix(now)
				}
			case ActionSimulatorShutdown:
				delete(st.Undriven, o.Step.Target)
			}
			line := fmt.Sprintf("%s %s: %s", clock(o.At, "15:04"), words(o.Step.Action), o.Step.Label)
			if st.Incident != nil {
				st.Incident.Actions = append(st.Incident.Actions, line)
			} else if st.ClosedIncident != nil && st.ClosedIncident.ID != st.ReportedIncident {
				st.ClosedIncident.Actions = append(st.ClosedIncident.Actions, line)
			}
		}
		if st.Incident != nil {
			st.Incident.Kept = mergeStrings(st.Incident.Kept, report.HeldBack)
		}
		if st.ClosedIncident != nil && st.ClosedIncident.ID != st.ReportedIncident {
			copyIncident := *st.ClosedIncident
			closed = &copyIncident
			st.ReportedIncident = st.ClosedIncident.ID
		}
		return nil
	})
	report.State = st
	if err != nil {
		return report, err
	}
	if report.State, err = svc.heartbeat(workID, report.State); err != nil {
		return report, err
	}
	if closed != nil {
		report.Closed = closed
		if err := svc.reportIncident(workID, *closed); err != nil {
			return report, err
		}
	}
	return report, nil
}

const workHeartbeatEvery = 24 * time.Hour

func (svc Service) heartbeat(workID string, st State) (State, error) {
	now := svc.now()
	if !st.WorkHeartbeatAt.IsZero() && now.Sub(st.WorkHeartbeatAt) < workHeartbeatEvery {
		return st, nil
	}
	store, err := work.Open(svc.Home)
	if err != nil {
		return st, err
	}
	w, err := store.Get(workID)
	if err != nil {
		return st, fmt.Errorf("containment work %s: %w", workID, err)
	}
	switch w.State {
	case "claimed", "running", "verifying":
		if _, err := store.Advance(workID, work.AdvanceInput{To: w.State, Actor: w.Owner,
			Note: "standing containment tick is alive"}, now); err != nil {
			return st, fmt.Errorf("containment work %s heartbeat: %w", workID, err)
		}
	default:
		if w.State == "closed" || envelope.IsTerminalWorkState(w.State) {
			return st, fmt.Errorf("containment work %s is %s; receipts need an open work item", workID, w.State)
		}
	}
	return UpdateState(svc.Home, func(s *State) error {
		s.WorkHeartbeatAt = now
		return nil
	})
}

func (svc Service) reportIncident(workID string, inc Incident) error {
	if err := os.MkdirAll(filepath.Join(Dir(svc.Home), "incidents"), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(inc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(Dir(svc.Home), "incidents", inc.ID+".json"), append(data, '\n'), 0o600); err != nil {
		return err
	}
	_, err = finding.Record(svc.Home, finding.Finding{Topic: "machine-capacity", Body: IncidentStory(inc),
		ProducedBy: containActor, WorkID: workID, SourceClass: "evidence", Privacy: "private"}, svc.now())
	return err
}

func IncidentStory(inc Incident) string {
	var b strings.Builder
	dur := inc.EndedAt.Sub(inc.StartedAt).Round(time.Minute)
	fmt.Fprintf(&b, "Machine overload %s to %s (%s).\n\n", clock(inc.StartedAt, "2006-01-02 15:04"), clock(inc.EndedAt, "15:04"), dur)
	fmt.Fprintf(&b, "Worst point: load %.0f, swap %.1f GB, wired memory %.1f GB, %d simulators running", inc.PeakLoad, inc.PeakSwapGB, inc.PeakWired, inc.MaxSims)
	if inc.MinDiskGB >= 0 {
		fmt.Fprintf(&b, ", %.1f GB free on the internal disk", inc.MinDiskGB)
	}
	b.WriteString(".\n\nWhy it counted as overloaded:\n")
	for _, r := range inc.Reasons {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	if len(inc.Actions) == 0 {
		b.WriteString("\nNo containment step was needed or allowed.\n")
	} else {
		b.WriteString("\nWhat Compound did (each step has a receipt; rollback in the step):\n")
		for _, a := range inc.Actions {
			fmt.Fprintf(&b, "- %s\n", a)
		}
	}
	if len(inc.Kept) > 0 {
		b.WriteString("\nKept running because a job held them (never stopped by containment):\n")
		for _, k := range inc.Kept {
			fmt.Fprintf(&b, "- %s\n", k)
		}
	}
	fmt.Fprintf(&b, "\nNew heavy work asked to start %d time(s) during the overload and was told to wait.\n", inc.Refusals)
	return b.String()
}

func words(action string) string {
	return map[string]string{ActionSimulatorShutdown: "shut down", ActionHelperTerminate: "stopped orphan helper",
		ActionProcessBackground: "moved to background priority", ActionModelUnload: "unloaded",
		ActionServiceRestart: "restarted service"}[action]
}
