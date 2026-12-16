import os
import stat
import subprocess
import sys
import tarfile
from pathlib import Path


def export_source(root, destination):
    root = root.resolve(strict=True)
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith("GIT_")}
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
    index = subprocess.check_output(
        ["git", "-c", "core.fsmonitor=false", "ls-files", "--stage", "-z"],
        cwd=root, env=env,
    )
    if not index:
        raise SystemExit("No indexed source files")
    with tarfile.open(destination, "w") as archive:
        for entry in index.rstrip(b"\0").split(b"\0"):
            info, name = entry.split(b"\t", 1)
            mode, _, stage = info.split()
            path = Path(os.fsdecode(name))
            if stage != b"0" or mode == b"160000":
                raise SystemExit(f"Cannot export unmerged path or submodule: {path}")
            source = root / path
            if source.parent.resolve() != source.parent:
                raise SystemExit(f"Source parent is a symlink: {path}")
            try:
                kind = source.lstat().st_mode
            except FileNotFoundError:
                continue
            if not (stat.S_ISREG(kind) or stat.S_ISLNK(kind)):
                raise SystemExit(f"Expected a file or symlink: {path}")
            archive.add(source, arcname=str(path), recursive=False)


if __name__ == "__main__":
    export_source(Path(sys.argv[1]), sys.argv[2])
