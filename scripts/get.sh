#!/bin/sh
{
set -eu

compound_release_fingerprint='SHA256:iAb0Eaq9vv9CrfNRy/YbitZVbaSpwqE0wY8uf5jftRE'
compound_first_get_version=0.1.3

out() {
  printf '%s\n' "$*"
}

stop() {
  printf 'compound install: %s\n' "$*" >&2
  exit 1
}

stop_keep() {
  printf 'compound install: %s\n' "$1" >&2
  printf 'Nothing was installed. The files are kept in %s\n' "$work" >&2
  exit 1
}

need_tool() {
  command -v "$1" >/dev/null 2>&1 && return 0
  if [ "$1" = ssh-keygen ]; then
    stop "this install needs ssh-keygen to check the release signature, and it is not on this machine. On Linux it comes with the openssh-client package."
  fi
  stop "this install needs $1, and it is not on this machine. Install $1, then run this again."
}

is_stable_version() {
  case "$1" in
    *[!0-9.]* | .* | *. | *..* | *.*.*.* | 0[0-9]* | *.0[0-9]*) return 1 ;;
    *.*.*) return 0 ;;
  esac
  return 1
}

version_at_least() {
  printf '%s %s\n' "$1" "$2" | awk '{
    split($1, a, "."); split($2, b, ".")
    for (i = 1; i <= 3; i++) {
      if (a[i] + 0 > b[i] + 0) exit 0
      if (a[i] + 0 < b[i] + 0) exit 1
    }
    exit 0
  }'
}

download() {
  curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 20 --speed-limit 1024 --speed-time 60 "$@"
}

tilde() {
  case "$1" in
    "$HOME") printf '~\n' ;;
    "$HOME"/*) printf '~%s\n' "${1#"$HOME"}" ;;
    *) printf '%s\n' "$1" ;;
  esac
}

pick_platform() {
  machine="$(uname -s)/$(uname -m)"
  case "$machine" in
    Darwin/arm64) platform=darwin_arm64 ;;
    Linux/x86_64 | Linux/amd64) platform=linux_amd64 ;;
    *)
      out "Compound has ready-made builds for two machines only:" >&2
      out "  macOS on Apple silicon (macOS 15 or newer), and Linux on x86-64." >&2
      out "This machine is $machine. Build Compound from source instead:" >&2
      out "see \"Option B: build from source\" in docs/getting-started.md" >&2
      out "(https://github.com/$repo/blob/main/docs/getting-started.md#option-b-build-from-source)." >&2
      exit 1
      ;;
  esac
  if [ "$platform" = darwin_arm64 ] && command -v sw_vers >/dev/null 2>&1; then
    macos=$(sw_vers -productVersion 2>/dev/null || printf '0')
    case "${macos%%.*}" in
      '' | *[!0-9]*) ;;
      *)
        if [ "${macos%%.*}" -lt 15 ]; then
          stop "Compound needs macOS 15 or newer; this Mac runs macOS $macos. Build from source instead: see docs/getting-started.md."
        fi
        ;;
    esac
  fi
}

pick_version() {
  if [ -n "${COMPOUND_VERSION:-}" ]; then
    version=$COMPOUND_VERSION
    version_from=COMPOUND_VERSION
  elif [ -n "${COMPOUND_GET_DIR:-}" ]; then
    version=$(awk 'NR == 2 && $1 == "version" { print $2 }' "$COMPOUND_GET_DIR/RELEASE" 2>/dev/null || :)
    [ -n "$version" ] || stop "cannot read the version from $COMPOUND_GET_DIR/RELEASE. Name it: COMPOUND_VERSION=x.y.z"
    version_from="the RELEASE file in $COMPOUND_GET_DIR"
  else
    latest_url="https://github.com/$repo/releases/latest"
    version_from="the newest-release lookup ($latest_url)"
    final_url=$(download -I -o /dev/null -w '%{url_effective}' "$latest_url" 2>/dev/null || :)
    case "$final_url" in
      */releases/tag/v*) version=${final_url##*/releases/tag/v} ;;
      *)
        out "compound install: could not find the newest release at $latest_url." >&2
        out "Check the network, or name a version, for example:" >&2
        out "  curl -fsSL https://raw.githubusercontent.com/$repo/main/scripts/get.sh | COMPOUND_VERSION=$compound_first_get_version sh" >&2
        exit 1
        ;;
    esac
  fi
  is_stable_version "$version" || stop "the version from $version_from must be strict stable SemVer, such as $compound_first_get_version (got: $version)."
  version_at_least "$version" "$compound_first_get_version" ||
    stop "Compound $version is older than $compound_first_get_version, the first release this script installs. Pick $compound_first_get_version or newer."
}

