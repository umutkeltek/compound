package doctor

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/routeevidence"
	autonomyproof "compound/internal/routeevidence/autonomy"
)

const unattendedExecuteCapability = "work.continue.unattended"

type UnattendedExecuteLane struct {
	Lane            string   `json:"lane"`
	RouteGate       string   `json:"route_gate"`
	CapacityPercent float64  `json:"capacity_percent,omitempty"`
	CapacityFresh   bool     `json:"capacity_fresh"`
	CapacityAge     string   `json:"capacity_age,omitempty"`
	GrantPresent    bool     `json:"grant_present"`
	Notes           []string `json:"notes,omitempty"`
}

type CapacityReader func(homePath, lane string, now time.Time) (usedPercent float64, fresh bool, err error)

func BuildUnattendedExecuteRows(homePath string, now time.Time, capacity CapacityReader) []UnattendedExecuteLane {
	if capacity == nil {
		return nil
	}
	manifest, _, _, err := routeevidence.LoadModelCapabilitiesSnapshot(homePath)
	if err != nil {
		return nil
	}
	if len(manifest.RoutingDefaults[unattendedExecuteCapability]) == 0 {
		return nil
	}
	grantPresent := HasUnattendedGrant(homePath)
	var rows []UnattendedExecuteLane
	for _, modelID := range manifest.RoutingDefaults[unattendedExecuteCapability] {
		entry, ok := manifest.Models[modelID]
		if !ok {
			continue
		}
		claim := entry.Capabilities[unattendedExecuteCapability]
		gate := autonomyproof.GateRole(unattendedExecuteCapability, entry.Tier, strings.TrimSpace(claim.Level))
		harnessName := strings.TrimSpace(entry.Harness)
		if harnessName == "" {
			continue
		}
		row := UnattendedExecuteLane{
			Lane:         harnessName,
			RouteGate:    gate,
			GrantPresent: grantPresent,
		}
		used, fresh, capErr := capacity(homePath, harnessName, now)
		if capErr != nil {
			row.CapacityFresh = false
			row.Notes = append(row.Notes, "capacity read error: "+capErr.Error())
		} else {
			row.CapacityPercent = used
			row.CapacityFresh = fresh
			if cap, capErr := routeevidence.ReadLaneCapacityWithConfig(harnessName, now, routeevidence.DefaultLaneCapacityConfig(homePath)); capErr == nil {
				if !cap.LastProven.IsZero() {
					row.CapacityAge = now.Sub(cap.LastProven).Round(time.Second).String()
				}
			}
		}
		if !row.CapacityFresh && row.CapacityAge == "" {
			row.Notes = append(row.Notes, "capacity snapshot missing or stale; seam will refuse with capacity_unknown")
		}
		if gate != "eligible" {
			row.Notes = append(row.Notes, "route gate_role is "+gate+"; seam will refuse with no_route")
		}
		if !grantPresent {
			row.Notes = append(row.Notes, "grant grant_unattended_work_continue_v1 absent; seam will refuse with no_grant")
		}
		rows = append(rows, row)
	}
	return rows
}

func HasUnattendedGrant(homePath string) bool {
	if strings.TrimSpace(homePath) == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(homePath, "registries", "standing-grants.json"))
	if err != nil {
		return false
	}
	var registry struct {
		Grants []struct {
			ID         string `json:"id"`
			Capability string `json:"capability"`
			ExpiresAt  string `json:"expires_at"`
		} `json:"grants"`
	}
	if err := json.Unmarshal(data, &registry); err != nil {
		return false
	}
	for _, g := range registry.Grants {
		if g.ID != "grant_unattended_work_continue_v1" || g.Capability != unattendedExecuteCapability {
			continue
		}
		if g.ExpiresAt == "" {
			return true
		}
		exp, err := time.Parse(time.RFC3339, g.ExpiresAt)
		if err != nil {
			return false
		}
		return !time.Now().UTC().After(exp)
	}
	return false
}

func PrintUnattendedExecute(stdout io.Writer, rows []UnattendedExecuteLane) {
	fmt.Fprintln(stdout, "\n## unattended execute")
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "- (no route plan names a lane for work.continue.unattended)")
		return
	}
	for _, r := range rows {
		capacity := "unknown"
		if r.CapacityFresh {
			capacity = fmt.Sprintf("%d%%", int(r.CapacityPercent))
		} else {
			capacity = "stale"
		}
		age := r.CapacityAge
		if age == "" {
			age = "n/a"
		}
		grant := "absent"
		if r.GrantPresent {
			grant = "present"
		}
		fmt.Fprintf(stdout, "- unattended execute: %s capacity %s (%s), route %s, grant %s\n",
			r.Lane, capacity, age, r.RouteGate, grant)
		for _, note := range r.Notes {
			fmt.Fprintf(stdout, "    note: %s\n", note)
		}
	}
}
