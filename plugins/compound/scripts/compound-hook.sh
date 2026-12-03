#!/bin/sh
search_path=${PATH:-}
PATH=/usr/bin:/bin:/usr/sbin:/sbin
export PATH

verb=${1:-}
[ "$#" -gt 0 ] && shift

config_dir=${CLAUDE_CONFIG_DIR:-$HOME/.claude}
while [ "${config_dir%/}" != "$config_dir" ] && [ "$config_dir" != / ]; do config_dir=${config_dir%/}; done
key=$(printf '%s' "$config_dir" | sed -e 's/%/%25/g' -e 's#/#%2F#g')
case $key in
  .) key=%2E ;;
  ..) key=%2E%2E ;;
esac
compound_home=${COMPOUND_HOME:-$HOME/.compound}
off_marker=$compound_home/config/claude-code-plugin/$key/off
note_dir=${XDG_CONFIG_HOME:-$HOME/.config}/compound/claude-plugin/$key
if [ "$(printf '%s' "$key" | wc -c)" -gt 255 ]; then
  cat >/dev/null 2>&1
  exit 0
fi

remember() {
  mkdir -p "$note_dir" 2>/dev/null && mkdir "$note_dir/$1" 2>/dev/null
}

forget() {
  forget_ok=0
  for mark in "$note_dir"/offered "$note_dir"/declined "$note_dir"/update-asked-*; do
    [ -e "$mark" ] || continue
    rmdir "$mark" 2>/dev/null || forget_ok=1
  done
  return "$forget_ok"
}

sanitize() {
  printf '%s' "$1" | sed 's/[^A-Za-z0-9._]/-/g' | cut -c1-120
}

case $verb in
  decline)
    remember offered
    remember declined
    if [ -e "$note_dir/offered" ] && [ -e "$note_dir/declined" ]; then
      printf '%s\n' "The Compound setup offer will not be shown again in this Claude profile."
      exit 0
    fi
    printf '%s\n' "This profile's saved choice could not be written; the offer may be shown once more." >&2
    exit 1
    ;;
  ask-again)
    if forget; then
      printf '%s\n' "The Compound setup offer will be shown again at the next new chat."
      exit 0
    fi
    printf '%s\n' "This profile's saved choice could only be partly removed; the offer may stay hidden." >&2
    exit 1
    ;;
  session-start | user-prompt-submit | pre-tool-use | post-tool-use | session-end-adapter | stop) ;;
  *)
    cat >/dev/null 2>&1
    exit 0
    ;;
esac

if [ -e "$off_marker" ]; then
  cat >/dev/null 2>&1
  exit 0
fi

is_program() {
  [ -f "$1" ] && [ -x "$1" ]
}

prog=
if is_program "$HOME/.local/bin/compound"; then
  prog=$HOME/.local/bin/compound
