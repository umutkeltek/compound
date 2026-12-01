#!/bin/sh
set -eu

compound_release_fingerprint='SHA256:iAb0Eaq9vv9CrfNRy/YbitZVbaSpwqE0wY8uf5jftRE'
compound_first_get_version=0.1.2

say() {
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
  printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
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
      say "Compound has ready-made builds for two machines only:" >&2
      say "  macOS on Apple silicon (macOS 15 or newer), and Linux on x86-64." >&2
      say "This machine is $machine. Build Compound from source instead:" >&2
      say "see \"Option B: build from source\" in docs/getting-started.md" >&2
      say "(https://github.com/$repo/blob/main/docs/getting-started.md#option-b-build-from-source)." >&2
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
  elif [ -n "${COMPOUND_GET_DIR:-}" ]; then
    version=$(awk 'NR == 2 && $1 == "version" { print $2 }' "$COMPOUND_GET_DIR/RELEASE" 2>/dev/null || :)
    [ -n "$version" ] || stop "cannot read the version from $COMPOUND_GET_DIR/RELEASE. Name it: COMPOUND_VERSION=x.y.z"
  else
    latest_url="https://github.com/$repo/releases/latest"
    final_url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$latest_url" 2>/dev/null || :)
    case "$final_url" in
      */releases/tag/v*) version=${final_url##*/releases/tag/v} ;;
      *)
        say "compound install: could not find the newest release at $latest_url." >&2
        say "Check the network, or name a version, for example:" >&2
        say "  curl -fsSL https://raw.githubusercontent.com/$repo/main/scripts/get.sh | COMPOUND_VERSION=$compound_first_get_version sh" >&2
        exit 1
        ;;
    esac
  fi
  is_stable_version "$version" || stop "COMPOUND_VERSION must be strict stable SemVer, such as $compound_first_get_version (got: $version)."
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
    curl -fsSL --proto '=https' -o "$work/$file" "$base_url/$file" ||
      stop_keep "could not download $file from $base_url."
  done
  signers_url="https://raw.githubusercontent.com/$repo/v$version/release/allowed_signers"
  curl -fsSL --proto '=https' -o "$work/allowed_signers" "$signers_url" ||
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
  if ! awk -v a="$archive" '$2 == "RELEASE" || $2 == "install-release.sh" || $2 == a { print; n++ }
    END { if (n != 3) exit 1 }' "$work/SHA256SUMS" >"$work/SHA256SUMS.used"; then
    stop_keep "the signed SHA256SUMS does not list RELEASE, install-release.sh and $archive exactly once each."
  fi
  checksums_match=yes
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$work" && sha256sum --check SHA256SUMS.used) >"$work/checksum-check.log" 2>&1 || checksums_match=no
  else
    (cd "$work" && shasum -a 256 --check SHA256SUMS.used) >"$work/checksum-check.log" 2>&1 || checksums_match=no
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
    say "compound install: the release installer stopped; its last lines are above." >&2
    say "Its full log is $log." >&2
    exit 1
  fi
  binary=$(sed -n 's/^- binary: //p' "$log" | tail -n 1)
  data=$(sed -n 's/^- home: //p' "$log" | tail -n 1)
  [ -n "$binary" ] || binary=${GOBIN:-$HOME/.local/bin}/compound
  [ -n "$data" ] || data=${COMPOUND_HOME:-$HOME/.compound}
}

run_init() {
  if [ "${COMPOUND_NO_INIT:-}" = 1 ]; then
    return 0
  fi
  say ""
  if ! "$binary" init </dev/null; then
    say "" >&2
    say "compound install: Compound is installed, but \`compound init\` did not finish. Run \`compound init\` again to see why." >&2
    exit 1
  fi
}

next_step() {
  printf '%-33s%s\n' "$1" "$2"
}

print_summary() {
  say ""
  say "Compound $version is installed."
  say "  program: $(tilde "$binary")"
  say "  data:    $(tilde "$data")   (everything stays on this computer)"
  say ""
  if [ "${COMPOUND_NO_INIT:-}" = 1 ]; then
    next_step "Connect your coding agents:" "compound init"
  else
    say "Next: open your coding agent in any project and work as usual."
  fi
  next_step "See what the last session did:" "compound receipt last"
  if [ "$version" = 0.1.2 ]; then
    next_step "Every command:" "compound --help"
  else
    next_step "Short help:" "compound help"
  fi
  next_step "Remove Compound's connection:" "compound hook uninstall --harness claude-code"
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
    say "Installing Compound $version for $platform from $COMPOUND_GET_DIR ..."
  else
    say "Downloading Compound $version for $platform ..."
  fi
  fetch_release_files
  check_release_files
  say "Signature and checksums are good. Installing ..."
  run_installer
  rm -rf "$work"
  run_init
  print_summary
}

main "$@"
