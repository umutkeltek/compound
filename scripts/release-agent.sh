#!/bin/sh
set -eu
version=${1:?usage: scripts/release-agent.sh VERSION OUT_DIR}
out=${2:?usage: scripts/release-agent.sh VERSION OUT_DIR}
case $version in *[!0-9.]* | "") echo "VERSION must be MAJOR.MINOR.PATCH" >&2; exit 2 ;; esac
cd "$(dirname "$0")/.."
test -z "$(git status --porcelain --untracked-files=no)" || { echo "commit first: the archive must match a commit" >&2; exit 1; }
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
name=compound-agent_${version}_linux_amd64.tar.gz
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.version=$version" -o "$work/compound-agent" ./cmd/compound-agent
python3 -I - "$work/compound-agent" "$out/$name" <<'PY'
import gzip, sys, tarfile
source, target = sys.argv[1:]
with open(target, "wb") as raw, gzip.GzipFile("", "wb", 9, raw, mtime=0) as packed:
    with tarfile.open(fileobj=packed, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        entry = tarfile.TarInfo("compound-agent")
        with open(source, "rb") as binary:
            entry.size = len(binary.read())
            entry.mode = 0o755
            binary.seek(0)
            archive.addfile(entry, binary)
PY
cd "$out"
if command -v sha256sum >/dev/null; then sha256sum "$name"; else shasum -a 256 "$name"; fi > "$name.sha256"
echo "commit $(git -C "$OLDPWD" rev-parse HEAD)"
cat "$name.sha256"
