# Records docs/demo.gif with Charm's VHS (https://github.com/charmbracelet/vhs),
# v0.10.0 or newer.
#
# The recording runs against a throwaway HOME and a PATH holding only the
# demo binaries, so nothing from the recording machine shows up or gets
# adopted, and no real crontab is read. GitHub is asked without a token
# (60 lookups an hour; one take uses about 15). VHS cannot write its
# Output inside a dot-directory, so run it from the repo root and keep the
# demo directory's name free of dots:
#
#   DEMO="$HOME/kgeardemo$$"
#   mkdir -p "$DEMO/bin" "$DEMO/home"
#   CGO_ENABLED=0 go build -ldflags "-X main.version=v0.1.0" -o "$DEMO/bin/kgear" .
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
Type 'export HOME="$DEMO_HOME" PATH="$DEMO_HOME/.local/bin:$DEMO_BIN"; unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME KREW_ROOT KUBECONFIG TALOSCONFIG GITHUB_TOKEN GH_TOKEN KGEAR_THEME KGEAR_NO_MOUSE NO_COLOR DEMO_HOME DEMO_BIN; cd && clear'
Enter
Show

# First run on an empty machine: the welcome card, with a starter set ticked.
Type "kgear"
Sleep 300ms
Enter
Wait+Screen@10s /press any key to continue/
Sleep 1.8s

# Any key continues to the CLIs tab. The version lookups take a few
# seconds; skip the wait.
Hide
Space
Wait+Screen@60s /kubectx +latest +will install/
Show
Sleep 1.5s

# The details pane follows the cursor.
Down
Sleep 700ms
Down
Sleep 700ms

# Filter, then tick two more tools.
Type "/kube"
Sleep 400ms
Enter
Sleep 700ms
Down 5
Sleep 300ms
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
Sleep 1s
Down@250ms 5
Sleep 600ms
Enter
Sleep 1.5s
Escape
Sleep 800ms

# Review the plan and apply it: downloads run three at a time.
Type "s"
Wait+Screen@10s /Review changes/
Sleep 2s
Type "y"
Wait+Screen@30s /MB.s/
Sleep 4s

# Skip the rest of the downloads.
Hide
Wait+Screen@180s /Done in/
Show
Sleep 2.5s

# Home: the cards and the next steps.
Enter
Sleep 300ms
Type "1"
Sleep 2.5s

# T cycles the themes: terminal, mono, then back to kgear.
Type "T"
Sleep 1.5s
Type "T"
Sleep 1.2s
Type "T"
Sleep 1.2s

Hide
Type "q"
Sleep 1s
