# agytui

A fast terminal UI for Antigravity, built as a real Agent Client Protocol (ACP)
client. It talks to `agy acp`, the ACP server that ships with your installed
Antigravity CLI, so it uses your own Google account, your own models and your
own quota. Nothing is proxied and no fork of Google's tooling is involved.

```
agytui
```

## Keys

| key | action |
|---|---|
| `enter` | send |
| `alt+enter` | newline |
| `esc` | interrupt the turn, or clear the input |
| `tab` | walk the tool and thinking rows (when the composer is empty) |
| `enter` (in focus) | expand or collapse the focused row |
| `ctrl+o` | expand or collapse every row |
| click a row | expand or collapse that row |
| `up` / `down` | scroll |
| `pgup` / `pgdn`, mouse wheel | page |
| `ctrl+l` | clear the screen |
| `ctrl+c` | quit |
| `/` | command menu |

Built-in commands: `/model`, `/mode`, `/effort`, `/context`, `/new`, `/clear`,
`/help`, `/quit`. Any other slash command is sent to the agent, so its own
commands work too (`/plan`, `/goal`, `/compact`, `/swarm`, `/usage`, …).

Permission requests from the agent open a dialog: `1`-`9` picks an option,
`y` allows once, `a` always, `n` denies.

`AGYTUI_NO_ANIM=1` turns off the spinner and the moving highlight.

## How it reads

- Your message is a rail (`┃`) plus a raised panel.
- Consecutive tool calls and thinking fold into one line: `Explored: 2 reads, 1
  search`. Open it to see each call.
- A finished turn ends with `antigravity · Gemini Neon · 7.6s`.
- Everything else sits on one 3-cell gutter, so the transcript reads as one
  column.

`docs/feel.md` records what we took from OpenCode's TUI and why.

## Run it

```sh
go build -o agytui .
./agytui                      # session in the current directory
./agytui -cwd ~/code/project  # session elsewhere
./agytui -agent "agy acp"     # override the agent command
```

`agy` must be signed in (`agy --login`) and on `PATH`.

## What it does and does not do

It renders what the agent sends over ACP: streamed text, thinking, tool calls
with their diffs and output, plans, permission prompts, usage, and the config
options the agent advertises (model, mode, effort).

It deliberately advertises no `fs/*` or `terminal/*` capabilities, so the agent
edits files and runs commands with its own tools instead of round-tripping
through the UI. That keeps it fast and keeps the trust boundary where `agy`
already puts it.

Not yet: session list/resume/fork, tabs, transcript export, themes, images.
