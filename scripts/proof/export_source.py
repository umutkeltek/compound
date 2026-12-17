import os
import subprocess
import sys
import tarfile
from pathlib import Path


def export_source(root, destination):
    destination = Path(destination)
    if root.is_symlink() or destination.is_symlink() or destination.parent.is_symlink():
        raise SystemExit("Cannot export through a symlink lane or archive")
    root = root.resolve(strict=True)
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith("GIT_")}
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_NO_LAZY_FETCH="1")
    git = ["git", "--no-replace-objects", "-c", "core.fsmonitor=false"]
    index = subprocess.check_output([*git, "ls-files", "--stage", "-z"], cwd=root, env=env)
    if not index:
        raise SystemExit("No indexed source files")
    empty = subprocess.check_output(
        [*git, "hash-object", "-t", "tree", "--stdin"], input=b"", cwd=root, env=env,
    ).strip()
    staged = set(subprocess.check_output(
        [*git, "diff", "--cached", "--ita-invisible-in-index", "--no-renames", "--name-only", "-z", empty, "--"],
        cwd=root, env=env,
    ).split(b"\0"))
    with subprocess.Popen(
        [*git, "cat-file", "--batch"],
        cwd=root, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
    ) as blobs, tarfile.open(destination, "w") as archive:
        for entry in index.rstrip(b"\0").split(b"\0"):
            info, name = entry.split(b"\t", 1)
            mode, oid, stage = info.split()
            path = Path(os.fsdecode(name))
            if stage != b"0" or mode not in (b"100644", b"100755", b"120000"):
                raise SystemExit(f"Cannot export unmerged path or submodule: {path}")
            if name not in staged:
                raise SystemExit(f"intent-to-add path {path}: stage or remove it")
            blobs.stdin.write(oid + b"\n")
            blobs.stdin.flush()
            header = blobs.stdout.readline().split()
            if len(header) != 3 or header[:2] != [oid, b"blob"]:
                raise SystemExit(f"Cannot read index blob: {path}")
            member = tarfile.TarInfo(str(path))
            member.mode = 0o777 if mode == b"120000" else int(mode, 8) & 0o777
            size = int(header[2])
            if mode == b"120000":
                member.type = tarfile.SYMTYPE
                member.linkname = os.fsdecode(blobs.stdout.read(size))
                archive.addfile(member)
            else:
                member.size = size
                archive.addfile(member, blobs.stdout)
            if blobs.stdout.read(1) != b"\n":
                raise SystemExit(f"Incomplete index blob: {path}")
    if blobs.returncode:
        raise SystemExit("Git failed to read indexed source")


if __name__ == "__main__":
    export_source(Path(sys.argv[1]), sys.argv[2])
