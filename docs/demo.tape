# Records docs/demo.gif with Charm's VHS (https://github.com/charmbracelet/vhs),
# v0.10.0 or newer.
#
# The recording runs against a throwaway HOME and a PATH holding only the
# demo binaries, so nothing from the recording machine shows up or gets
# adopted. From the repo root:
#
#   DEMO=$(mktemp -d "$HOME/.dittybag-demo.XXXX")
#   mkdir "$DEMO/bin" "$DEMO/home"
#   CGO_ENABLED=0 go build -o "$DEMO/bin/dittybag" .
#   for c in mkdir clear; do ln -s "$(command -v $c)" "$DEMO/bin/$c"; done
#   DEMO_BIN="$DEMO/bin" DEMO_HOME="$DEMO/home" vhs docs/demo.tape
#   rm -rf "$DEMO"

Output docs/demo.gif

Set Shell bash
Set FontSize 16
Set Width 1200
Set Height 600
Set Padding 16
Set Theme "Catppuccin Mocha"
Set TypingSpeed 70ms

Env PS1 "$ "

Hide
Type 'export HOME="$DEMO_HOME" PATH="$DEMO_BIN"; unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME KREW_ROOT KUBECONFIG TALOSCONFIG GITHUB_TOKEN GH_TOKEN DEMO_HOME DEMO_BIN; cd && clear'
Enter
Show

# First run: nothing installed, so a starter set is ticked.
Type "dittybag"
Sleep 500ms
Enter
Wait+Screen@30s /not installed/
Sleep 3s

# Look around the tabs.
Tab
Sleep 1.5s
Tab
Sleep 1.5s
Tab
Sleep 1.5s
Tab
Sleep 1s

# Tick flux (ticked tools are listed first).
Down 7
Sleep 600ms
Space
Sleep 1.5s

# Find talosctl and pick an exact version.
Type "/talos"
Sleep 500ms
Enter
Sleep 800ms
Enter
Wait+Screen@60s /1\.\d+\.\d+/
Sleep 1s
Down 2
Sleep 800ms
Enter
Sleep 2s
Escape
Sleep 2s

# Review the plan, apply it.
Type "s"
Sleep 4s
Type "y"
Wait+Screen@180s /Done:/
Sleep 4s
Hide
Enter
Type "q"
Sleep 1s
