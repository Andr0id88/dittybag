# Records docs/demo.gif with Charm's VHS (https://github.com/charmbracelet/vhs),
# v0.10.0 or newer.
#
# The recording runs against a throwaway HOME and a PATH holding only the
# demo binaries, so nothing from the recording machine shows up or gets
# adopted. GitHub is asked without a token (60 lookups an hour; one take
# uses about 15). From the repo root:
#
#   DEMO=$(mktemp -d "$HOME/.dittybag-demo.XXXX")
#   mkdir "$DEMO/bin" "$DEMO/home"
#   CGO_ENABLED=0 go build -ldflags "-X main.version=v0.2.0" -o "$DEMO/bin/dittybag" .
#   for c in mkdir clear; do ln -s "$(command -v $c)" "$DEMO/bin/$c"; done
#   DEMO_BIN="$DEMO/bin" DEMO_HOME="$DEMO/home" vhs docs/demo.tape
#   rm -rf "$DEMO"

Output docs/demo.gif

Set Shell bash
Set FontSize 15
Set Width 1264
Set Height 640
Set Padding 14
Set Framerate 20
Set Theme "Catppuccin Mocha"
Set TypingSpeed 70ms

Env PS1 "$ "

Hide
Type 'export HOME="$DEMO_HOME" PATH="$DEMO_HOME/.local/bin:$DEMO_BIN"; unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME KREW_ROOT KUBECONFIG TALOSCONFIG GITHUB_TOKEN GH_TOKEN DITTYBAG_NO_MOUSE DEMO_HOME DEMO_BIN; cd && clear'
Enter
Show

# First run on an empty machine: a starter set is ticked.
Type "dittybag"
Sleep 300ms
Enter
Sleep 1.5s

# The version lookups take a few seconds; skip the wait.
Hide
Wait+Screen@60s /kubectx +latest +will install/
Show
Sleep 1.5s

# The details pane follows the cursor.
Down
Sleep 800ms
Down
Sleep 800ms

# Filter, then tick three more tools.
Type "/kube"
Sleep 400ms
Enter
Sleep 600ms
Down 4
Sleep 300ms
Space
Sleep 300ms
Down
Space
Sleep 300ms
Down
Space
Wait+Screen@60s /kubens\* +latest +will install/
Sleep 1s

# Pin kubectl to an older release in the version picker.
Up 4
Sleep 500ms
Enter
Wait+Screen@60s /Pick a version of kubectl/
Sleep 1.2s
Down
Sleep 400ms
Down
Sleep 600ms
Enter
Sleep 1.5s
Escape
Sleep 500ms

# Review the plan and apply it: downloads run three at a time.
Type "s"
Wait+Screen@10s /Review changes/
Sleep 2s
Type "y"
Wait+Screen@180s /Done in/
Sleep 2.5s

Hide
Type "q"
Sleep 1s
