<p align="center"><img src="docs/icon.svg" width="88" alt=""></p>
<h1 align="center">UnwrapCopy</h1>
<p align="center"><b>Copy from Claude Code without the broken lines.</b></p>
<p align="center">
  <a href="#install">Install</a> ·
  <a href="https://boazcohenj.github.io/UnwrapCopy/">Website</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#limits">Limits</a>
</p>

![Copying a wrapped docker command: pasted normally it breaks into three failing commands, with UnwrapCopy it pastes as one line](docs/demo.gif)

Claude Code draws its answers with a margin and a real line break at the edge of your window. Copy a command, a link or a paragraph and those come along: commands run in pieces, links don't open, prose is full of line breaks.

UnwrapCopy runs in the background. When you copy something from Claude Code, it puts the original line breaks and spacing back before you paste. There is nothing to press.

## Why not just join the lines?

Because the copied text doesn't say which breaks are real. A break inside a long link must disappear, one between two words must become a space, and one between two commands must stay. They all look the same on the clipboard.

The answer is already on your disk: Claude Code saves each conversation in `~/.claude/projects`. UnwrapCopy finds the text you copied there and checks what was really at each break. If it can't find it, it leaves your clipboard alone.

**It only changes whitespace.** Every visible character you paste is one you copied. (Two exceptions, both below: tables and reversed Hebrew.)

## What it fixes

| You copy | You paste |
|---|---|
| A command wrapped over several rows | One line |
| A link cut in the middle | The whole link |
| A paragraph | A paragraph, without the margin |
| Code | The same code, with its own indentation and tabs |
| Several answers, commands and their output at once | Each one restored |
| A drawn table (`┌──┬──┐`) | The Markdown table Claude wrote |
| Hebrew on Windows, which Claude Code draws backwards | Hebrew in the right order |

Text from other programs is ignored: it doesn't have Claude Code's margin, and it isn't in your sessions.

## Install

### Windows

Download **[unwrapcopy.exe](https://github.com/BoazCohenJ/UnwrapCopy/releases/latest/download/unwrapcopy.exe)** ([ARM version](https://github.com/BoazCohenJ/UnwrapCopy/releases/latest/download/unwrapcopy-arm64.exe)), put it somewhere it can stay, and open it. It asks before it starts with Windows. Open it again to remove it.

The file isn't code-signed, so SmartScreen may warn you: choose **More info → Run anyway**, or [build it yourself](#build-it-yourself). Claude Code inside WSL works too, for distros that are running.

### macOS

```sh
sudo mkdir -p /usr/local/bin
sudo curl -fL -o /usr/local/bin/unwrapcopy https://github.com/BoazCohenJ/UnwrapCopy/releases/latest/download/unwrapcopy-macos
sudo chmod +x /usr/local/bin/unwrapcopy
unwrapcopy install
```

### Linux (X11, or XWayland)

Needs `xclip` or `xsel`. For ARM, replace `amd64` with `arm64`.

```sh
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/unwrapcopy https://github.com/BoazCohenJ/UnwrapCopy/releases/latest/download/unwrapcopy-linux-amd64
chmod +x ~/.local/bin/unwrapcopy
~/.local/bin/unwrapcopy install
```

I use Windows, so that is where it has been used by hand. The macOS and Linux versions pass the same tests, including a real clipboard, on GitHub's machines. Please [open an issue](https://github.com/BoazCohenJ/UnwrapCopy/issues) if something is off.

## Commands

```
unwrapcopy install     run in the background, now and at every login
unwrapcopy uninstall   stop, and remove it from login
unwrapcopy status      is it running, and which sessions can it see
unwrapcopy run         run in this terminal and print each fix
unwrapcopy fix         restore text from stdin, print it to stdout
unwrapcopy selftest    check the matching and the clipboard on this computer
```

## Do you need it?

Maybe not. Try these first:

- `/tui fullscreen` in Claude Code copies cleanly by itself (checked with 2.1.353). Some people don't like how it scrolls, or lose their terminal's own selection and search. If it suits you, use it.
- `/copy` copies Claude's whole last answer.

UnwrapCopy is for the default mode, where you select text with the mouse as in any other terminal program.

## How it works

1. It notices that the clipboard changed.
2. It checks the layout: every row after the first must sit behind Claude Code's two-column margin. If not, it stops there.
3. It looks for the same characters, ignoring spaces and Markdown marks, in your sessions from the last 14 days, newest first.
4. At each line break in the copy, it looks at what the session has between those two characters: nothing, a space, or a real line break.
5. Spaces inside a row must agree with the session too. If they don't, it isn't a match.

This usually takes 0.1 to 0.3 seconds, so an instant paste can still get the old text. Clipboard history (<kbd>Win</kbd>+<kbd>V</kbd>) shows both versions.

The tests run on [screens captured from Claude Code](testdata) at six window widths, with thousands of random selections from each.

## Limits

- **SSH:** it needs the session files on the computer where you copy. If Claude Code runs on another machine, it can't see them.
- **Cut-off text:** rows ending in `…` and output hidden behind "ctrl+o to expand" stay as they are. So do diffs with line numbers.
- **Markdown marks** such as `**` don't come back. You get the text you saw.
- **Tables:** whole rows only.
- **Hebrew on Windows:** whole rows only. Arabic goes through the same code but hasn't been tested.
- **Formatting:** if your terminal also copies colours, the restored copy is plain text.
- It depends on how Claude Code draws text and stores sessions, and either can change.

## Privacy

No network access, no telemetry, and nothing is written to disk except the setting that starts it at login (and a small process-id file on macOS and Linux). It only reads session files, and only after you copy something with Claude Code's layout. Copies that a password manager marks as private are skipped on Windows and macOS, and on Linux if you use `xclip`.

## Build it yourself

Needs [Go](https://go.dev/dl/), and Xcode's command line tools on macOS. No other dependencies.

```sh
git clone https://github.com/BoazCohenJ/UnwrapCopy
cd UnwrapCopy
go test ./...
go build -o unwrapcopy .     # on Windows: -o unwrapcopy.exe
```

## Why this exists

People have asked for clean copying in [#18170](https://github.com/anthropics/claude-code/issues/18170), [#15199](https://github.com/anthropics/claude-code/issues/15199), [#43113](https://github.com/anthropics/claude-code/issues/43113) and the many issues collected in [#81472](https://github.com/anthropics/claude-code/issues/81472). The proper fix belongs in Claude Code. This is for until then.

Other tools for the same problem: [true-copy](https://github.com/papercutlab/true-copy) (Windows, PowerShell) also looks the text up in the session files, and was out first. [claude-clean-copy](https://github.com/kbrianps/claude-clean-copy) is a Claude Code plugin for fullscreen mode. [claude-clipboard-cleaner](https://github.com/esc5221/claude-clipboard-cleaner) removes trailing spaces.

Unofficial: not made or endorsed by Anthropic. "Claude" is Anthropic's trademark.

## License

[MIT](LICENSE)
