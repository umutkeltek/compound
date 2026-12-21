package main

import (
	"fmt"

	actuatorcli "compound/internal/actuator"
	archcli "compound/internal/arch"
	askcli "compound/internal/ask"
	browsercli "compound/internal/browser"
	interestcli "compound/internal/interest"
	lanematrixcli "compound/internal/lanematrix"
	machinecli "compound/internal/machine"
	noticecli "compound/internal/operatornotice"
	"compound/internal/policy"
	schedulecli "compound/internal/schedule"
	"compound/internal/tooldoor"
	"compound/internal/tooltopology"
)

type compoundCommand struct {
	policy.FirstPartyCommandSpec
	Run func([]string)
}

func registeredCommand(admission policy.FirstPartyCommandAdmission, run func([]string)) compoundCommand {
	return compoundCommand{FirstPartyCommandSpec: policy.NewFirstPartyCommandSpec(admission), Run: run}
}

func heldCommand(run func([]string)) compoundCommand {
	return registeredCommand(policy.FirstPartyCommandHold, run)
}

func readCommand(run func([]string)) compoundCommand {
	return registeredCommand(policy.FirstPartyCommandRead, run)
}

func governedCommand(run func([]string)) compoundCommand {
	return registeredCommand(policy.FirstPartyCommandGoverned, run)
}

func (command compoundCommand) withSubcommandAdmission(subcommand string, admission policy.FirstPartyCommandAdmission) compoundCommand {
	command.FirstPartyCommandSpec = command.FirstPartyCommandSpec.WithSubcommand(subcommand, admission)
	return command
}

func (command compoundCommand) withSubcommandFlagAdmission(subcommand, flag string, admission policy.FirstPartyCommandAdmission) compoundCommand {
	command.FirstPartyCommandSpec = command.FirstPartyCommandSpec.WithSubcommandFlag(subcommand, flag, admission)
	return command
}

// cmdVersion prints the human version string, or — with --json — the structured version report
// install verification parses. The structured form exists because a version STRING is
// precomputable: comparing one is exactly the probe a stub answers correctly (see
// internal/arch/installverify.go).
func cmdVersion(args []string) {
	versionFlags.require("version", args)
	if hasUsageFlag(args) {
		fmt.Println(versionFlags.usage("version"))
		return
	}
	if !hasFlag(args, "--json") {
		fmt.Println(versionString())
		return
	}
	printJSON(versionReport(valueFlag(args, "--challenge")))
}

