package projection

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type UsageAccount struct {
	Provider   string   `json:"provider"`
	Account    string   `json:"account"`
	Source     string   `json:"source"`
	ObservedAt string   `json:"observed_at"`
	State      string   `json:"state"`
	Balance    *float64 `json:"balance_usd"`
	Expires    string   `json:"expires_at,omitempty"`
	Grant      *float64 `json:"grant_usd,omitempty"`
	Reset      string   `json:"resets_at,omitempty"`
	Quota      *float64 `json:"remaining_pct,omitempty"`
	Billed     *float64 `json:"billed_usd,omitempty"`
	Estimate   *float64 `json:"estimated_usd,omitempty"`
	Calls      *int64   `json:"calls,omitempty"`
	Unlinked   *int64   `json:"unlinked_calls,omitempty"`
	Tokens     *int64   `json:"tokens,omitempty"`
	Unpriced   *int64   `json:"unpriced_tokens,omitempty"`
	Uses       []string `json:"uses,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
}

type UsageView struct {
	Schema     string         `json:"schema"`
	ObservedAt string         `json:"observed_at"`
	From       string         `json:"from"`
	Until      string         `json:"until"`
	Accounts   []UsageAccount `json:"accounts"`
	Warnings   []string       `json:"warnings,omitempty"`
}

func ReadUsageView(home string, now time.Time) (UsageView, error) {
	var v UsageView
	data, err := os.ReadFile(filepath.Join(home, "observed", "inventory", "usage.json"))
	if os.IsNotExist(err) {
		return v, fmt.Errorf("no usage observations yet. Connect a usage source to the inventory collector")
	}
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(data, &v); err != nil {
		return v, err
	}
	from, e1 := time.Parse(time.RFC3339, v.From)
	until, e2 := time.Parse(time.RFC3339, v.Until)
	if v.Schema != "compound.usage.v1" || e1 != nil || e2 != nil || !until.After(from) || until.After(now.Add(5*time.Minute)) || len(v.Accounts) == 0 {
		return v, fmt.Errorf("invalid usage observation or date range")
	}
	seen := map[[2]string]bool{}
	for i := range v.Accounts {
		r := &v.Accounts[i]
		key := [2]string{r.Provider, r.Account}
		if r.Provider == "" || r.Account == "" || r.Source == "" || seen[key] {
			return v, fmt.Errorf("missing or duplicate usage identity")
		}
		seen[key] = true
		if r.Quota != nil && (*r.Quota < 0 || *r.Quota > 100) {
			return v, fmt.Errorf("invalid remaining percentage")
		}
		if r.Calls != nil && *r.Calls < 0 || r.Tokens != nil && *r.Tokens < 0 || r.Unpriced != nil && (r.Tokens == nil || *r.Unpriced < 0 || *r.Unpriced > *r.Tokens) {
			return v, fmt.Errorf("invalid usage counts")
		}
		if r.Unlinked != nil && (r.Calls == nil || *r.Unlinked < 0 || *r.Unlinked > *r.Calls) {
			return v, fmt.Errorf("invalid usage attribution")
		}
		for _, stamp := range []string{v.ObservedAt, r.ObservedAt} {
			at, err := time.Parse(time.RFC3339, stamp)
			if err != nil || now.Sub(at) > time.Hour || at.After(now.Add(5*time.Minute)) {
				r.State = "stale"
			}
		}
		if r.Reset != "" && r.Quota != nil {
			reset, err := time.Parse(time.RFC3339, r.Reset)
			if err != nil || !now.Before(reset) {
				r.State = "refresh required"
			}
		}
		if r.Expires != "" {
			end, err := time.Parse(time.RFC3339, r.Expires)
			if err != nil {
				return v, fmt.Errorf("invalid expiry")
			}
			if !end.After(now) && r.State == "fresh" {
				r.State = "ended"
			}
		}
		if r.State != "fresh" {
			r.Balance = nil
			r.Quota = nil
		}
	}
	return v, nil
}

func (v UsageView) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage from %s until %s (exclusive)\n", v.From, v.Until)
	for _, r := range v.Accounts {
		fields := []string{r.State}
		if r.Grant != nil {
			fields = append(fields, fmt.Sprintf("$%.2f grant", *r.Grant))
		}
		if r.Balance != nil {
			fields = append(fields, fmt.Sprintf("$%.2f left", *r.Balance))
		} else if r.Quota != nil {
			fields = append(fields, fmt.Sprintf("%.0f%% left", *r.Quota))
			if r.Reset != "" {
				fields = append(fields, "reset "+r.Reset)
			}
		} else {
			fields = append(fields, "available amount unverified")
		}
		if r.Expires != "" {
			fields = append(fields, "end "+r.Expires)
		}
		if r.Billed != nil {
			fields = append(fields, fmt.Sprintf("$%.2f reported", *r.Billed))
		}
		if r.Estimate != nil {
			fields = append(fields, fmt.Sprintf("$%.2f estimated", *r.Estimate))
		}
		if r.Calls != nil {
			fields = append(fields, fmt.Sprintf("%d calls", *r.Calls))
		}
		if r.Unlinked != nil && *r.Unlinked > 0 {
			fields = append(fields, fmt.Sprintf("%d without work ID", *r.Unlinked))
		}
		if r.Tokens != nil {
			fields = append(fields, fmt.Sprintf("%d tokens", *r.Tokens))
		}
		if r.Unpriced != nil && *r.Unpriced > 0 {
			fields = append(fields, fmt.Sprintf("%d unpriced", *r.Unpriced))
		}
		fmt.Fprintf(&b, "%s · %s · %s\n", r.Provider, r.Account, strings.Join(fields, " · "))
		if len(r.Uses) > 0 {
			fmt.Fprintf(&b, "  %s\n", strings.Join(r.Uses, " · "))
		}
	}
	for _, w := range v.Warnings {
		fmt.Fprintf(&b, "! %s\n", w)
	}
	return b.String()
}