fetch_release_files() {
  if [ -n "${COMPOUND_GET_DIR:-}" ]; then
    for file in RELEASE SHA256SUMS SHA256SUMS.sig install-release.sh "$archive" allowed_signers; do
      if [ ! -f "$COMPOUND_GET_DIR/$file" ] || [ -L "$COMPOUND_GET_DIR/$file" ]; then
        stop_keep "$COMPOUND_GET_DIR has no regular file named $file."
      fi
      cp "$COMPOUND_GET_DIR/$file" "$work/$file" || stop_keep "cannot copy $file from $COMPOUND_GET_DIR."
    done
    return 0
  fi
  base_url="https://github.com/$repo/releases/download/v$version"
  for file in RELEASE SHA256SUMS SHA256SUMS.sig install-release.sh "$archive"; do
    download -o "$work/$file" "$base_url/$file" ||
      stop_keep "could not download $file from $base_url."
  done
  signers_url="https://raw.githubusercontent.com/$repo/v$version/release/allowed_signers"
  download -o "$work/allowed_signers" "$signers_url" ||
    stop_keep "could not download the signing key from $signers_url."
}

check_release_files() {
  key=$(awk 'NF { n++; k = $3 " " $4 } END { if (n == 1) print k }' "$work/allowed_signers")
  if [ -z "$key" ]; then
    stop_keep "the signing key does not match: allowed_signers must hold exactly one key line, and this one does not. Compound releases are signed by $compound_release_fingerprint (see SECURITY.md)."
  fi
  fingerprint=$(printf '%s\n' "$key" | ssh-keygen -lf - 2>/dev/null | awk '{print $2}')
  if [ "$fingerprint" != "$compound_release_fingerprint" ]; then
    stop_keep "the signing key does not match: allowed_signers holds ${fingerprint:-no readable key}, but Compound releases are signed by $compound_release_fingerprint (see SECURITY.md)."
  fi
  printf 'compound-release namespaces="compound-release" %s\n' "$key" >"$work/signers.checked"
  if ! (cd "$work" && ssh-keygen -Y verify -f signers.checked -I compound-release -n compound-release -s SHA256SUMS.sig < SHA256SUMS) >"$work/signature-check.log" 2>&1; then
    stop_keep "the signing key does not match: SHA256SUMS.sig is not a valid signature of SHA256SUMS by the Compound release key. Details: $work/signature-check.log"
  fi
  if ! awk -v a="$archive" '$2 == "RELEASE" || $2 == "install-release.sh" || $2 == a { print; n[$2]++ }
    END { if (n["RELEASE"] != 1 || n["install-release.sh"] != 1 || n[a] != 1) exit 1 }' "$work/SHA256SUMS" >"$work/SHA256SUMS.used"; then
    stop_keep "the signed SHA256SUMS does not list RELEASE, install-release.sh and $archive exactly once each."
  fi
  checksums_match=yes
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$work" && sha256sum -c SHA256SUMS.used) >"$work/checksum-check.log" 2>&1 || checksums_match=no
  else
    (cd "$work" && shasum -a 256 -c SHA256SUMS.used) >"$work/checksum-check.log" 2>&1 || checksums_match=no
  fi
  if [ "$checksums_match" != yes ]; then
    failed=$(sed -n 's/: FAILED.*$//p' "$work/checksum-check.log" | tr '\n' ' ')
    stop_keep "these files do not match the signed checksums: ${failed:-see $work/checksum-check.log}"
  fi
}

run_installer() {
  log=$work/install.log
  if ! COMPOUND_VERSION="$version" COMPOUND_RELEASE_TARBALL="$work/$archive" sh "$work/install-release.sh" </dev/null >"$log" 2>&1; then
    tail -n 40 "$log" >&2
    out "compound install: the release installer stopped; its last lines are above." >&2
    out "Its full log is $log." >&2
    exit 1
  fi
  binary=$(sed -n 's/^- binary: //p' "$log" | tail -n 1)
  data=$(sed -n 's/^- home: //p' "$log" | tail -n 1)
  [ -n "$binary" ] || binary=${GOBIN:-$HOME/.local/bin}/compound
  [ -n "$data" ] || data=${COMPOUND_HOME:-$HOME/.compound}
}

program_word() {
  case "${binary#"$HOME"/}" in
    *[!A-Za-z0-9_./+-]*) printf "'%s'\n" "$(printf '%s' "$binary" | sed "s/'/'\\\\''/g")" ;;
    *) tilde "$binary" ;;
  esac
}