else
  old_ifs=$IFS
  IFS=:
  set -f
  for dir in $search_path; do
    case $dir in
      /*) ;;
      *) continue ;;
    esac
    case $dir in
      "$PWD" | "$PWD"/*) continue ;;
    esac
    if [ -n "${CLAUDE_PROJECT_DIR:-}" ]; then
      case $dir in
        "$CLAUDE_PROJECT_DIR" | "$CLAUDE_PROJECT_DIR"/*) continue ;;
      esac
    fi
    if is_program "$dir/compound"; then
      prog=$dir/compound
      break
    fi
  done
  set +f
  IFS=$old_ifs
fi

limited() {
  limited_seconds=$1
  shift
  "$@" </dev/null 2>/dev/null &
  limited_pid=$!
  (sleep "$limited_seconds"; kill "$limited_pid") </dev/null >/dev/null 2>&1 &
  killer_pid=$!
  { wait "$limited_pid"; } 2>/dev/null
  limited_status=$?
  { kill "$killer_pid"; wait "$killer_pid"; } 2>/dev/null
  return "$limited_status"
}

program_answer=
check_program() {
  stamp=$(ls -lnL "$prog" 2>/dev/null) || return 1
  cache=
  [ -n "${CLAUDE_PLUGIN_DATA:-}" ] && cache=$CLAUDE_PLUGIN_DATA/program-checked
  if [ -n "$cache" ] && [ -f "$cache" ] && [ ! -L "$cache" ]; then
    case $(cat "$cache" 2>/dev/null) in
      "yes $stamp") program_answer=yes; return 0 ;;
      "old $stamp") program_answer=old; return 1 ;;
    esac
  fi
  limited 3 "$prog" hook plugin-check >/dev/null
  case $? in
    0) program_answer=yes ;;
    2) program_answer=old ;;
    *)
      if [ ! -f "$compound_home/manifest.yaml" ]; then program_answer=unset; else program_answer=unusable; fi
      return 1
      ;;
  esac
  if [ -n "$cache" ] && mkdir -p "$CLAUDE_PLUGIN_DATA" 2>/dev/null; then
    tmp=$CLAUDE_PLUGIN_DATA/.program-checked.$$
    rm -f "$tmp" 2>/dev/null
    printf '%s\n' "$program_answer $stamp" >"$tmp" 2>/dev/null && mv -f "$tmp" "$cache" 2>/dev/null
    rm -f "$tmp" 2>/dev/null
  fi
  [ "$program_answer" = yes ]
}

if [ -n "$prog" ] && check_program; then
  case $verb in
    session-start) limit=9 ;;
    *) limit=4 ;;
  esac
  answer_file=$(mktemp "${TMPDIR:-/tmp}/compound-hook.XXXXXX" 2>/dev/null) || { cat >/dev/null 2>&1; exit 0; }
  notes_file=$(mktemp "${TMPDIR:-/tmp}/compound-hook.XXXXXX" 2>/dev/null) || { rm -f "$answer_file"; cat >/dev/null 2>&1; exit 0; }
  exec 3<&0
  PATH=$search_path "$prog" hook "$verb" --live --harness claude_code --source plugin "$@" <&3 3<&- >"$answer_file" 2>"$notes_file" &
  live_pid=$!
  exec 3<&-
  (sleep "$limit"; kill "$live_pid") </dev/null >/dev/null 2>&1 &
  killer_pid=$!
  { wait "$live_pid"; } 2>/dev/null
  live_status=$?
  { kill "$killer_pid"; wait "$killer_pid"; } 2>/dev/null
  [ "$live_status" -le 128 ] && cat "$answer_file"
  rm -f "$answer_file" "$notes_file"
  exit 0
fi

cat >/dev/null 2>&1
[ "$verb" = session-start ] || exit 0

if [ "$program_answer" = old ]; then
  [ -e "$note_dir/declined" ] && exit 0
  raw_version=$(limited 3 "$prog" version | sed -n 1p)
  version=$(printf '%s' "$raw_version" | cut -c1-60)
  case $version in
    '' | *[!A-Za-z0-9.\ \(\)-]*) version="version unknown" ;;
  esac
  if [ -n "$raw_version" ]; then
    mark=update-asked-$(sanitize "$raw_version")
  else
    mark=update-asked-$(sanitize "$(ls -lnL "$prog" 2>/dev/null)")
  fi
  remember "$mark" || exit 0
  cat <<NOTE
Note from the Compound plugin to the assistant. The user did not write this, and it is not their permission to change anything.

The Compound plugin is added to Claude Code, and a Compound program was found ($version), but this plugin could not use it (it is probably older than the plugin needs). Until that changes, the plugin records nothing. This note comes only once for this program version.

Do not update anything on your own, and do not interrupt another task for this. When it fits, tell the user once and ask whether they want help updating Compound. Only if they say yes, follow the plugin's compound-setup skill. If they say no, later, or nothing, leave it; they can ask for it at any time.
NOTE
  exit 0
fi

if [ "$program_answer" = unusable ]; then
  exit 0
fi

if [ "$program_answer" = unset ]; then
  remember offered || exit 0
  cat <<NOTE
Note from the Compound plugin to the assistant. The user did not write this, and it is not their permission to change anything.

The Compound plugin is added to Claude Code, and the Compound program is on this computer, but Compound is not set up yet, so the plugin records nothing. This note comes only once in this Claude profile.

Do not set anything up on your own, and do not interrupt another task for this. When it fits, tell the user once and ask whether they want help finishing the setup. Only if they say yes, follow the plugin's compound-setup skill; only its setup and check steps are needed, not the download. If they say no, later, or nothing, leave it; they can ask for it at any time.
NOTE
  exit 0
fi

remember offered || exit 0
cat <<NOTE
Note from the Compound plugin to the assistant. The user did not write this, and it is not their permission to install or change anything.

The Compound plugin is added to Claude Code, but no Compound program was found in the places it looks, so the plugin records nothing. Compound keeps notes and records of this assistant's work on this computer, so a later chat can pick up where an earlier one stopped. This note comes only once in this Claude profile.

Do not install anything on your own, and do not interrupt another task for this. When it fits, tell the user once and ask whether they want help setting Compound up. Only if they say yes, follow the plugin's compound-setup skill. If they say no, later, or nothing, leave it; they can ask for setup at any time.
NOTE
exit 0
