import json
import os
from pathlib import Path
import re
import subprocess
import sys


def require(ok, reason):
    if not ok:
        raise SystemExit("land refused: " + reason)


def read(*args):
    return subprocess.check_output(args, text=True).strip()


def land(work, actor, holder, expected, tip):
    for name in list(os.environ):
        if name.startswith("GIT_"):
            del os.environ[name]
    record = json.loads(read("compound", "work", "show", work, "--json"))
    target = record["git_delivery"]
    root = Path(target["target_worktree_root"]).resolve(strict=True)
    require(record["id"] == work and record["state"] == "verifying" and
            record["authority"]["owner"] == actor, "wrong work, state or actor")
    require(Path.cwd() == root and Path(read("git", "rev-parse", "--show-toplevel")).resolve() == root
            and target["target_local_ref"] == "refs/heads/main", "use the bound main checkout")
    commits = (a for a in reversed(record["artifact_ids"]) if a.startswith("commit:"))
    require(re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", tip)
            and next(commits, None) == "commit:" + tip, "candidate differs from attached commit")
    parts = holder.split(":")
    require(len(parts) in (3, 4) and parts[0] == actor.split(":")[0] and parts[0] and parts[1]
            and parts[2] == work and (len(parts) == 3 or parts[3] == tip)
            and all(c.isprintable() and not c.isspace() for c in holder), "invalid lease holder")
    require(expected != tip and read("git", "rev-parse", "--verify", "HEAD") == expected,
            "stale main or empty landing")
    for old, new in [(target["expected_base_sha"], expected), (expected, tip)]:
        require(subprocess.run(["git", "merge-base", "--is-ancestor", old, new]).returncode == 0,
                "not a fast-forward from the bound base")
    lease = json.loads(read("compound", "land-lease", "status", "--work", work, "--json"))
    require(lease["held"] is True and lease["is_expired"] is False and lease["holder"] == holder,
            "missing, expired or foreign landing lease")
    require(read("git", "symbolic-ref", "--quiet", "HEAD") == target["target_local_ref"]
            and read("git", "rev-parse", "--verify", "HEAD") == expected, "main moved")
    subprocess.run(["git", "merge", "--ff-only", tip], check=True)
    require(read("git", "rev-parse", "--verify", "refs/heads/main") == tip, "verify main before release")


if __name__ == "__main__":
    require(len(sys.argv) == 6, "usage: land.py WORK ACTOR HOLDER EXPECTED_MAIN TIP")
    land(*sys.argv[1:])