// compoundCommandRegistry is both executable dispatch and admission metadata.
// A command is therefore impossible to expose without choosing its outer
// posture. "hold" is the safe default for commands whose internal governance
// has not yet earned automatic first-party admission.
func compoundCommandRegistry() map[string]compoundCommand {
	return map[string]compoundCommand{
		"version":   readCommand(cmdVersion),
		"ask":       readCommand(func(args []string) { askcli.Run(args, firstPartyCommandCatalog()) }),
		"init":      registeredCommand(policy.FirstPartyCommandInstall, cmdInit),
		"receipt":   readCommand(cmdReceipt),
		"records":   registeredCommand(policy.FirstPartyCommandInstall, func(args []string) { cmdInit(append([]string{"records"}, args...)) }).withSubcommandAdmission("show", policy.FirstPartyCommandRead).withSubcommandAdmission("steps", policy.FirstPartyCommandRead),
		"handoff":   readCommand(cmdHandoff).withSubcommandAdmission("show", policy.FirstPartyCommandRead).withSubcommandAdmission("write", policy.FirstPartyCommandGoverned),
		"rules":     readCommand(tooltopology.RulesCommand).withSubcommandAdmission("set", policy.FirstPartyCommandGoverned),
		"skills":    registeredCommand(policy.FirstPartyCommandInstall, cmdSkills).withSubcommandAdmission("list", policy.FirstPartyCommandRead),
		"--version": readCommand(cmdVersion),
		"-v":        readCommand(cmdVersion),
		"authority": governedCommand(cmdAuthority),
		"decisions": heldCommand(cmdDecisions),
		"director":  heldCommand(cmdDirector),
		"jobprobe":  heldCommand(cmdJobProbe),
		"runtime": heldCommand(cmdRuntime).
			withSubcommandAdmission("doctor", policy.FirstPartyCommandGoverned),
		"projection": heldCommand(cmdProjection),
		// The inventory reads are read-only projections; `inventory refresh`
		// writes the snapshot and stays held, as do graph and the other subcommands.
		"system": heldCommand(cmdSystem).
			withSubcommandAdmission("depends", policy.FirstPartyCommandRead).
			withSubcommandAdmission("impact", policy.FirstPartyCommandRead).
			withSubcommandAdmission("inventory", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("inventory", "refresh", policy.FirstPartyCommandHold).
			withSubcommandAdmission("map", policy.FirstPartyCommandRead).
			withSubcommandAdmission("status", policy.FirstPartyCommandRead).
			withSubcommandAdmission("stats", policy.FirstPartyCommandRead).
			withSubcommandAdmission("usage", policy.FirstPartyCommandRead).
			withSubcommandAdmission("lineage", policy.FirstPartyCommandRead),
		"product":     heldCommand(cmdProduct).withSubcommandAdmission("campaign", policy.FirstPartyCommandRead),
		"source":      heldCommand(cmdSource),
		"console":     heldCommand(cmdConsole),
		"event":       heldCommand(cmdEvent),
		"event-store": heldCommand(cmdEventStore),
		"writeback":   heldCommand(cmdWriteback),
		"home": heldCommand(cmdHome).
			withSubcommandAdmission("doctor", policy.FirstPartyCommandRead).
			withSubcommandAdmission("where", policy.FirstPartyCommandRead).
			withSubcommandAdmission("verify", policy.FirstPartyCommandRead).
			withSubcommandAdmission("init", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("private-custody", policy.FirstPartyCommandGoverned),
		"envelope": heldCommand(cmdEnvelope),
		"schema":   heldCommand(cmdSchema),
		"contract": heldCommand(cmdContract).
			withSubcommandAdmission("hooks-authority", policy.FirstPartyCommandRead).
			withSubcommandAdmission("compile", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("import-hooks", policy.FirstPartyCommandGoverned),
		"orient":    governedCommand(cmdOrient),
		"work":      governedCommand(cmdWork),
		"packets":   heldCommand(cmdPackets),
		"workbench": readCommand(cmdWorkbench),
		"coordination": readCommand(cmdCoordination).
			withSubcommandAdmission("measure", policy.FirstPartyCommandGoverned),
		"attention": readCommand(cmdAttention),
		"activity":  heldCommand(cmdActivity),
		"narrate":   readCommand(cmdNarrate),
		"stream":    readCommand(cmdStream),
		"executors": readCommand(cmdExecutors),
		"lanes":     readCommand(lanematrixcli.Run),
		"presence": readCommand(cmdPresence).
			withSubcommandAdmission("announce", policy.FirstPartyCommandGoverned),
		"proof-check": governedCommand(cmdProofCheck),
		"doctor":      readCommand(cmdDoctor),
		"retention": heldCommand(cmdRetention).
			withSubcommandAdmission("classes", policy.FirstPartyCommandRead).
			withSubcommandAdmission("scan", policy.FirstPartyCommandRead).
			withSubcommandAdmission("plan", policy.FirstPartyCommandRead).
			withSubcommandAdmission("apply", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("empty-trash", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("compress", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("pack", policy.FirstPartyCommandGoverned),
		"run-attempt":        heldCommand(cmdRunAttempt).withSubcommandAdmission("list", policy.FirstPartyCommandRead),
		"experiential-smoke": heldCommand(cmdExperientialSmoke),
		"release":            heldCommand(cmdRelease),
		"reviews":            heldCommand(cmdReviews),
		"finding":            heldCommand(cmdFinding),
		"policy":             heldCommand(cmdPolicy),
		"placement":          readCommand(cmdPlacement),
		"hook": governedCommand(cmdHook).
			withSubcommandAdmission("install", policy.FirstPartyCommandInstall).
			withSubcommandFlagAdmission("install", "--check", policy.FirstPartyCommandRead).
			withSubcommandAdmission("uninstall", policy.FirstPartyCommandInstall).
			withSubcommandFlagAdmission("uninstall", "--check", policy.FirstPartyCommandRead),
		"harness": governedCommand(cmdHarness).
			withSubcommandAdmission("check", policy.FirstPartyCommandRead).
			withSubcommandAdmission("map", policy.FirstPartyCommandRead).
			withSubcommandAdmission("posture-plan", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("refresh-lane", "--preflight", policy.FirstPartyCommandRead),
		"transition": readCommand(cmdTransition),
		"route": governedCommand(cmdRoute).
			withSubcommandAdmission("evidence-authority", policy.FirstPartyCommandRead).
			withSubcommandAdmission("execution-profile", policy.FirstPartyCommandRead).
			withSubcommandAdmission("experiment-plan", policy.FirstPartyCommandRead).
			withSubcommandAdmission("lane-projection", policy.FirstPartyCommandRead).
			withSubcommandAdmission("model-capabilities", policy.FirstPartyCommandRead).
			withSubcommandAdmission("promotion-apply", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("promotion-apply", "--confirm", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("promotion-revert", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("promotion-revert", "--confirm", policy.FirstPartyCommandGoverned),
		"profiles": heldCommand(cmdProfiles).
			withSubcommandAdmission("check", policy.FirstPartyCommandRead).
			withSubcommandAdmission("generate", policy.FirstPartyCommandGoverned),
		"memory": heldCommand(cmdMemory).
			withSubcommandAdmission("search", policy.FirstPartyCommandRead).
			withSubcommandAdmission("changes", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("note-validity", "show", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("note-validity", "mark", policy.FirstPartyCommandGoverned).withSubcommandFlagAdmission("note-validity", "undo", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("note-use", policy.FirstPartyCommandRead).
			withSubcommandAdmission("lesson", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("promote-driver", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("promote-driver", "--confirm", policy.FirstPartyCommandGoverned),
		"corpus":    heldCommand(cmdCorpus),
		"synthesis": heldCommand(cmdSynthesis),
		"knowledge": heldCommand(cmdKnowledge),
		"sessions":  heldCommand(cmdSessions),
		"distiller": heldCommand(cmdDistiller),
		"capability": heldCommand(cmdCapability).
			withSubcommandFlagAdmission("import-skills", "--dry-run", policy.FirstPartyCommandRead),
		"bench":        heldCommand(cmdBench),
		"latent-tax":   heldCommand(cmdLatentTax),
		"act":          heldCommand(cmdAct).withSubcommandAdmission("credential-verify", policy.FirstPartyCommandGoverned).withSubcommandAdmission("credential-password-align", policy.FirstPartyCommandGoverned).withSubcommandAdmission("runtime-config-install", policy.FirstPartyCommandGoverned).withSubcommandAdmission("dev-database", policy.FirstPartyCommandGoverned),
		"actuator":     heldCommand(actuatorcli.RunCLI),
		"capture":      heldCommand(cmdCapture),
		"land-lease":   governedCommand(cmdLandLease),
		"panel":        heldCommand(cmdPanel),
		"local-models": heldCommand(cmdLocalModels),
		"lanebeliefs": heldCommand(cmdLaneBeliefs).
			withSubcommandAdmission("fold", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("fold", "--dry-run", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("fold", "--experimental", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("promote", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("promote", "--dry-run", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("promote", "--experimental", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("cool", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("cool", "--dry-run", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("cool", "--experimental", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("list", policy.FirstPartyCommandRead).
			withSubcommandAdmission("posterior", policy.FirstPartyCommandRead),
		"mcp-transport": heldCommand(cmdMCPTransport),
		"interest":      heldCommand(interestcli.RunCLI),
		"negatives":     heldCommand(cmdNegatives),
		"architecture": heldCommand(archcli.Run).
			withSubcommandAdmission("doctor", policy.FirstPartyCommandRead),
		"notice": heldCommand(func(args []string) { noticecli.RunWith(args, noticeReviewQueue) }).
			withSubcommandAdmission("flush", policy.FirstPartyCommandGoverned),
		"doors": governedCommand(tooltopology.RunDoors).withSubcommandAdmission("show", policy.FirstPartyCommandRead).withSubcommandAdmission("serve", policy.FirstPartyCommandRead),
		"schedule": governedCommand(schedulecli.Run).
			withSubcommandAdmission("list", policy.FirstPartyCommandRead).
			withSubcommandAdmission("show", policy.FirstPartyCommandRead).
			withSubcommandAdmission("doctor", policy.FirstPartyCommandRead),
		"browser": readCommand(browsercli.Run).
			withSubcommandAdmission("list", policy.FirstPartyCommandRead).withSubcommandAdmission("show", policy.FirstPartyCommandRead).withSubcommandAdmission("doctor", policy.FirstPartyCommandRead).
			withSubcommandAdmission("route", policy.FirstPartyCommandRead).withSubcommandAdmission("goal", policy.FirstPartyCommandGoverned).withSubcommandAdmission("settings", policy.FirstPartyCommandRead).
			withSubcommandAdmission("provider-pricing", policy.FirstPartyCommandGoverned).withSubcommandAdmission("credential-set", policy.FirstPartyCommandGoverned).withSubcommandAdmission("credential-rotate", policy.FirstPartyCommandGoverned).
			withSubcommandFlagAdmission("settings", "--enable", policy.FirstPartyCommandGoverned).withSubcommandFlagAdmission("settings", "--disable", policy.FirstPartyCommandGoverned).withSubcommandFlagAdmission("doctor", "--fix", policy.FirstPartyCommandGoverned),
		"tools": readCommand(tooldoor.RunCLI).withSubcommandAdmission("refresh", policy.FirstPartyCommandGoverned).withSubcommandAdmission("policy-import", policy.FirstPartyCommandGoverned),
		"machine": heldCommand(machinecli.Run).
			withSubcommandAdmission("status", policy.FirstPartyCommandRead).
			withSubcommandAdmission("admit", policy.FirstPartyCommandGoverned).
			withSubcommandAdmission("contain", policy.FirstPartyCommandRead).
			withSubcommandFlagAdmission("contain", "--apply", policy.FirstPartyCommandHold),
	}
}

func firstPartyCommandCatalog() policy.FirstPartyCommandCatalog {
	registry := compoundCommandRegistry()
	specs := make(map[string]policy.FirstPartyCommandSpec, len(registry))
	for name, command := range registry {
		specs[name] = command.FirstPartyCommandSpec
	}
	return policy.NewFirstPartyCommandCatalogFromSpecs(specs)
}
