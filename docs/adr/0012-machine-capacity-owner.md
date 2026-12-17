# ADR-0012: Compound Owns Machine Capacity
**Status:** Accepted
**Date:** 2026-11-25
**Supersedes:** none
**Related:** `internal/machine/`, `cmd/compound/command_registry.go`, ADR-0008 (comment-free code)

## Context
One workstation runs many concurrent agents, iOS simulators, Xcode builds, local model servers,
browser automation and maintenance jobs. Each producer had its own small guard: a lane guard that
read the free-memory percentage, a simulator lock pool that refused a slot under 30% free, a model
guard that unloaded idle models, and an hourly disk guard. None of them saw the others, none of them
counted CPU load, wired memory or swap growth, and nothing contained an overload once it started.

A recorded overload showed the gap. Several simulators, a local model server holding a large block
of wired memory, a virtual machine and a few browser renderers each spinning one core for days
pushed swap past the size of physical memory. Swap files live on the internal disk, so internal
free space fell to a few gigabytes and the
disk guard read a memory problem as a disk problem. The window server could not get GPU memory, so
screen capture and remote desktop froze. A one-off shutdown of every simulator freed space for
minutes; other producers then booted simulators again because nothing told them to wait.

Three observations shaped the design:

- The free-memory percentage stayed high (about 76-83%) while the machine was unusable. Wired
  memory, swap-out rate, swap size, internal free space, load per core and probes that time out are
  the signals that tracked the failure.
- Swap left behind after pressure passes is not pressure. An earlier lane guard that refused on swap
  size alone blocked a release queue for three hours.
- A cleanup that frees resources without changing admission turns into a cleanup/relaunch loop.

## Decision
`internal/machine` is the one owner of local machine capacity, behind `compound machine`.

1. **One reading.** Each check takes one sample (kernel pressure level, free percent, wired bytes,
   swap used, swap-out rate over one second, internal free space, load per core, booted simulators
   with their lock holder or driving process, running builds). Every probe has a timeout; a probe
   that times out is itself overload evidence. Each signal is ok, busy or overloaded with a plain
   sentence; the worst signal sets the raw level.
2. **Hysteresis, not flapping.** After an overloaded reading the level stays `recovering` for a
   cooldown (default 10 minutes). Streaks count checks at least 45 seconds apart, so frequent
   admission polls cannot inflate them.
3. **Admission before heavy work.** `compound machine admit --kind K --holder H` answers exit 0
   (start) or 75 (wait, with `retry_after_seconds`). Overloaded refuses every kind. Busy or
   recovering allows one simulator and one build at a time, refuses new agents, browsers and models
   only when memory or disk is tight, and refuses maintenance. Starts of one kind are spaced apart
   (longer when strained), so waiters released together come back one at a time and the next start
   sees the load of the previous one. Reusing an already-booted device adds nothing and is admitted.
   `compound machine admit --kind K --holder H -- COMMAND ARGS...` runs the command only after a start,
   by replacing itself with it, so the caller sees the command's own exit code; a wait exits 75 and runs
   nothing. Callers use this form instead of a shell chain: in `admit ... | tail -1 && COMMAND` the
   pipe returns `tail`'s exit 0 even when admit says wait (seen 2026-12-15 at 58.2 GB free).
   `go-test` refuses the form, because its answer may name another machine.
4. **Containment that only takes reversible steps.** `compound machine contain --apply --work W`
   plans and runs, in order: stop orphan simulator helpers whose device is gone; shut down booted
   simulators that no live lock holds and no process drives, after 30 idle minutes or after 3 under
   sustained pressure; under sustained overload keep only the longest-running simulator; move
   configured CPU hogs that have spun for ten spaced checks to background priority; unload listed
   local models when the machine is overloaded and wired memory is the cause; restart a configured
   background service (`service_restarts`) whose memory footprint passed its limit, once nobody has
   used the Mac for the quiet window or at once past its urgent size, at most once per cooldown,
   and fail the step unless a process with a new pid appears within 30 seconds. Protected processes
   (window server, login, audio, screen capture, SSH, configured remote-desktop and operator apps)
   are never touched. Each step is a `local_reversible` ActionIntent with a rollback, evaluated by
   policy and the autonomy halt, and recorded with a PolicyDecision, Receipt and Transition against an
   open work item. Each kind of step is capped per tick. Once a day the tick also records a same-state
   lifecycle event on that work item, so the stale-work sweep (which reads lifecycle events, not
   receipts) never fails the standing work and leaves containment without a work item to record against.
5. **One explanation per incident.** An overloaded reading opens an incident that tracks the worst
   load, swap, wired memory, internal free space, simulator count, the reasons, every step taken and
   every start told to wait. When the level returns to ok the incident closes once, as a file under
   `machine/incidents/` and one finding.

The organ is enforcement-class: admission refuses work and containment acts, both through the
existing policy and receipt spine. It creates no scheduler: producers keep their own queues and ask
admission before they start. Existing helpers (the lane guard, the simulator lock pool, the model
guard) become callers of `compound machine admit` and keep their own fallbacks only for when Compound
cannot answer.

## Portable Go tests

The containment tick samples hosts with a `fleet_ssh` alias in the existing LAN runtime probe bundle. SSH checks run concurrently with a three-second deadline. Status, the door map, and brief orientation read the cached observations. A lost host keeps its last measurements and their age. After three minutes without a sampling tick, the reading is stale. An `on_demand` TCP host may sleep between requests. A verifier may list normally open service ports in `disk_unlock_ports`. If the trusted SSH server rejects key access, offers password authentication, and every listed service explicitly refuses a connection, the fleet reports a likely disk unlock wait. The checks share the SSH deadline.

For a Linux-portable Go test, ask `compound machine admit --kind go-test --holder NAME --json`. A fresh worker with a configured `go_test_command`, load below its core count, at least 2 GiB of available memory and 6 GiB free disk can accept one start per reading. Exit zero with a `command` asks the caller to invoke that executable with the checkout as its first argument. Otherwise ordinary local build limits and pacing decide whether to start or wait. Mac-specific callers continue to request a build. This advisory route supplies no proof verdict.

## Consequences
- Producers that never ask admission can still overload the machine; containment bounds the damage
  and the incident record names what ran. New heavy producers should call `admit`.
- Limits live in `COMPOUND_HOME/config/machine.json`, merged over built-in defaults and validated:
  an overloaded threshold looser than its busy threshold is refused.
- Demoting a process to background priority is undone with `taskpolicy -B -p PID`; a shut-down
  simulator is booted again with `xcrun simctl boot UDID`; stopped helpers and unloaded models come
  back on their next use; a restarted service comes back by itself (launchd keeps it alive). The
  footprint is read with `top`, not resident size, because a leaking service is mostly compressed
  or swapped out. A root service needs a no-password permission for exactly the configured command;
  without it the step fails, is recorded, and waits out the cooldown.
- Containment never deletes data, never stops agent sessions or terminal multiplexers, never reboots
  and never logs out. Those remain operator decisions.
