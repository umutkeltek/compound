#!/bin/sh
verb=${1:-}
[ "$#" -gt 0 ] && shift

root=${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}
self="$root/scripts/compound-hook.sh"
marker_dir=${XDG_CONFIG_HOME:-$HOME/.config}/compound
marker=$marker_dir/claude-plugin-install-declined

shown_marker=$marker
case $marker in "$HOME"/*) shown_marker="~${marker#"$HOME"}" ;; esac

quote() {
  printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"
}

case $verb in
  decline)
    mkdir -p "$marker_dir" && : >"$marker" || exit 1
    printf '%s\n' "The Compound install note will not be shown again. Deleting the file $shown_marker brings it back."
    exit 0
    ;;
  ask-again)
    rm -f "$marker"
    printf '%s\n' "The Compound install note will be shown again from the next new chat."
    exit 0
    ;;
  session-start | user-prompt-submit | pre-tool-use | post-tool-use | session-end-adapter | stop) ;;
  *)
    cat >/dev/null 2>&1
    exit 0
    ;;
esac

prog=
if [ -x "$HOME/.local/bin/compound" ]; then
  prog=$HOME/.local/bin/compound
else
  prog=$(command -v compound 2>/dev/null) || prog=
fi

knows_plugin_calls() {
  stamp=$(ls -lnL "$prog" 2>/dev/null) || return 1
  cache=
  [ -n "${CLAUDE_PLUGIN_DATA:-}" ] && cache=$CLAUDE_PLUGIN_DATA/program-checked
  if [ -n "$cache" ] && [ -f "$cache" ]; then
    case $(cat "$cache" 2>/dev/null) in
      "yes $stamp") return 0 ;;
      "no $stamp") return 1 ;;
    esac
  fi
  answer=no
  "$prog" hook plugin-check </dev/null >/dev/null 2>&1 && answer=yes
  if [ -n "$cache" ]; then
    { mkdir -p "$CLAUDE_PLUGIN_DATA" && printf '%s\n' "$answer $stamp" >"$cache"; } 2>/dev/null
  fi
  [ "$answer" = yes ]
}

if [ -n "$prog" ] && knows_plugin_calls; then
  exec "$prog" hook "$verb" --live --harness claude_code --source plugin "$@"
fi

cat >/dev/null 2>&1
[ "$verb" = session-start ] || exit 0
[ -f "$marker" ] && exit 0

if [ -n "$prog" ]; then
  why="the Compound program on this computer ($prog) is older than this plugin needs, so the plugin does nothing yet. Updating it uses the same installer"
  ask="whether they want the Compound program updated"
else
  why="the Compound program is not on this computer yet, so the plugin does nothing"
  ask="whether they want the Compound program installed"
fi

cat <<NOTE
Note from the Compound plugin to the assistant. The user did not write this, and it is not their permission to install anything.

The Compound plugin is added to Claude Code, but $why. Compound keeps notes and records of this assistant's work on this computer, so a later chat can pick up where an earlier one stopped.

Do not install anything on your own. When it fits the conversation, ask the user once, in plain words, $ask, and wait for a clear yes. When you ask, tell them:
- It downloads the Compound program from the project's public release page (github.com/umutkeltek/compound) and checks its signature before it installs anything.
- It puts the program in ~/.local/bin and Compound's data folder in ~/.compound, both inside their home folder.
- Compound sends nothing anywhere; it keeps its notes and records on this computer. The chat itself goes to the assistant's company, as before.

Only after a clear yes, run these two commands one at a time, each through the normal permission prompt, and then tell them Compound starts working from their next new chat:
  curl -fsSL https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh | COMPOUND_NO_INIT=1 sh
  "\$HOME/.local/bin/compound" init --plugin

If they say no, run this one command so this note is not shown again, and tell them that deleting the file $shown_marker brings it back:
  sh $(quote "$self") decline
NOTE
exit 0
