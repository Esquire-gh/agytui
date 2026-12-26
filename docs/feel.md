# Design notes

Notes on the visual language and interaction model used in `agytui`.

## 1. Night Owl surface ramp

`agytui` uses a calm three-step midnight blue ramp with a single blue primary accent and restrained semantic colors:

| Role | Hex |
|---|---|
| Canvas | `#011627` |
| Panel (header, composer, modals, code blocks) | `#0B253A` |
| Raised surface (user message card, chips) | `#122E47` |
| Hairline rule | `#1D3B53` |
| Muted / secondary / primary text | `#5F7E97` / `#89A4BB` / `#D6DEEB` |
| Primary accent | `#82AAFF` |
| Secondary / plan / cyan | `#7FDBCA` |
| Thinking / subagents | `#C792EA` |
| Success / diff add | `#C5E478` |
| Warning / strong | `#ECC48D` |
| Error / diff delete | `#EF5350` |
| Text selection highlight | `#234E70` |

## 2. Clear question vs. response hierarchy

- User messages anchor on the left rail (`┃` in `#82AAFF` with a `#122E47` raised fill).
- All agent output—thoughts, tool cards, plans, answers, turn receipts, and inline activity—sits indented 2 cells inside the user rail so questions and answers separate at a glance.
- System notices (e.g., resumed session banners) render as muted italic hairline dividers (`──  resumed …  ──`) so they never blend into assistant prose.

## 3. Inline status instead of corner spinners

- The top bar stays calm: session title, git branch badge, and color-coded context pressure.
- Live activity (`Thinking`, `Reading`, `Editing`, `Running`, `Responding`, `Waiting on …`) renders inline directly beneath the latest visible item in the transcript, with elapsed time and streaming token counts.

## 4. Compact progressive disclosure

- Consecutive tool calls and thinking blocks fold into a single summary row (`Explored: 2 reads, 1 search`) with a live 1-line peek of the currently running step.
- Single clicks, `tab` focus mode, `ctrl+o` (all rows), and `ctrl+t` (thinking traces) control detail without reflowing the layout while tokens stream.

## 5. Pinned contextual strips above the composer

Contextual work surfaces appear directly above the composer only when active and disappear automatically when done:

- Slash command and `@file` fuzzy autocomplete
- Active incomplete plan progress (`☰ Plan 1/3`)
- Running background subagents and shells (`⚙ 1 subagent · 1 shell`)
- Queued follow-up prompts (`↳ Queued (1)`)
- Pending image attachment chips (`🖼 clipboard-1.png`)
