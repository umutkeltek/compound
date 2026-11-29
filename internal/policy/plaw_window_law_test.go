package policy

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func plawUnreadableInstant(i int, at time.Time) string {
	stamp := at.UTC().Format(time.RFC3339)
	return []string{
		"!",
		" ",
		"never",
		"tomorrow",
		at.UTC().Format("2006-01-02"),
		at.UTC().Format("2006-01-02 15:04:05"),
		at.UTC().Format("2006-01-02T15:04:05"),
		" " + stamp,
		stamp + " ",
		stamp[:len(stamp)-1] + "z",
		fmt.Sprintf("%d", at.Unix()),
		"2026-13-40T25:61:61Z",
	}[i%12]
}

func TestLaw_StandingGrant_UnreadableWindowNeverConfersAuthority(t *testing.T) {
	t.Setenv("COMPOUND_HOME", t.TempDir())
	rng, count := plawSamples(t, 3817102, 48)
	for _, autonomy := range []bool{false, true} {
		cfg, intent := costPolicyFixture(t, autonomy)
		grant := &cfg.StandingGrants[0]
		if decision := Evaluate(intent, cfg, fixedNow); !Allowed(decision) || decision.StandingGrantID == "" {
			t.Fatalf("autonomy=%t: the fixture grant must confer authority before it is damaged: %s", autonomy, decision.Outcome)
		}
		for i := 0; i < count; i++ {
			future := fixedNow.Add(time.Duration(1+rng.Int64N(int64(30*24*time.Hour))) + time.Second)
			past := fixedNow.Add(-time.Duration(1+rng.Int64N(int64(30*24*time.Hour))) - time.Second)
			for _, window := range []struct {
				field     string
				expiresAt string
				notBefore string
			}{
				{"expires_at", plawUnreadableInstant(i, future), ""},
				{"expires_at", plawUnreadableInstant(i, past), ""},
				{"not_before", "", plawUnreadableInstant(i, past)},
				{"not_before", future.UTC().Format(time.RFC3339), plawUnreadableInstant(i, past)},
			} {
				if window.field == "not_before" {
					trimmed := strings.TrimSpace(window.notBefore)
					if _, err := time.Parse(time.RFC3339, trimmed); trimmed == "" || err == nil {
						continue
					}
				}
				grant.ExpiresAt, grant.NotBefore = window.expiresAt, window.notBefore
				decision := Evaluate(intent, cfg, fixedNow)
				if Allowed(decision) || decision.StandingGrantID != "" {
					t.Fatalf("sample %d autonomy=%t: unreadable %s (expires_at=%q not_before=%q) conferred authority: outcome=%s grant=%q", i, autonomy, window.field, window.expiresAt, window.notBefore, decision.Outcome, decision.StandingGrantID)
				}
				surface := []StandingGrant{{ID: "grant_fixture_surface", DesktopSurface: "operator_browser", ExpiresAt: window.expiresAt, NotBefore: window.notBefore}}
				if desktopSurfaceGranted(surface, "operator_browser", fixedNow) {
					t.Fatalf("sample %d: unreadable %s (expires_at=%q not_before=%q) opened the desktop surface", i, window.field, window.expiresAt, window.notBefore)
				}
			}
		}
		grant.ExpiresAt, grant.NotBefore = "", ""
		if decision := Evaluate(intent, cfg, fixedNow); !Allowed(decision) {
			t.Fatalf("autonomy=%t: the restored fixture grant must confer authority again: %s", autonomy, decision.Outcome)
		}
	}
	if !desktopSurfaceGranted([]StandingGrant{{ID: "grant_fixture_surface", DesktopSurface: "operator_browser"}}, "operator_browser", fixedNow) {
		t.Fatal("a desktop surface grant with no window must open the surface")
	}
}
