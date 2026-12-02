set -u
root=$1; run=$2; bytes=$3; want_tree=$4; limit=$5; gobin=$6; shift 6
[ "${1:-}" = "--" ] && shift
umask 022
trap 'exit 141' PIPE
case "$root" in /*) ;; *) echo "presubmit-remote: root must be absolute"; exit 96 ;; esac
case "$root" in *..*) echo "presubmit-remote: root must be clean"; exit 96 ;; esac
case "$run" in ''|*[!A-Za-z0-9_.-]*) echo "presubmit-remote: bad run id"; exit 96 ;; esac
case "$bytes" in ''|*[!0-9]*) echo "presubmit-remote: bad byte count"; exit 96 ;; esac
mkdir -p -m 700 "$root" || exit 96
homes=$HOME/.cache/compound-presubmit$root
mkdir -p -m 700 "$homes" || exit 96
dir=
for slot in 0 1 2 3; do
  exec 9>>"$root/slot-$slot.lock" || exit 96
  if flock -n 9; then dir=$root/slot-$slot; home=$homes/slot-$slot; break; fi
  exec 9>&-
done
[ -n "$dir" ] || { echo "presubmit-remote: every slot is busy"; exit 93; }
sweep() {
  for p in /proc/[0-9]*; do
    for link in cwd exe; do
      target=$(readlink "$p/$link" 2>/dev/null) || continue
      case "$target" in "$dir"|"$dir"/*|"$home"|"$home"/*) kill -KILL "${p#/proc/}" 2>/dev/null ;; esac
    done
  done
}
wipe() {
  cd / 2>/dev/null
  sweep
  chmod -R u+w "$dir" "$home" 2>/dev/null
  rm -rf "$dir" "$home"
}
wipe
trap wipe EXIT
trap 'exit 143' TERM INT HUP
mkdir -m 700 "$dir" "$home" && mkdir "$dir/src" "$dir/tmp" || exit 95
echo "$run" > "$dir/run"
timeout 600 head -c "$bytes" > "$dir/source.tar" || { echo "presubmit-remote: source transfer failed"; exit 95; }
[ "$(wc -c < "$dir/source.tar")" -eq "$bytes" ] || { echo "presubmit-remote: source transfer was short"; exit 95; }
tar -xif "$dir/source.tar" -C "$dir/src" || { echo "presubmit-remote: source transfer failed"; exit 95; }
rm -f "$dir/source.tar"
cd "$dir/src" || exit 95
gocache=$("$gobin" env GOCACHE) && gomodcache=$("$gobin" env GOMODCACHE) && gopath=$("$gobin" env GOPATH) || { echo "presubmit-remote: go env failed"; exit 95; }
export HOME="$home" GOCACHE="$gocache" GOMODCACHE="$gomodcache" GOPATH="$gopath" GOTOOLCHAIN=local GOFLAGS= GOWORK=off TMPDIR="$dir/tmp" PATH="${gobin%/*}:$PATH"
unset COMPOUND_HOME
scratch() { GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null git -c core.autocrlf=false -c core.fileMode=true -c gc.auto=0 -c user.name=presubmit -c user.email=presubmit@example.invalid "$@" 9>&-; }
scratch init -q . && scratch add -A . && scratch commit -q -m source || { echo "presubmit-remote: source commit failed"; exit 95; }
got_tree=$(scratch rev-parse 'HEAD^{tree}')
[ "$got_tree" = "$want_tree" ] || { echo "presubmit-remote: tree mismatch want=$want_tree got=$got_tree"; exit 94; }
echo "presubmit-remote: start tree=$got_tree goos=$("$gobin" env GOOS) goarch=$("$gobin" env GOARCH) go=$("$gobin" env GOVERSION) load=$(cut -d' ' -f1 /proc/loadavg)"
exec 8<&0
timeout -k 15 "$limit" "$gobin" "$@" </dev/null 8<&- 9>&- &
child=$!
heartbeat_limit=45
(
  while [ "$(timeout "$heartbeat_limit" head -c 1 <&8)" = . ]; do :; done
  kill -KILL -- "-$child" 2>/dev/null
  kill -KILL "$child" 2>/dev/null
) 9>&- &
watch=$!
wait "$child"; rc=$?
kill "$watch" 2>/dev/null
echo "presubmit-remote: end exit=$rc load=$(cut -d' ' -f1 /proc/loadavg)"
exit "$rc"
