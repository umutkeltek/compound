# ADR-0013: Development Databases Through the Act Seam

**Status:** Accepted
**Date:** 2026-11-26
**Supersedes:** none
**Related:** `internal/act/devdb.go`, `cmd/compound/act_dev_database.go`, ADR-0008 (comment-free code), ADR-0012 (machine capacity)

## Context

Each project brought its own development database: a Postgres container started from the
project's compose file on the agent workstation. Four of them ran idle in one container virtual
machine that held several gigabytes on a workstation with limited memory that had just overloaded.
An existing Postgres server on the local network already had nightly dumps and per-application
logins, but
nothing told an agent of any harness to use it, and nothing kept a development login away from
the live databases on the same server.

## Decision

`compound act dev-database --project P` creates the development database as a governed outbound
write through the existing act seam: ActionIntent, PolicyDecision, pre-image, write, post-image,
receipt and transition. The capability `outbound.dev_database.create` is `external_side_effect`
and is held unless a standing grant covers the server's target path.

- **Names.** The login is `dev_P`; it owns `dev_P` and one `dev_P_<extra>` per `--extra`. The
  `dev_` prefix keeps development databases apart from live `app_*` databases.
- **Isolation is checked, not assumed.** The login joins the group `dev_agents`. The verb refuses
  unless the server's access file rejects `dev_agents` for every database before any rule that
  would admit it outside `dev_*`. It also revokes CONNECT from PUBLIC on each new database, so
  one project's login cannot open another project's database.
- **The password never leaves the workstation.** The verb sends only a SCRAM-SHA-256 verifier
  over standard input. The password lives in `<home>/secrets/dev-databases/P.env` (mode 0600, no
  backup, like other credentials). Pre/post images and receipts carry no secret.
- **Never rotate.** If the login exists and this home holds no password for it, the verb refuses
  instead of resetting a credential another consumer may hold.
- **Safe to repeat.** A second run keeps the password and creates only the missing databases.
- **Rollback.** If the server fails partway, the act seam restores the pre-image: it drops only
  databases owned by `dev_P` that the pre-image does not list, the login if it did not exist,
  and the custody file if it did not exist. Ownership, not name prefix, scopes the rollback, so
  `dev_P_x` owned by another project survives.
- **Project wiring.** `--env-file` merges the URLs into the project's env file. It refuses a
  file that git would commit, and keeps the previous copy in custody, not in the project.
- Server, client host and port come from `<home>/config/dev-databases.json`, so no host name
  lives in tracked code.

## Consequences

- Any harness that asks Compound (`compound ask "I need a database for this project"`) gets the
  same command, and the operator's standing grant decides whether it runs unattended.
- The server needs the two `dev_agents` access rules once; the verb names them when missing.
- Dropping a development database is out of scope for this verb; it stays a manual, recorded step.
