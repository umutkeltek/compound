package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"compound/internal/home"
	"compound/internal/reviewartifact"
	"compound/internal/reviewqueue"
)

const reviewsResolveUsage = "usage: compound reviews resolve --item ID --area AREA --expected-revision REVISION --decision reviewed|parked|dismissed --reason TEXT [--agent-work WORK --by ACTOR | --phone-answer rq_X [--device-scope SCOPE]] [--json]"
const reviewsResolveRecoveryUsage = "usage: compound reviews resolve --item ID --recover [--json]"
const reviewsResolveUndoUsage = "usage: compound reviews resolve --item ID --undo --reason TEXT [--json]"

type reviewsResolveErrorResult struct {
	SchemaVersion string `json:"schema_version"`
	Status        string `json:"status"`
	ErrorCode     string `json:"error_code"`
	Error         string `json:"error"`
}

func cmdReviewsResolve(args []string) {
	itemID := strings.TrimSpace(valueFlag(args, "--item"))
	area := strings.TrimSpace(valueFlag(args, "--area"))
	expectedRevision := strings.TrimSpace(valueFlag(args, "--expected-revision"))
	decision := strings.TrimSpace(valueFlag(args, "--decision"))
	reason := strings.TrimSpace(valueFlag(args, "--reason"))
	agentWork := strings.TrimSpace(valueFlag(args, "--agent-work"))
	by := strings.TrimSpace(valueFlag(args, "--by"))
	phoneAnswer, deviceScope := strings.TrimSpace(valueFlag(args, "--phone-answer")), strings.TrimSpace(valueFlag(args, "--device-scope"))
	undo := hasFlag(args, "--undo")
	recoverMutation := hasFlag(args, "--recover")
	jsonOut := hasFlag(args, "--json")
	usage := reviewsResolveUsage
	if undo {
		usage = reviewsResolveUndoUsage
	}
	if recoverMutation {
		usage = reviewsResolveRecoveryUsage
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json", "--undo", "--recover":
		case "--item", "--area", "--expected-revision", "--decision", "--reason", "--agent-work", "--by", "--phone-answer", "--device-scope":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, usage)
				os.Exit(2)
			}
			i++
		default:
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
	}
	if itemID == "" || (undo && recoverMutation) ||
		(recoverMutation && (area != "" || expectedRevision != "" || decision != "" || agentWork != "" || by != "" || reason != "")) ||
		(!recoverMutation && reason == "") ||
		(!undo && !recoverMutation && (area == "" || expectedRevision == "" || decision == "")) ||
		(undo && (area != "" || expectedRevision != "" || decision != "" || agentWork != "" || by != "")) ||
		((agentWork == "") != (by == "")) || (phoneAnswer != "" && (agentWork != "" || undo || recoverMutation)) || (deviceScope != "" && phoneAnswer == "") {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if !undo && !recoverMutation && decision != "reviewed" && decision != "parked" && decision != "dismissed" {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	homePath, err := home.Resolve("")
	if err != nil {
		fmt.Fprintln(os.Stderr, "reviews resolve:", err)
		os.Exit(1)
	}
	reportArea := ""
	if !undo && !recoverMutation {
		reportArea = area
	}
	report, err := buildReviewQueueReport(homePath, reportArea, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "reviews resolve:", err)
		os.Exit(1)
	}
	items := make([]reviewartifact.QueueItem, 0, 1)
	for _, item := range report.Items {
		if item.ID == itemID {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		if undo || recoverMutation {
			fmt.Fprintf(os.Stderr, "reviews resolve: unknown review item %q\n", itemID)
		} else {
			fmt.Fprintf(os.Stderr, "reviews resolve: unknown review item %q in area %q\n", itemID, area)
		}
		os.Exit(1)
	}
	if len(items) > 1 {
		areas := make([]string, 0, len(items))
		for _, item := range items {
			areas = append(areas, item.Area)
		}
		fmt.Fprintf(os.Stderr, "reviews resolve: review item %q is ambiguous across areas %s\n", itemID, strings.Join(areas, ", "))
		os.Exit(1)
	}
	actor := firstNonEmpty(
		os.Getenv("COMPOUND_OPERATOR_ID"),
		os.Getenv("COMPOUND_REVIEWED_BY"),
		"operator",
	)
	var result reviewartifact.ReviewResolutionResult
	if recoverMutation {
		result, err = reviewartifact.RecoverQueueItemResolution(homePath, items[0])
	} else if undo {
		result, err = reviewartifact.UndoQueueItem(homePath, items[0], reviewartifact.UndoResolutionInput{
			Reason: reason,
			Actor:  actor,
		}, time.Now())
	} else {
		item := items[0]
		if item.Area != area {
			fmt.Fprintf(os.Stderr, "reviews resolve: review item %q belongs to area %q, not %q\n", itemID, item.Area, area)
			os.Exit(1)
		}
		groupAction := reviewResolutionGroupAction(report.Groups, item)
		if agentWork != "" && (decision != "parked" || !reviewqueue.CanAgentPark(item, groupAction)) {
			exitReviewsResolveConflict(jsonOut, "agent_disposition_refused", "agent parking is limited to open internal proposals with their ordinary owner actions")
		}
		if agentWork == "" && (len(item.Actions) > 0 || groupAction != nil) {
			exitReviewsResolveConflict(jsonOut, "owner_action_present", fmt.Sprintf("review item %q now has an owner action; refresh and use that governed workflow", itemID))
		}
		currentRevision := reviewartifact.ReviewResolutionRevision(area, item)
		if item.ReviewResolutionRevision == "" || currentRevision == "" || item.ReviewResolutionRevision != currentRevision {
			exitReviewsResolveConflict(jsonOut, "stale_action_revision", fmt.Sprintf("review item %q has no valid owner revision; refresh before deciding", itemID))
		}
		if expectedRevision != currentRevision {
			exitReviewsResolveConflict(jsonOut, "stale_action_revision", fmt.Sprintf("review item %q changed since it was rendered; refresh before deciding", itemID))
		}
		if agentWork != "" {
			if err := reviewqueue.AuthorizeAgentPark(homePath, agentWork, by, item, currentRevision, reason, time.Now()); err != nil {
				exitReviewsResolveConflict(jsonOut, "agent_disposition_refused", err.Error())
			}
			actor = by
		}
		input := reviewartifact.ResolutionInput{Decision: decision, Reason: reason, Actor: actor}
		if phoneAnswer != "" {
			if input, err = reviewqueue.AuthorizePhoneAnswer(homePath, item, phoneAnswer, deviceScope, input); err != nil {
				exitReviewsResolveConflict(jsonOut, "phone_answer_refused", err.Error())
			}
		}
		result, err = reviewartifact.ResolveQueueItem(homePath, items[0], input, time.Now())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "reviews resolve:", err)
		os.Exit(1)
	}
	if jsonOut {
		printJSON(result)
		return
	}
	fmt.Println("# reviews resolve")
	fmt.Printf("- operation: %s\n", result.Operation)
	fmt.Printf("- item: %s\n", result.ItemID)
	fmt.Printf("- area: %s\n", result.Area)
	if result.Decision != "" {
		fmt.Printf("- decision: %s\n", result.Decision)
	}
	fmt.Printf("- status: %s\n", result.Status)
	if result.Readiness != "" {
		fmt.Printf("- readiness: %s\n", result.Readiness)
	}
	fmt.Printf("- receipt: %s\n", result.ReceiptID)
	if result.UndoHint != "" {
		fmt.Printf("- undo: %s\n", result.UndoHint)
	}
}

func exitReviewsResolveConflict(jsonOut bool, code, message string) {
	if jsonOut {
		printJSON(reviewsResolveErrorResult{
			SchemaVersion: "compound.review_resolution_error.v0.1",
			Status:        "error",
			ErrorCode:     code,
			Error:         message,
		})
	} else {
		fmt.Fprintln(os.Stderr, "reviews resolve:", message)
	}
	os.Exit(1)
}

func reviewResolutionGroupAction(groups []reviewartifact.QueueGroup, item reviewartifact.QueueItem) *reviewartifact.Action {
	for _, group := range groups {
		if group.Area != item.Area || group.SafeBatchAction == nil {
			continue
		}
		for _, itemID := range group.ItemIDs {
			if itemID == item.ID {
				return group.SafeBatchAction
			}
		}
	}
	return nil
}
