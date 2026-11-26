# tartui UI design (v2)

The spec for the redesigned TUI. Builders implement it in stages (R1–R4).
README.md stays the user-facing description; this file is the design.

## Goals

1. **Master–detail** on wide terminals: the VM list and the selected VM's
   details are both visible; actions run from the detail pane without leaving
   the list.
2. **Phone first-class** (< 80 columns, tested at 50x40 and 40x16): one
   column, a screen stack (list → detail → prompt), big full-width tap rows.
3. **Live**: periodic refresh, live host CPU / RSS for running VMs, live
   progress lines while an operation runs, never a frozen UI.
4. **Clicks always match the drawing**: click targets come from composition,
   never from hand-computed offsets.
5. **One theme**: all colours and styles in one place.

## Architecture (package internal/ui)

Split ui.go into files; one concern each:

| file | holds |
|---|---|
| `model.go` | `Model`, `New`, `Init`, `Update`, messages |
| `flow.go` | action flows (start, restart, stop, suspend, unsuspend, kill) |
| `keys.go` | key and click routing per focus/screen |
| `view.go` | `View`, `render`, the wide and phone layouts |
| `components.go` | header, VM list, detail card, prompt, keybar, toast |
| `block.go` | the `Block` layout primitive (below) |
| `theme.go` | `Theme` struct and the default theme |

### Block: layout that carries its click targets

```go
type hit struct{ x0, y0, x1, y1 int; id target } // half-open, relative to the block
type target struct{ kind string; index int }      // e.g. {"vm", 3}, {"action", 1}, {"opt", 0}, {"key", "esc"→ use kind "key" + a key string field}
type Block struct{ lines []string; w, h int; hits []hit }
```

- Every component returns a `Block` of exactly `w×h` cells (pad / cut).
- `vstack(blocks...)`, `hstack(blocks...)`, `box(title, inner Block, w, h, focused)`
  (rounded border, title in the top border; inner hits shift by +1,+1) and
  `place(dst, src, x, y)` compose blocks **and shift their hits**. No code
  outside block.go adds offsets to hits.
