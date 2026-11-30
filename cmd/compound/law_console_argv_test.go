package main

import (
	"encoding/json"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"regexp"
	"strings"
	"testing"
)

var consoleFlagDiagnostic = regexp.MustCompile(`(?:unknown [a-z -]*(?:flag|option|argument|arg)|flag provided but not defined:|unexpected (?:flag|argument))\s+["']?(-{1,2}[a-z0-9-]+)["']?(?:[[:space:];:]|$)`)

func TestLaw_ConsoleCommands_EveryBuiltCommandLineIsAccepted(t *testing.T) {
	const sentinel = "--zz-console-argv-unknown"
	data, err := os.ReadFile("../../console/src/lib/console-argv.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var commands [][]string
	if err := json.Unmarshal(data, &commands); err != nil || len(commands) == 0 {
		t.Fatalf("decode console argv fixture (%d commands): %v", len(commands), err)
	}
	source := loadFlagListSource(t)
	allowlists := consoleCodeOnlyFlagLists(t, source)
	usageOnly := consoleUsageOnlyFlagLists(t, source)
	var invoked, checked, usageChecked int
	for _, argv := range commands {
		if len(argv) == 0 {
			t.Fatal("empty argv in console fixture")
		}
		command := strings.Join(argv, " ")
		verb := argv[0]
		if len(argv) > 1 {
			verb += " " + argv[1]
		}
		if allowed, ok := allowlists[verb]; ok {
			checked++
			t.Run(command, func(t *testing.T) {
				checkConsoleFlagList(t, argv, allowed)
			})
			continue
		}
		allowed := usageOnly[verb]
		if allowed == nil {
			allowed = usageOnly[argv[0]]
		}
		if allowed != nil {
			usageChecked++
		}
		invoked++
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			c := &clawCase{t: t}
			fallback, scratch, userHome := initializedTestHome(t), t.TempDir(), t.TempDir()
			before, scratchBefore, userBefore := c.snapshot(fallback), c.snapshot(scratch), c.snapshot(userHome)
			args := append(append([]string(nil), argv...), sentinel)
			code, out := writeFlagCLI(c, scratch, userHome, fallback, args)
			c.unchanged(fallback, before, args, code, out)
			c.unchanged(scratch, scratchBefore, args, code, out)
			c.unchanged(userHome, userBefore, args, code, out)
			diagnostics := consoleFlagDiagnostic.FindAllStringSubmatch(out, -1)
			line := rlawFirstLine(out)
			if code == 2 && len(diagnostics) == 0 && allowed != nil && (strings.HasPrefix(line, "usage:") || strings.HasPrefix(line, verb+": usage:")) {
				checkConsoleFlagList(t, argv, allowed)
				return
			}
			if code != 2 || len(diagnostics) != 1 || strings.TrimLeft(diagnostics[0][1], "-") != strings.TrimLeft(sentinel, "-") {
				t.Errorf("expected only refusal of %s: exit=%d output=%q", sentinel, code, out)
			}
		})
	}
	t.Logf("console argv: %d subprocess checks (%d with usage-only parser lists), %d parser-list-only checks", invoked, usageChecked, checked)
}

func checkConsoleFlagList(t *testing.T, argv []string, allowed map[string]bool) {
	t.Helper()
	for _, arg := range argv[1:] {
		if strings.HasPrefix(arg, "-") && !allowed[arg] {
			t.Errorf("%q contains a flag the parser does not allow: %s", argv, arg)
		}
	}
}

type consoleFlagParser struct {
	owner   string
	branch  string
	operand string
}

func consoleCodeOnlyFlagLists(t *testing.T, source *flagListSource) map[string]map[string]bool {
	t.Helper()
	lists := map[string]map[string]bool{}
	for _, site := range flagListSites(t, source) {
		if site.command == "authority harness-edit-review" && !site.partial {
			lists[site.command] = site.allowed
		}
	}
	if len(lists["authority harness-edit-review"]) == 0 {
		t.Fatal("could not locate the harness-edit-review flag gate")
	}
	advance := workMutationArgSpecs["advance"]
	lists["work advance"] = map[string]bool{}
	for flag := range advance.value {
		lists["work advance"][flag] = true
	}
	for flag := range advance.boolean {
		lists["work advance"][flag] = true
	}
	for command, parser := range map[string]consoleFlagParser{
		"authority dirty-review": {"cmdAuthority", `args[0] == "dirty-review"`, "args[i]"},
		"console build":          {"cmdConsole", "", "args[i]"},
		"console dev":            {"cmdConsole", "", "args[i]"},
		"console serve":          {"cmdConsole", "", "args[i]"},
		"executors worktrees":    {"runExecutorsWorktrees", "", "arg"},
		"panel run":              {"parsePanelRunArgs", "", "args[i]"},
		"reviews resolve":        {"cmdReviewsResolve", "", "args[i]"},
		"work continue":          {"cmdWork", "continue", "rest[i]"},
		"work dispatch-step":     {"cmdWork", "dispatch-step", "rest[i]"},
	} {
		lists[command] = parser.flags(t, source.funcs)
	}
	return lists
}

