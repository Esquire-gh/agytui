# agytui

> **Disclaimer:** This is a tool for me because I love Gemini-4-Neon but I hate the agy interface. Feel free to use it.

A fast, keyboard- and mouse-friendly terminal UI for Antigravity, built as a full [Agent Client Protocol (ACP) v1](https://agentclientprotocol.com/) client in Go with Bubble Tea v2 and a Night Owl palette.

`agytui` talks directly to `agy acp`—the ACP server bundled with your installed Antigravity CLI—so it uses your own Google account, models, and quota. Nothing is proxied and no fork of Google's tooling is involved.

## Features

- **Full ACP v1 client**: JSON-RPC over stdio with `fs/read_text_file`, `fs/write_text_file`, client-managed `terminal/*`, paginated `session/list`, `session/load`, `session/fork`, `session/close`, `session/set_config_option`, `session/set_mode`, `session/cancel`, and rich `session/request_permission` modals (with input summaries, file locations, and inline diffs).
- **Calm, readable Night Owl transcript**:
  - User prompts sit on a `#82AAFF` left rail with a raised `#122E47` card; agent output (thoughts, tools, plans, answers, turn receipts) is indented 2 spaces inside the rail for clean visual hierarchy.
  - Inline activity indicator directly beneath the latest chat item (`Thinking`, `Reading`, `Editing`, `Running`, `Responding`, or `Waiting on …`) with live elapsed time and streaming thought/output token counters—never pinned in the top-right corner.
  - Collapsible grouped tool & thinking steps with 1-line live in-flight peeks (`ctrl+t` / `/thinking` to expand all thinking traces, `ctrl+o` to expand/collapse all rows, `tab` to walk rows, or click any row).
  - Structured turn receipts showing model, duration, step count, input/output/thought tokens, and cache hit percentage.
  - Distinct italic hairline dividers for system notices (such as resumed-session markers) so they never blend into assistant replies.
- **Live background subagents & shells**:
  - Tracks running subagents (with live step counts and elapsed time) and background shells, showing a pinned strip above the composer (`⚙ 1 subagent · 1 shell`), keeping the inline activity row active while waiting, and exposing `/tasks`.
- **Modern coding-agent workflows**:
  - **Image & screenshot paste**: press `ctrl+v` / `cmd+v` to attach a clipboard screenshot (macOS `pngpaste` or zero-dependency `osascript` + `sips`; Linux `wl-paste` / `xclip`), drag & drop image files into the terminal, or run `/image <path>`.
  - **Clickable file & web links**: Markdown `[label](file://...)`, `[label](https://...)`, table links, and bare `file://` URLs render as underlined OSC 8 terminal hyperlinks (`cmd+click` or single left-click to open, right-click to copy path/URL).
  - **Click, drag-select, copy, cut & paste** in both the chat transcript (drag auto-copies with a transient footer toast; double-click word; triple-click line; right-click copy/paste) and the multiline input box (click places cursor, drag selects, `cmd/ctrl+c` copies selection, `cmd/ctrl+x` cuts, `cmd/ctrl+v` pastes).
  - **Side questions with follow-ups (`/btw`)**: fork the current conversation into a docked bottom drawer that runs concurrently alongside an active turn without polluting the main transcript; ask multi-turn follow-ups in the same fork, press `esc` anytime to return immediately to the main session (minimized to a clickable `✦ /btw` strip while running in the background), `ctrl+c` to stop `/btw`, `ctrl+n` for a fresh fork, or `ctrl+w` / `/btw close` to discard.
  - **Prompt queueing & live mid-turn sending**: press `enter` while the agent is working to queue follow-up prompts (including attached images); press `ctrl+enter` (or `/send`, or click the queue strip) to send the next prompt straight into the active session without cancelling running subagents or background tasks; press `↑` on an empty input to pop a queued prompt back to edit.
  - **Inline `@file` fuzzy picker**, **`!command` local shell** (runs locally without spending model quota), **prompt history (`↑`/`↓`)**, and **`$EDITOR` handoff (`ctrl+g` / `/editor`)**.
  - **Interactive `/config` modal & live mid-turn switching**: inspect and switch every ACP config option advertised by `agy acp` (`/effort`, `/model`, `/mode`, `/config`) even while a turn is running.
- **Terminal workspace integration**:
  - **OSC 7501** Program Status Protocol (`app=antigravity`, `idle` / `working` / `blocked` / `done` / `error`, title, and reply preview) for Herdr, Solo, and compatible terminals.
  - **OSC 7577** Program Resume Protocol (signed with `OSC7577_TOKEN`, stripped from child environments) for automatic session recovery after terminal restarts.
  - Native compatibility with **Atuin Threads** (sessions are captured under `antigravity`; add `antigravity = "agytui --resume {id}"` under `[threads.resume]` in `~/.config/atuin/config.toml` to reopen threads directly in `agytui`).

## Install

Requires Go (see `go.mod`) and `agy` signed in (`agy --login`) on your `PATH`.

```sh
go install github.com/Esquire-gh/agytui@latest
```

Or build from source:

```sh
git clone https://github.com/Esquire-gh/agytui.git
cd agytui
go build -o agytui .
```

## Usage

```sh
agytui                               # start a new session in the current directory
agytui -continue                     # resume the most recent session for this folder
agytui -resume <session-id>          # resume a specific session
agytui --conversation <session-id>   # alias for -resume
agytui -cwd /path/to/repo            # start in another directory
agytui -agent "agy acp"              # override the ACP agent command
```

### Environment variables

| Variable | Effect |
|---|---|
| `AGYTUI_NO_ANIM=1` | Disables spinner animation and shimmer highlights |
| `AGYTUI_NO_BELL=1` | Disables completion bell after long turns (`>= 8s`) |
| `AGYTUI_DEBUG=1` | Prints ACP/session lifecycle logs to stderr |

## Commands

| Command | Action |
|---|---|
| `/btw [question]` | Open docked side-question drawer forked from the main chat with multi-turn follow-ups (`/btw new`, `/btw close`; `esc` returns to main) |
| `/resume [id]` | Fuzzy-search, open, or fork past sessions (`ctrl+f` fork, `ctrl+n` new, `tab` all folders) |
| `/fork [id]` | Fork the current (or given) session |
| `/config` | Open interactive configuration modal for all ACP options and display settings |
| `/usage` | Open account quota modal with real progress bars & reset countdowns via fast ACP `/usage` (`tab` switches to `/context`, `r` refreshes) |
| `/context` | Open session context modal with context window progress bar & token breakdown (`tab` switches to `/usage`) |
| `/tasks` | Open live background subagents & shells modal (`r` refreshes, or click the pinned `⚙` strip) |
| `/model [name]` | Switch model (works mid-turn) |
| `/mode [name]` | Switch approval mode (`default`, `accept-edits`, `auto`, `plan`; works mid-turn) |
| `/effort [level]` | Switch thinking level (`low`, `medium`, `high`, `xhigh`; works mid-turn) |
| `/send [prompt]` | Send the next queued prompt immediately into the active session without cancelling subagents (or `ctrl+enter`) |
| `/image [path]` | Attach an image file or clipboard screenshot (`/image clear` to remove) |
| `/thinking` | Toggle expanded thinking traces (`ctrl+t`) |
| `/copy` | Copy active selection or last assistant response (`ctrl+y`) |
| `/editor` | Compose prompt in `$VISUAL` / `$EDITOR` (`ctrl+g`) |
| `/new` | Start a fresh session |
| `/clear` | Clear the screen |
| `/help` | Open scrollable command & keybinding reference modal |
| `/exit`, `/quit` | Exit `agytui` |

Any other `/command` is forwarded to `agy acp`, so Antigravity's own slash commands and skills (`/plan`, `/goal`, `/compact`, `/swarm`, …) work as well.

## Keys & mouse

| Input | Action |
|---|---|
| `enter` | Send prompt (or queue follow-up while agent is working) |
| `ctrl+enter` | Send next queued prompt (or current input) immediately without stopping subagents |
| `ctrl+c` | Copy selection → interrupt active agent (warns if subagents are running; press twice within 2s to exit `agytui`) |
| `shift+enter`, `alt+enter`, `ctrl+j`, `\`+`enter` | Insert newline |
| `esc` | Clear selection → dismiss popup → cancel active turn (press twice when subagents are running) → clear input / attachments |
| `@file` | Fuzzy-pick a workspace file into your prompt |
| `!command` | Run a local shell command in the transcript |
| `ctrl+v` / `cmd+v` | Paste clipboard screenshot (or text / dropped image path) |
| `ctrl+t` | Toggle expanded thinking traces |
| `ctrl+o` | Expand / collapse all tool & thinking groups |
| `ctrl+y` / `cmd+c` | Copy selection or last assistant response |
| `ctrl+g` | Open prompt in `$EDITOR` |
| `tab` (empty input) | Walk collapsible tool/thinking rows (`enter` toggles, `esc` exits) |
| Mouse drag (chat) | Select text & auto-copy on release (double-click word, triple-click line, right-click copy) |
| Mouse click/drag (input) | Place cursor & select text (`ctrl/cmd+c` copy, `ctrl/cmd+x` cut, right-click copy/paste) |
| Mouse wheel / `pgup` / `pgdn` | Scroll transcript |

## License

[MIT](LICENSE)
