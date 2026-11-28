Output assets/demo.gif

Set Shell "zsh"
Set FontFamily "JetBrains Mono"
Set FontSize 15
Set Width 1360
Set Height 900
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 22ms
Set Framerate 24
Set CursorBlink true

Type "setopt interactive_comments"
Enter
Sleep 200ms

Type "go build -o reprogate ./cmd/reprogate && export PATH=$PWD:$PATH"
Enter
Sleep 1s

Type "# fixture: v1 correct, v2 carries a real regression"
Enter
Sleep 300ms
Type "bash examples/buggy-lib/make-fixture.sh /tmp/reprogate-demo"
Enter
Sleep 2s

Type "# example check: the real bundle flips, the plausible one does not"
Enter
Sleep 300ms
Type "bash examples/buggy-lib/check-differential.sh /tmp/reprogate-demo"
Enter
Sleep 2s

Type "cd /tmp/reprogate-demo"
Enter
Sleep 500ms

Type "# no Docker daemon here: the gate refuses to execute anything"
Enter
Sleep 300ms
Type "reprogate judge --report reports/genuine.md --repro repro/genuine/ --control v1"
Enter
Sleep 2s

Type "cat .reprogate/verdict.json"
Enter
Sleep 2s

Type "reprogate verify .reprogate/verdict.json"
Enter
Sleep 3s