pick_command() {
  case ":$PATH:" in
    *":${binary%/*}:"*) cmd=compound ;;
    *) cmd=$(program_word) ;;
  esac
}

link_program() {
  standard=$HOME/.local/bin/compound
  init_word=init
  if version_at_least "$version" 0.1.5 && [ "$data" != "$HOME/.compound" ]; then
    init_word='init --force'
  fi
  case "$binary" in
    "$standard") return 0 ;;
    /*) ;;
    *) return 0 ;;
  esac
  if [ -e "$standard" ] || [ -L "$standard" ]; then
    [ "$standard" -ef "$binary" ] && return 0
    out "Another Compound is at $(tilde "$standard"). It was left as it is, and only that one may connect your assistants." >&2
    out "To use the new one, move that file away and run this install again." >&2
    return 0
  fi
  if mkdir -p "$HOME/.local/bin" && ln -s "$binary" "$standard"; then
    out "Linked $(tilde "$standard") to the program, so it may connect your assistants."
  fi
}

run_init() {
  wired=
  if [ "${COMPOUND_NO_INIT:-}" = 1 ]; then
    return 0
  fi
  out ""
  {
    init_status=0
    "$binary" $init_word </dev/null || init_status=$?
    printf '%s\n' "$init_status" >"$work/init.status"
  } | tee "$work/init.log"
  wired=$(awk '
    /^Claude Code: (wired|already wired) [(]/ { print "claude-code" }
    /^Codex: (wired|already wired) [(]/ { print "codex" }
    /^OpenCode: (wired|already wired) [(]/ { print "opencode" }
    /^oh-my-pi: (wired|already wired) [(]/ { print "oh-my-pi" }
  ' "$work/init.log")
  if [ "$(cat "$work/init.status" 2>/dev/null || :)" != 0 ]; then
    rm -rf "$work"
    out "" >&2
    out "compound install: Compound $version is installed, but connecting your coding agents did not finish; the reason is above." >&2
    out "When that is fixed, run: $cmd $init_word" >&2
    exit 1
  fi
}

next_step() {
  printf '%-33s%s\n' "$1" "$2"
}

print_summary() {
  out ""
  out "Compound $version is installed."
  out "  program: $(tilde "$binary")"
  out "  data:    $(tilde "$data")   (everything stays on this computer)"
  out ""
  if [ "${COMPOUND_NO_INIT:-}" = 1 ]; then
    next_step "Connect your coding agents:" "$cmd $init_word"
  elif [ -n "$wired" ]; then
    out "Next: start a new chat with your assistant in any folder and work as usual."
  else
    out "Next: install a supported coding agent (Claude Code, Codex, OpenCode or oh-my-pi), open it once, then run: $cmd $init_word"
  fi
  next_step "See what the last session did:" "$cmd receipt last"
  next_step "Short help:" "$cmd help"
  label="Remove Compound's connection:"
  for harness in $wired; do
    next_step "$label" "$cmd hook uninstall --harness $harness"
    label=
  done
  if [ -n "$wired" ]; then
    next_step "Turn it off for every assistant:" "$cmd hook uninstall"
  fi
}

main() {
  [ -n "${HOME:-}" ] || stop "HOME is not set."
  repo=${COMPOUND_RELEASE_REPOSITORY:-umutkeltek/compound}
  printf '%s\n' "$repo" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$' ||
    stop "COMPOUND_RELEASE_REPOSITORY must look like owner/name (got: $repo)."
  pick_platform
  for tool in ssh-keygen tar gzip awk; do
    need_tool "$tool"
  done
  if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
    stop "this install needs sha256sum or shasum to check the downloads, and neither is on this machine."
  fi
  if [ -z "${COMPOUND_GET_DIR:-}" ]; then
    need_tool curl
  fi
  pick_version
  archive="compound_${version}_${platform}.tar.gz"
  work=$(mktemp -d "${TMPDIR:-/tmp}/compound-get.XXXXXX") || stop "cannot create a temporary folder."
  if [ -n "${COMPOUND_GET_DIR:-}" ]; then
    out "Installing Compound $version for $platform from $COMPOUND_GET_DIR ..."
  else
    out "Downloading Compound $version for $platform ..."
  fi
  fetch_release_files
  check_release_files
  out "Signature and checksums are good. Installing ..."
  run_installer
  pick_command
  link_program
  run_init
  rm -rf "$work"
  print_summary
}

main "$@"
}