- `render()` returns the frame Block; a click looks up the topmost hit
  containing (x, y). Tests click by asking the frame for a target's hit and
  also assert the drawn text under that hit (closes F14's `clickOn` gap).
- Text that does not fit wraps (`wrap(s, w) []string` using
  `github.com/charmbracelet/x/ansi` `Wrap`/`Hardwrap`), never silently cuts —
  except list rows, which truncate with `…`.

### Scrollable list

`list{items, cursor, offset}` with `view(h)`: keeps the cursor visible, draws
only visible rows, emits hits only for visible rows, shows `▲`/`▼` (or
`↑ 3 more` / `↓ 5 more`) in the first/last row when scrolled. Used by the VM
list, the action list and prompt options.

### State and messages

- `focus`: `focusList` or `focusDetail` (wide). Phone uses a stack:
  `[]view` of `viewList`, `viewDetail`, `viewPrompt`; esc pops.
- Flow state: `flow{kind, step, profile, mode, title, opts, cursor}` instead of
  closure chains where practical; a breadcrumb is built from it
  (`Ed › Start › Profile`). Esc goes one step back, not straight to actions.
- Everything that calls tart or the filesystem runs in a `tea.Cmd`
  (SuspendWarnings, CheckResume, Profiles/DefaultProfile, CheckBudget, List,
  HostUsage). While one runs, a small spinner shows in the detail header.
  Commands touching tart are serialised: at most one in flight; refresh ticks
  are skipped while an operation is busy.
- Live progress: `busy` gives the manager a `Say` that sends `progressMsg`
  lines into the program (a channel read by a re-armed `tea.Cmd`); the last 3
  lines show under the spinner; all of them stay in the result toast/notes.
  Evaluate `fn` before building `opDone` (F13).
- `opDone` carries the fresh VM list (the busy fn lists after the op), so
  actions are rebuilt from the new state (F12).
- Periodic refresh every 3 s (`tea.Tick`) when idle; also fetches
  `HostUsage` for each running VM. View() never calls the manager or host —
  host totals are read once into the Model.

## Visual design

Palette: keep Catppuccin Macchiato, behind `Theme`. Accent mauve for the
brand, blue for focus, green/yellow/overlay/red for running/suspended/
stopped/unknown. Rounded borders; unfocused borders `surface1`, focused `blue`.
No full-background fills except selected rows and buttons.

### Wide (≥ 80 columns)

```
 ◆ tartui                       vCPU ▰▰▰▰▱▱▱▱ 6/10   mem ▰▰▰▱▱▱▱▱ 10/32G
╭─ Machines ─────────── 3 ─╮╭─ Ed ──────────────────────────────── ● running ─╮
│▌● Ed         2c   4.0G   ││ 2 vCPU · 4.0 GiB · profile small · headless      │
│ ○ Edd        4c   6.0G   ││                                                  │
│ ◐ Eddy       6c   8.0G   ││ host CPU  ▰▰▱▱▱▱▱▱▱▱▱▱  12.3%                    │
│                          ││ host RSS  ▰▰▰▱▱▱▱▱▱▱▱▱  2.1 GiB                  │
│                          ││                                                  │
│                          ││  ■ Stop      ■ Restart   ■ Suspend   ■ Kill      │
│                          ││                                                  │
│                          ││ ─ log ─────────────────────────────────────────  │
│                          ││ ✓ Ed started (headless, small)                   │
╰──────────────────────────╯╰──────────────────────────────────────────────────╯
 ↑↓ move  ⏎ open  tab focus  r refresh  q quit                    updated 2s ago
```

- **Header** (1 row): brand `◆ tartui` in mauve bold; right side: allocated
  vCPU and memory of running VMs against host totals as compact gauges
  (`▰▱`, 8 cells; yellow > 75 %, red > 100 %; `?` when host total unknown).
- **Machines pane**: width `clamp(w/3, 28, 40)`. Rows: state glyph, name
  (bold when selected), `Nc`, memory. Selected row: `surface1` background and
  a blue `▌` bar. Count in the title. Scrolls (list component).
- **Detail pane** follows the list cursor. Title = VM name; state badge
  right-aligned in the top border. Body:
  1. spec line (size, last profile, display mode when known);
  2. for running VMs, live host CPU % and RSS gauges (from HostUsage;
     `—` while unknown);
  3. **action bar**: buttons laid out horizontally, wrapping to more rows when
     narrow; coloured by kind (green start/unsuspend, peach stop/suspend/
     restart, red kill). When the detail has focus the selected button is
     filled; ←/→ (and ↑/↓) move; enter runs.
  4. **activity**: notes, warnings and the last result, wrapped, newest last;
     the log path is always shown in full (wrapped) after a failure.
- **Prompts** replace the detail body (the list stays visible): a breadcrumb
  line `Ed › Start › ② Display`, the question (wrapped; warnings above it in
  peach), then options as a vertical list (profiles show size and the reason
  tag dimmed) or, for yes/no, two pill buttons. The default option is
  pre-selected.
- **Busy**: detail body shows spinner + title, then the last 3 progress lines
  dimmed.
- **Keybar** (1 row): key hints as `key` (bold blue) + label (dim), each a
  click target; right side `updated Ns ago` (dim) or the spinner while a
  refresh runs.
- **Toast**: after an op, a one-line result above the keybar replaces the
  hint row's right side for 5 s: `✓ Ed stopped` green or `✗ …` red. The full
  text stays in the detail's activity section.

### Phone (< 80 columns)

```
 ◆ tartui            1/3 ▸ 2c 4G
╭─ Machines ─────────────────── 3 ─╮
│▌● Ed                    2c  4.0G │
│ ○ Edd                   4c  6.0G │
│ ◐ Eddy                  6c  8.0G │
│                                  │
╰──────────────────────────────────╯
 ⏎ open  r refresh  q quit
```

Enter (or a tap) pushes the detail screen: same detail pane at full width,
action buttons **stacked one per row** (full-width tap targets). Prompts push
a prompt screen. Esc / the `‹ back` keybar button pops. The header shows
`running/total ▸ vCPU mem` of running VMs.

### Keys

| key | where | does |
|---|---|---|
| ↑/↓, k/j | list, actions, options | move |
| ←/→, h/l | action bar, yes/no | move |
| enter | list | wide: focus detail; phone: push detail |
| enter | detail / prompt | run / choose |
| tab | wide | toggle focus list ↔ detail |
| esc | anywhere | one step back (prompt step, then detail, then list) |
| r | anywhere but prompts | refresh now |
| q | list/detail | quit (prompts: esc first) |
| ctrl+c | anywhere | quit |

Mouse: click a VM row selects it (wide) / opens it (phone); click an action
runs it; click an option chooses it; click a keybar hint presses its key;
wheel scrolls the list under the pointer.

## Stages

All four stages are done.

- **R1 foundation (done)** — split files, `Theme`, `Block` + composition with
  hits, list component with scrolling, wrapping. Current look and behaviour kept
  (same screens). Fixes F3, F4. Tests: clicking the border / blank footer does
  nothing; scrolling keeps the cursor visible at 50x16 with 15 VMs; wrapped
  prompt titles show in full at 50x40; click tests assert drawn text.
- **R2 live model (done)** — async commands (F5), serialised tart calls, live
  progress (F13), fresh list in opDone and notes on every screen (F12),
  periodic refresh, HostUsage in the model (F6 data), host totals read once.
- **R3 new look (done)** — master–detail wide layout, header gauges, detail card,
  action bar, breadcrumbs, prompts in the detail pane, keybar, toast; phone
  stack. Smoke TUI assertions made meaningful (F7).
- **R4 polish (done)** — mouse wheel, README (layout, keys, profiles file format),
  package docs, edge cases (0 VMs, list error, unknown size, long names, 40x16).

### Deviations from the mockups, as built

- The card's host CPU and RSS gauges are a share of the VM's own size (its
  vCPUs, its memory), not of the host. The header gauges are host-wide.
- A VM in a state other than running, suspended or stopped gets Refresh and
  Kill as its actions.
- With no VM, the card shows a hint and no action bar.
- A failed list read keeps the last VMs and shows the error above them. With
  no VMs and an error, only the error shows, not the empty hint.
- The activity log's markers share one top row: `… N earlier, M newer`. The
  wheel scrolls it one line per notch.
- The wheel moves the list over its rows only, not over the `↑ N more` lines.
- `→` from the list focuses the card. On the card `→` moves along the action
  bar; `tab` or `esc` returns to the list.
