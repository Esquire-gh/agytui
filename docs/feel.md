# What makes OpenCode's TUI feel good

Notes from reading `sst/opencode` (v2, `packages/tui`, Solid + OpenTUI) on
2026-12-25, plus what we changed in agytui because of it.

Paths below are inside `packages/tui/src/`.

## 1. The palette is nearly monochrome, with one warm accent

`theme/assets/opencode.json` is twelve grey steps plus one peach, one blue, one
purple and four status colours:

| token | dark |
|---|---|
| background | `#0a0a0a` |
| panel | `#141414` |
| element / raised | `#1e1e1e` |
| border / active border | `#484848` / `#606060` |
| text / muted | `#eeeeee` / `#808080` |
| primary | `#fab283` (peach) |
| secondary | `#5c9cf5` |
| success / error / warning / info | `#7fd88f` / `#e06c75` / `#f5a742` / `#56b6c2` |
| diff added / removed | `#4fd6be` / `#c53b53` |

Everything is a grey except where meaning needs colour. Our earlier theme used
blue for the user, amber for accents and green for success all at once, which is
why it read as "a terminal app with colours" instead of a designed surface.

**Done:** agytui now uses this ramp. Greys for chrome, peach for the primary
accent, blue only for links/secondary, and the four status colours.

## 2. The person's message is a rail plus a raised panel

`routes/session/index.tsx` → `UserMessage`: a left border of `┃` in the agent's
colour, `background.raised` behind the whole row, 2 cells of padding. No box, no
full-width band edge to edge — the rail is what marks it as "yours", the fill
just lifts it off the background.

**Done:** the user row is now `┃` + raised fill + padding, sized to the pane.

## 3. Everything else hangs off a 3-cell gutter

Text parts, reasoning and tool rows all use `paddingLeft={3}`
(`routes/session/message-parts.tsx`). One gutter for the whole transcript means
scrolling never feels like two columns fighting.

**Done:** assistant text, cards and plans all sit on one left edge.

## 4. Verbosity is a first-class setting, and the default hides tools

`mini/verbosity.ts` defines `quiet` / `default` / `everything` across five
knobs: thinking, tools, shell_output, turn_summary, footer. `default` shows
thinking and the turn summary but **hides tools and shell output entirely**.

`routes/session/grouping/session.ts` (`verbosity = "low"`) and
`routes/session/group-view.tsx` (`ActivityGroup`) implement that: a run of tools
and thoughts collapses into one line, `Explored: 3 reads, 1 search`, expandable
by click. Reasoning collapses to `Thought: <title> · 1.2s`.

Two details worth stealing:
- the collapsed reasoning row is a **single line that never changes height**, so
  the layout does not jump while tokens arrive;
- the group label is a *summary of what happened*, not a list of calls.

**Done:** consecutive tool and thinking blocks now merge into one
`Explored: …` / `Thought: …` row with a `+`/`−` disclosure. A single card stays
one row with a `▸ 3 lines` hint. `ctrl+o` toggles all; click or focus+enter
toggles one.

## 5. Disclosure is always visible, and hover is always answered

Same file: rows carry `+`/`−`, hover moves the label from `text.muted` to
`text.base`, and `onMouseUp` toggles. Nothing is expandable by secret.

**Done:** `+`/`−` on group rows, `▸`/`▾` on card rows, click to toggle, and a
focus mode (`tab` when the composer is empty) that walks the rows with
arrows and toggles with `enter`.

## 6. Motion is small and slow

- `component/spinner-frames.ts`: ten braille frames, 80 ms each.
- `component/spinner.tsx`: with animations off it prints `⋯`, so motion is
  optional and never load-bearing.
- `component/shimmer-text.tsx`: a 1200 ms highlight sweep over the streaming
  label, 60 fps, only while drawn.
- `component/fade-in-text.tsx`: 200 ms feather on new text.

**Done:** 80 ms braille spinner, a moving highlight on the busy label, and
`AGYTUI_NO_ANIM=1` falls back to `⋯`.

## 7. The composer is a rail, not a box

`component/prompt/index.tsx` renders the prompt as a left `┃` whose colour
changes with state, a filled panel, 2 cells of padding — no rounded rectangle.
The `╹` bottom-left tick makes the rail feel anchored.

**Done:** the composer is now a left rail + panel, peach while busy, grey while
idle.

## 8. The turn ends with a receipt

`mini/turn-summary.ts`: a system line `${agent} · ${model} · ${duration}`.

**Done:** each turn closes with `antigravity · Gemini Neon · 12.4s` in faint text.

## 9. Sessions are a dialog over the transcript, not a screen

OpenCode's session list is one centred panel: a title row with the count, the
folder, a filter line, rows of `title … relative time · id`, one row
highlighted, a hint line at the bottom. Choosing a row replaces the transcript;
it does not navigate to a separate page, so the composer never goes away.

**Done:** `/sessions` opens the same shape. `session/list` gives the titles and
times, `session/load` replays the history, and the replay runs through the
normal block builder, so an old turn folds, diffs and reads exactly like a live
one. `/fork` branches it, `-continue` and `-resume` open one at startup.

## What we deliberately did not copy

- OpenTUI's native markdown renderer and image/terminal panes: we render with
  glamour and keep the agent's own tools.
- Tabs, transcript export, themes and images: later phases.
- Multi-agent colour coding: `agy` runs one agent per session.
