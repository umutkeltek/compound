package tooldoor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/policy"
)

type imageCaller struct {
	calls atomic.Int32
}

func (c *imageCaller) Call(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, error) {
	return c.CallWithImages(ctx, server, tool, args, "")
}

func (c *imageCaller) CallWithImages(ctx context.Context, server, tool string, args json.RawMessage, imageDir string) (json.RawMessage, error) {
	c.calls.Add(1)
	if imageDir != "" {
		os.MkdirAll(imageDir, 0o700)
		os.WriteFile(filepath.Join(imageDir, "shot.png"), []byte("\x89PNG-fake"), 0o600)
		os.WriteFile(filepath.Join(imageDir, "notes.txt"), []byte("not a picture"), 0o600)
	}
	return json.RawMessage(`{"done":true}`), nil
}

func actPolicy() Policy {
	policy := testPolicy()
	policy.Act = []ActEntry{
		{Server: "analytics", Tools: []string{"delete_site"}, MutationClass: "external_side_effect", Capability: "analytics.site.write", Reason: "site admin"},
		{Server: "sim", Tools: []string{"*"}, Except: []string{"erase_all"}, MutationClass: "local_reversible", Capability: "simulator.control", Reason: "local simulator"},
		{Server: "sales-db", Tools: []string{"set-price"}, MutationClass: "financial", Capability: "store.price.write", Reason: "prices"},
	}
	return policy
}

func actCatalog() Catalog {
	catalog := testCatalog()
	catalog.Servers = append(catalog.Servers,
		Server{Name: "sim", Tools: []Tool{{Name: "screenshot"}, {Name: "tap"}, {Name: "erase_all"}}},
	)
	catalog.Servers[1].Tools = append(catalog.Servers[1].Tools, Tool{Name: "set-price"})
	return catalog
}

func allowAll(homePath string, intent envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error) {
	return envelope.PolicyDecision{Header: envelope.Header{ID: "pol_test"}, Outcome: "allow_with_obligations"}, nil
}

func holdAll(homePath string, intent envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error) {
	return envelope.PolicyDecision{Header: envelope.Header{ID: "pol_hold"}, Outcome: "hold", Reasons: []string{"no standing grant for " + intent.Capability}}, nil
}

func TestDecideCallReadBeatsActExceptWinsAndUnlistedIsRefused(t *testing.T) {
	policy := actPolicy()
	cases := map[string]string{
		"analytics/get_report":   "read",
		"analytics/delete_site":  "act",
		"sim/tap":                "act",
		"sim/erase_all":          "refused",
		"sales-db/list-api-keys": "refused",
		"sales-db/set-price":     "act",
		"other/anything":         "refused",
	}
	for key, want := range cases {
		parts := strings.SplitN(key, "/", 2)
		if got := policy.DecideCall(parts[0], parts[1]).Kind; got != want {
			t.Fatalf("DecideCall(%s) = %s, want %s", key, got, want)
		}
	}
	if policy.Decide("sim", "tap").Allowed {
		t.Fatal("an act entry must never make a tool read-only for scripts")
	}
}

func TestActEntriesNeedAClassACapabilityAndAReason(t *testing.T) {
	base := `{"schema":"compound.tool-door.policy.v1","read_only":[],"act":[%s]}`
	for _, bad := range []string{
		`{"server":"s","tools":["*"],"mutation_class":"read","capability":"c.d","reason":"r"}`,
		`{"server":"s","tools":["*"],"mutation_class":"local_reversible","capability":"","reason":"r"}`,
		`{"server":"s","tools":["*"],"mutation_class":"local_reversible","capability":"Bad Cap","reason":"r"}`,
		`{"server":"s","tools":["*"],"mutation_class":"local_reversible","capability":"c.d"}`,
		`{"server":"s","tools":["*"],"mutation_class":"local_reversible","capability":"c.d","reason":"r","reversibility":"maybe"}`,
		`{"server":"s","tools":["*"],"mutation_class":"local_reversible","capability":"c.d","reason":"r","timeout_seconds":100000}`,
		`{"server":"s","tools":["*"],"mutation_class":"local_reversible","capability":"c.d","reason":"r","timeout_seconds":1801}`,
		`{"server":"s","tools":[],"mutation_class":"local_reversible","capability":"c.d","reason":"r"}`,
	} {
		if _, err := ParsePolicy([]byte(strings.Replace(base, "%s", bad, 1))); err == nil {
			t.Fatalf("ParsePolicy accepted act entry %s", bad)
		}
	}
	good := `{"server":"s","tools":["*"],"except":["wipe"],"mutation_class":"local_reversible","capability":"sim.control","reason":"r","timeout_seconds":1800}`
	if _, err := ParsePolicy([]byte(strings.Replace(base, "%s", good, 1))); err != nil {
		t.Fatalf("valid act entry refused: %v", err)
	}
}

