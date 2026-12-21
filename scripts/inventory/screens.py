import argparse
import hashlib
import json
import os
import pathlib
import subprocess
import tempfile


def history(repo, directory, app, index):
    folder = pathlib.PurePosixPath(directory)
    if folder.is_absolute() or ".." in folder.parts or not folder.parts:
        raise ValueError("expected a relative baseline folder")

    def git(*args):
        return subprocess.check_output(["git", "--literal-pathspecs", "-C", repo, *args])

    commits = git("log", "--reverse", "--format=%H %cI", "HEAD", "--", directory).decode().splitlines()
    if not commits:
        raise ValueError("no committed baseline history")
    records = []
    hashes = {}
    for line in commits:
        rev, at = line.split()
        for entry in git("ls-tree", "-rz", rev, "--", directory).split(b"\0"):
            if not entry:
                continue
            meta, name = entry.split(b"\t", 1)
            mode, kind, oid = meta.decode().split()
            if kind != "blob" or mode == "120000" or not name.endswith(b".png") or name.endswith(b".diff.png"):
                continue
            path = pathlib.PurePosixPath(os.fsdecode(name))
            if oid not in hashes:
                data = git("cat-file", "blob", oid)
                if not data.startswith(b"\x89PNG\r\n\x1a\n"):
                    raise ValueError(f"missing PNG bytes for {path}")
                hashes[oid] = hashlib.sha256(data).hexdigest()
            rel = path.relative_to(folder)
            records.append(dict(event="filed", job="screens", app=app, at=at, reference_revision=rev,
                                sha256=hashes[oid], flow="baseline", state=rel.stem,
                                device=rel.parts[0] if len(rel.parts) > 1 else "",
                                nas=f"git:{rev}:{path}"))
    if not records:
        raise ValueError("no baseline images")
    target = pathlib.Path(index)
    target.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=target.parent, mode="w", delete=False) as f:
        for record in records:
            print(json.dumps(record), file=f)
    os.replace(f.name, target)
    return len(records)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    for name in ["repo", "directory", "app", "index"]:
        parser.add_argument("--" + name, required=True)
    print(history(**vars(parser.parse_args())), "reference records")
