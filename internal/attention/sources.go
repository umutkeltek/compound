package attention

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/candidates"
	"compound/internal/mem"
	"compound/internal/observation"
	"compound/internal/policy"
	"compound/internal/product"
)

type SourceReader struct {
	Name string
	Load func(*Inputs) error
}

func SourceReaders(homePath string, now time.Time) []SourceReader {
	stamp := now.UTC().Format(time.RFC3339)
	return []SourceReader{
		{"standing rules", func(in *Inputs) error {
			cfg, _, err := policy.LoadConfig(homePath)
			if err == nil {
				in.Rules = &RulesInput{StandingGrants: cfg.StandingGrants, Presence: cfg.OperatorPresence.Effective(now)}
			}
			return err
		}},
		{"memory proposals", func(in *Inputs) error {
			store, err := mem.OpenScan(homePath)
			if err != nil {
				return err
			}
			list, err := store.ListCandidates(now, mem.CandidateListOptions{State: "proposed"})
			if err != nil {
				return err
			}
			in.MemoryProposals = &MemoryProposalsInput{GeneratedAt: list.GeneratedAt}
			for _, c := range list.Items {
				claim := strings.Join([]string{c.Entity, c.Predicate, c.Object}, " ")
				in.MemoryProposals.Items = append(in.MemoryProposals.Items, MemoryProposal{
					ID: c.ID, Claim: strings.TrimSpace(claim), ClaimKey: c.Entity + "|" + c.Predicate + "|" + c.Object, Context: c.Entity,
					CreatedAt: c.CreatedAt, AdjudicatedBy: c.AdjudicatedBy,
					Path: filepath.Join(homePath, candidates.InboxDir(candidates.Memory), c.ID+".json"),
				})
			}
			return nil
		}},
		{"product results", func(in *Inputs) error {
			due, err := product.ResultsDue(homePath, nil, now)
			if err != nil {
				return err
			}
			in.ProductResults = &ProductResultsInput{GeneratedAt: stamp}
			for _, d := range due {
				in.ProductResults.Items = append(in.ProductResults.Items, ProductResult{ProductID: d.ProductID, HypothesisID: d.HypothesisID, ChangeEvent: d.ChangeEvent, ExpectedEffect: d.ExpectedEffect, CreatedAt: d.CreatedAt, SignalIDs: d.SignalIDs})
			}
			return nil
		}},
		{"hook approval requests", func(in *Inputs) error {
			frontier, err := policy.LoadOperatorApprovalFrontierFromHome(homePath)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			in.HookRequests = &HookRequestsInput{GeneratedAt: stamp, Path: policy.OperatorApprovalFrontierPath(homePath)}
			for _, r := range frontier.ActionApprovals {
				in.HookRequests.Items = append(in.HookRequests.Items, HookRequest{ID: r.ID, ActionIntentID: r.ActionIntentID, Action: r.Action, Capability: r.Capability, Harness: r.Harness, MintedAt: r.MintedAt, Status: r.Status})
			}
			return nil
		}},
		{"data sources", func(in *Inputs) error {
			sources, err := observation.LoadSourceConnectionsProjection(homePath, now)
			if err != nil {
				return err
			}
			in.DataSources = &DataSourcesInput{GeneratedAt: sources.GeneratedAt}
			for _, c := range sources.Connections {
				if c.EvidenceState == "never_seen" || strings.TrimSpace(c.LastSeen) == "" {
					continue
				}
				switch c.Status {
				case "stale", "blocked_private_config", "needs_private_input", "ready_preflight", "needs_review", "needs_mapping":
					in.DataSources.Items = append(in.DataSources.Items, DataSource{ID: c.ID, Label: c.Label, Status: c.Status, LastSeen: c.LastSeen, PrivateSetup: c.PrivateSetupNeeded, NextStep: c.NextSafeAction})
				}
			}
			return nil
		}},
	}
}