func consoleUsageOnlyFlagLists(t *testing.T, source *flagListSource) map[string]map[string]bool {
	t.Helper()
	lists := map[string]map[string]bool{}
	for command, parser := range map[string]consoleFlagParser{
		"attention":                {"cmdAttention", "", "args[i]"},
		"capability graph":         {"cmdCapability", "graph", "rest[0]"},
		"contract hooks-authority": {"cmdContract", "hooks-authority", "args[1]"},
		"coordination":             {"cmdCoordination", "", "arg"},
		"director propose":         {"cmdDirector", "", "arg"},
		"executors":                {"cmdExecutors", "", "arg"},
		"packets list":             {"cmdPacketsList", "", "args[i]"},
		"panel verdict-record":     {"parsePanelVerdictRecordArgs", "", "args[i]"},
		"policy autonomy-halt":     {"cmdPolicy", "autonomy-halt", "args[i]"},
		"product authority":        {"cmdProduct", "authority", "args[1]"},
		"product loops":            {"parseProductLoopArgs", "", "args[i]"},
		"reviews":                  {"cmdReviews", "", "args[i]"},
		"route promotion-record":   {"parseRoutePromotionRecordArgs", "", "args[i]"},
		"source connections":       {"cmdSourceConnections", "", "args[0]"},
		"source intake-work-plan":  {"cmdSourceIntakeWorkPlan", "", "args[i]"},
		"stream":                   {"cmdStream", "", "args[i]"},
		"system graph":             {"cmdSystemGraph", "", "flag"},
		"system inventory":         {"cmdSystemInventory", "", "flag"},
		"system lineage":           {"cmdSystem", "lineage", "args[2]"},
		"system map":               {"cmdSystem", "map", "args[1]"},
		"system memory-graph":      {"cmdSystem", "memory-graph", "args[i]"},
		"system stats":             {"cmdSystem", "stats", "args[1]"},
		"work leases":              {"cmdWork", "leases", "arg"},
		"workbench":                {"cmdWorkbench", "", "args[i]"},
	} {
		lists[command] = parser.flags(t, source.funcs)
	}
	delete(lists["system graph"], "--all")
	delete(lists["system graph"], "--depth")
	for _, sub := range []string{
		"editable-surfaces", "operator-approval-frontier-authority", "operator-authority", "operator-prompts-authority",
		"placement-authority", "release-goal-holds-authority", "standing-grants-authority",
	} {
		parser := consoleFlagParser{"cmdPolicy", sub, "args[1]"}
		lists["policy "+sub] = parser.flags(t, source.funcs)
	}
	models := consoleFlagParser{"RunModelCapabilities", "", "args[i]"}
	lists["route model-capabilities"] = models.flags(t, source.packageFuncs("compound/internal/routeevidence/cli"))
	ads := consoleFlagParser{"runAdsProjection", "", "args[i]"}
	lists["product ads"] = ads.flags(t, source.packageFuncs("compound/internal/product"))
	return lists
}

func (parser consoleFlagParser) flags(t *testing.T, funcs map[string]*ast.FuncDecl) map[string]bool {
	t.Helper()
	fn := funcs[parser.owner]
	if fn == nil {
		t.Fatalf("could not locate parser %s", parser.owner)
	}
	body := ast.Node(fn.Body)
	if parser.branch != "" {
		body = consoleParserBranch(t, body, parser.branch)
	}
	return consoleParserFlags(t, body, parser.operand)
}

func consoleParserBranch(t *testing.T, body ast.Node, branch string) ast.Node {
	t.Helper()
	var result ast.Node
	ast.Inspect(body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.IfStmt:
			if types.ExprString(n.Cond) == branch {
				result = n.Body
				return false
			}
		case *ast.CaseClause:
			for _, expression := range n.List {
				if value, ok := flagListString(expression); ok && value == branch {
					result = n
					return false
				}
			}
		}
		return true
	})
	if result == nil {
		t.Fatalf("could not locate parser branch %s", branch)
	}
	return result
}

func consoleParserFlags(t *testing.T, body ast.Node, operand string) map[string]bool {
	t.Helper()
	allowed, compared := map[string]bool{}, map[string]bool{}
	add := func(flags map[string]bool, expression ast.Expr) {
		if value, ok := flagListString(expression); ok && flagListLiteral.MatchString(value) {
			flags[value] = true
		}
	}
	var switches int
	ast.Inspect(body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.SwitchStmt:
			if n.Tag == nil || types.ExprString(n.Tag) != operand {
				return true
			}
			switches++
			for _, stmt := range n.Body.List {
				for _, expression := range stmt.(*ast.CaseClause).List {
					add(allowed, expression)
				}
			}
			return false
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) && types.ExprString(n.X) == operand {
				add(compared, n.Y)
			}
		}
		return true
	})
	if switches == 0 && len(compared) > 0 {
		return compared
	}
	if len(allowed) == 0 {
		t.Fatalf("no flags found for parser operand %s", operand)
	}
	return allowed
}