func callDoor(t *testing.T, caller Caller, evaluate PolicyEvaluator) *Door {
	t.Helper()
	return &Door{
		HomePath: t.TempDir(),
		Catalog:  actCatalog(),
		Policy:   LoadedPolicy{Policy: actPolicy(), Revision: "sha256:p", Present: true},
		Caller:   caller,
		Evaluate: evaluate,
	}
}

func TestCallRunsReadsAtOnceAndActsOnlyWhenPolicyAllows(t *testing.T) {
	caller := &imageCaller{}
	var evaluated atomic.Int32
	counting := func(homePath string, intent envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error) {
		evaluated.Add(1)
		return holdAll(homePath, intent, now)
	}
	door := callDoor(t, caller, counting)
	if _, err := door.Call(context.Background(), CallOptions{Server: "analytics", Tool: "get_report", Args: json.RawMessage(`{"site":"a"}`), Caller: "test"}); err != nil {
		t.Fatalf("read call refused: %v", err)
	}
	if evaluated.Load() != 0 || caller.calls.Load() != 1 {
		t.Fatalf("read call: evaluated %d, calls %d", evaluated.Load(), caller.calls.Load())
	}
	_, err := door.Call(context.Background(), CallOptions{Server: "analytics", Tool: "delete_site", Caller: "test"})
	if err == nil || !strings.Contains(err.Error(), "analytics.site.write") {
		t.Fatalf("held act call err = %v", err)
	}
	if caller.calls.Load() != 1 {
		t.Fatal("a held action reached the tool server")
	}
	for _, refused := range []CallOptions{
		{Server: "sim", Tool: "erase_all"},
		{Server: "sales-db", Tool: "list-api-keys"},
		{Server: "nope", Tool: "x"},
		{Server: "-x", Tool: "tap"},
		{Server: "sim", Tool: "tap", WorkID: "not-a-work"},
		{Server: "sim", Tool: "tap", Args: json.RawMessage(`[1]`)},
	} {
		if _, err := door.Call(context.Background(), refused); err == nil {
			t.Fatalf("call %+v was not refused", refused)
		}
	}
	if caller.calls.Load() != 1 {
		t.Fatalf("refused calls reached the server: %d", caller.calls.Load())
	}
	door.Evaluate = allowAll
	outcome, err := door.Call(context.Background(), CallOptions{Server: "sim", Tool: "screenshot", Args: json.RawMessage(`{"udid":"SECRET-UDID-5"}`), WorkID: "work_example", Caller: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Images) != 1 || outcome.Images[0].MimeType != "image/png" || string(outcome.Images[0].Data) != "\x89PNG-fake" {
		t.Fatalf("images = %+v", outcome.Images)
	}
	content := CallContent(outcome, nil)
	if len(content) != 2 || content[1].Type != "image" || content[1].MimeType != "image/png" || content[1].Data == "" {
		t.Fatalf("content = %+v", content)
	}
	records, _ := os.ReadFile(outcome.RecordPath)
	if strings.Contains(string(records), "SECRET-UDID-5") || strings.Contains(string(records), "PNG-fake") {
		t.Fatalf("call records carry content: %s", records)
	}
	lines := strings.Split(strings.TrimSpace(string(records)), "\n")
	var last CallRunRecord
	json.Unmarshal([]byte(lines[len(lines)-1]), &last)
	if last.Decision != decisionAllowed || last.Kind != "act" || last.PolicyDecision != "pol_test" || last.WorkID != "work_example" || last.Images != 1 || last.Capability != "simulator.control" {
		t.Fatalf("last record = %+v", last)
	}
	var held CallRunRecord
	json.Unmarshal([]byte(lines[1]), &held)
	if held.Decision != "held" || held.PolicyOutcome != "hold" {
		t.Fatalf("held record = %+v", held)
	}
}

func TestCallUsesTheRealPolicyEngineLocalAllowedOutwardAndMoneyHeld(t *testing.T) {
	caller := &imageCaller{}
	door := callDoor(t, caller, nil)
	if _, err := door.Call(context.Background(), CallOptions{Server: "sim", Tool: "tap", Caller: "test"}); err != nil {
		t.Fatalf("local_reversible action held by the default policy: %v", err)
	}
	for _, held := range []CallOptions{
		{Server: "analytics", Tool: "delete_site", Caller: "test"},
		{Server: "sales-db", Tool: "set-price", Caller: "test"},
	} {
		if _, err := door.Call(context.Background(), held); err == nil || !strings.Contains(err.Error(), "held by policy") {
			t.Fatalf("%s.%s without a standing grant: err = %v", held.Server, held.Tool, err)
		}
	}
	if caller.calls.Load() != 1 {
		t.Fatalf("server reached %d times, want only the local action", caller.calls.Load())
	}
}

func TestScriptsStillRefuseActingToolsEvenWhenListedToAct(t *testing.T) {
	caller := &fakeCaller{result: json.RawMessage(`1`)}
	gateway := &Gateway{Catalog: actCatalog(), Policy: actPolicy(), Caller: caller, MaxCalls: 5}
	if err := gateway.Start(); err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	status, _ := post(t, gateway, gateway.Token(), `{"server":"sim","tool":"tap","args":{}}`)
	if status != http.StatusForbidden || caller.calls.Load() != 0 {
		t.Fatalf("script reached an acting tool: status %d calls %d", status, caller.calls.Load())
	}
}

func TestCallRefusesWithoutPolicyAndWhenPolicyIsUnreadable(t *testing.T) {
	caller := &imageCaller{}
	door := callDoor(t, caller, func(string, envelope.ActionIntent, time.Time) (envelope.PolicyDecision, error) {
		return envelope.PolicyDecision{}, errors.New("broken policy file")
	})
	if _, err := door.Call(context.Background(), CallOptions{Server: "sim", Tool: "tap"}); err == nil || !strings.Contains(err.Error(), "refusing to act") {
		t.Fatalf("unreadable policy err = %v", err)
	}
	door.Policy = LoadedPolicy{Policy: Policy{Schema: PolicySchema}}
	if _, err := door.Call(context.Background(), CallOptions{Server: "analytics", Tool: "get_report"}); err == nil {
		t.Fatal("call without an imported policy must refuse")
	}
	if caller.calls.Load() != 0 {
		t.Fatal("refused call reached the server")
	}
}

func TestCallFillsTheGrantDestinationFromTheNamedArgument(t *testing.T) {
	caller := &imageCaller{}
	var seen []string
	capture := func(homePath string, intent envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error) {
		seen = append(seen, intent.Destination)
		return holdAll(homePath, intent, now)
	}
	door := callDoor(t, caller, capture)
	door.Policy.Policy.Act[0].DestinationArg = "site"
	door.Policy.Policy.Act[0].DestinationPre = "gsc-property:"
	door.Call(context.Background(), CallOptions{Server: "analytics", Tool: "delete_site", Args: json.RawMessage(`{"site":" sc-domain:a.example "}`)})
	door.Call(context.Background(), CallOptions{Server: "analytics", Tool: "delete_site", Args: json.RawMessage(`{"site":7}`)})
	door.Call(context.Background(), CallOptions{Server: "analytics", Tool: "delete_site"})
	if len(seen) != 3 || seen[0] != "gsc-property:sc-domain:a.example" || seen[1] != "" || seen[2] != "" {
		t.Fatalf("destinations = %q", seen)
	}
	bad := `{"schema":"compound.tool-door.policy.v1","read_only":[],"act":[{"server":"s","tools":["x"],"mutation_class":"local_reversible","capability":"c.d","reason":"r","destination_prefix":"p:"}]}`
	if _, err := ParsePolicy([]byte(bad)); err == nil {
		t.Fatal("destination_prefix without destination_arg accepted")
	}
}

func TestCallMatchesAOnePropertyGrantOnlyForTheNamedPropertyAndTool(t *testing.T) {
	now := time.Date(2026, 12, 4, 6, 0, 0, 0, time.UTC)
	cfg := policy.DefaultConfig()
	cfg.StandingGrants = []policy.StandingGrant{{
		ID:                   "grant_test_sitemap_a_example",
		Capability:           "search_console.sitemap.write",
		MutationClass:        "external_side_effect",
		ReversibilityCeiling: "reversible",
		BlastRadius:          "one_search_console_property",
		Destination:          "gsc-property:sc-domain:a.example",
		ExpiresAt:            now.Add(time.Hour).Format(time.RFC3339),
	}}
	var radii []string
	evaluate := func(homePath string, intent envelope.ActionIntent, at time.Time) (envelope.PolicyDecision, error) {
		radii = append(radii, intent.BlastRadius)
		return policy.Evaluate(intent, cfg, at), nil
	}
	caller := &imageCaller{}
	door := callDoor(t, caller, evaluate)
	door.Now = func() time.Time { return now }
	door.Catalog.Servers = append(door.Catalog.Servers, Server{Name: "google_search_console", Tools: []Tool{{Name: "submit_sitemap"}, {Name: "manage_sitemaps"}}})
	door.Policy.Policy.Act = append(door.Policy.Policy.Act,
		ActEntry{Server: "google_search_console", Tools: []string{"submit_sitemap"}, MutationClass: "external_side_effect", Capability: "search_console.sitemap.write", DestinationArg: "site_url", DestinationPre: "gsc-property:", BlastRadius: "one_search_console_property", Reason: "submit one sitemap to one property"},
		ActEntry{Server: "google_search_console", Tools: []string{"manage_sitemaps"}, MutationClass: "external_side_effect", Capability: "search_console.sitemap.write", DestinationArg: "site_url", DestinationPre: "gsc-property:", Reason: "other sitemap changes"},
	)
	submit := func(args string) CallOptions {
		return CallOptions{Server: "google_search_console", Tool: "submit_sitemap", Args: json.RawMessage(args), Caller: "test"}
	}
	granted := submit(`{"site_url":"sc-domain:a.example","sitemap_url":"https://a.example/sitemap.xml"}`)
	if _, err := door.Call(context.Background(), granted); err != nil {
		t.Fatalf("submit to the granted property held: %v", err)
	}
	if radii[0] != "one_search_console_property" {
		t.Fatalf("granted submit carried blast radius %q", radii[0])
	}
	cases := []struct {
		name   string
		call   CallOptions
		radius string
	}{
		{"submit to a property the grant does not name", submit(`{"site_url":"sc-domain:b.example","sitemap_url":"https://b.example/sitemap.xml"}`), "one_search_console_property"},
		{"submit to the URL-prefix property of the same host", submit(`{"site_url":"https://a.example/","sitemap_url":"https://a.example/sitemap.xml"}`), "one_search_console_property"},
		{"submit that names no property", submit(`{"sitemap_url":"https://a.example/sitemap.xml"}`), "external"},
		{"another sitemap write on the granted property", CallOptions{Server: "google_search_console", Tool: "manage_sitemaps", Args: json.RawMessage(`{"site_url":"sc-domain:a.example","action":"delete"}`), Caller: "test"}, "external"},
	}
	for _, held := range cases {
		if _, err := door.Call(context.Background(), held.call); err == nil || !strings.Contains(err.Error(), "held by policy") {
			t.Fatalf("%s: err = %v, want held by policy", held.name, err)
		}
		if got := radii[len(radii)-1]; got != held.radius {
			t.Fatalf("%s: blast radius %q, want %q", held.name, got, held.radius)
		}
	}
	door.Policy.Policy.Act[len(door.Policy.Policy.Act)-2].BlastRadius = ""
	before := len(radii)
	if _, err := door.Call(context.Background(), granted); err == nil || len(radii) != before+1 || radii[before] != "external" {
		t.Fatalf("submit through an entry without blast_radius: err = %v, radii %q", err, radii[before:])
	}
	if caller.calls.Load() != 1 {
		t.Fatalf("server reached %d times, want only the granted submit", caller.calls.Load())
	}
}

func TestActBlastRadiusIsOnlyTheOnePropertyRadiusOnAnExactOutwardEntry(t *testing.T) {
	entry := func(fields string) []byte {
		return []byte(`{"schema":"compound.tool-door.policy.v1","read_only":[],"act":[{"server":"s","capability":"c.d","reason":"r",` + fields + `}]}`)
	}
	property := `"destination_arg":"site_url","destination_prefix":"gsc-property:"`
	for _, bad := range []string{
		`"tools":["x"],"mutation_class":"external_side_effect","blast_radius":"one_search_console_property"`,
		`"tools":["x"],"mutation_class":"external_side_effect","destination_arg":"sitemap_url","destination_prefix":"gsc-property:","blast_radius":"one_search_console_property"`,
		`"tools":["x"],"mutation_class":"external_side_effect","destination_arg":"site_url","blast_radius":"one_search_console_property"`,
		`"tools":["x"],"mutation_class":"external_side_effect",` + property + `,"blast_radius":"one_app_version_metadata"`,
		`"tools":["x"],"mutation_class":"external_side_effect",` + property + `,"blast_radius":"local"`,
		`"tools":["x"],"mutation_class":"financial",` + property + `,"blast_radius":"one_search_console_property"`,
		`"tools":["x"],"mutation_class":"local_reversible",` + property + `,"blast_radius":"one_search_console_property"`,
		`"tools":["submit_*"],"mutation_class":"external_side_effect",` + property + `,"blast_radius":"one_search_console_property"`,
	} {
		if _, err := ParsePolicy(entry(bad)); err == nil {
			t.Fatalf("ParsePolicy accepted %s", bad)
		}
	}
	if _, err := ParsePolicy(entry(`"tools":["x"],"mutation_class":"external_side_effect",` + property + `,"blast_radius":"one_search_console_property"`)); err != nil {
		t.Fatalf("valid blast radius refused: %v", err)
	}
}
