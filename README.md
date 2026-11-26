# tartui

Terminal UI for local [Tart](https://github.com/cirruslabs/tart) VMs. Go and the
Charm stack (Bubble Tea, Bubbles, Lip Gloss). Started as a port of a zsh
`tart-manager` script, with a layout that also works on a phone.

![Wide layout: machine list beside the running VM's card](docs/screenshots/wide-running.png)

## Screenshots

Wide terminals (80+ columns) show the machine list beside the selected VM's card.
Start and Restart walk through profile and display prompts in the card itself.

| Stopped VM | Profile | Display |
|---|---|---|
| ![Stopped VM selected, Start action](docs/screenshots/wide-list.png) | ![Profile prompt with last used preselected](docs/screenshots/wide-profile.png) | ![Headless or window prompt](docs/screenshots/wide-display.png) |

Phone terminals (under 80 columns) stack list → card → prompt, with one
full-width tap target per row.

| List | Card | Profile | Display | Running |
|---|---|---|---|---|
| ![Phone list](docs/screenshots/phone-list.png) | ![Phone card, stopped](docs/screenshots/phone-detail.png) | ![Phone profile prompt](docs/screenshots/phone-profile.png) | ![Phone display prompt](docs/screenshots/phone-display.png) | ![Phone card, running](docs/screenshots/phone-running.png) |

Screenshots are from `make mock`, so host CPU and RSS read `—`: the fake VMs
have no real process to measure.

## Build and run

    make build                # bin/tartui
    make run                  # build and open the picker
    make install              # into /usr/local/bin (PREFIX=... to change)
    ./bin/tartui doctor       # disk-lock report
    ./bin/tartui resources    # vCPU/memory per VM, live host usage
    ./bin/tartui unlock <vm>  # clear a stale disk lock
    ./bin/tartui help

Needs `tart` on PATH, or set `TART=/path/to/tart`. Optional environment
variables are listed in `tartui help` (the `TART_MANAGER_*` names are kept from
the original script). Settings and profiles live in `~/.config/tartui`; logs in
`~/Library/Logs/tartui/`. An empty environment variable counts as unset.

## Profiles

Start and Restart ask for a resource profile. Profiles are read from
`~/.config/tartui/profiles`, one per line: `name vcpu memory_gib`, for example
`medium 4 6`. Blank lines and `#` comments are skipped. A line that does not
parse is skipped with a warning. The built-in profiles are used when
the file is missing or has no valid line: `small 2 4`, `medium 4 6`, `large 6 6`
and `xlarge 6 8`.

## Using the picker

- **Wide terminals (80+ columns):** the VM list is on the left, with each VM's
  state, vCPUs and memory. The card on the right follows the selected VM: its
  size, last profile and display mode, its host CPU and memory while it runs,
  its action buttons and its activity log. The header shows the running VMs'
  vCPUs and memory against the host as gauges.
- **Phone terminals (under 80 columns, e.g. 50x40):** one pane at a time. The
  list comes first. A tap or enter opens a VM's card, with its actions stacked
  one per row. A prompt is one more screen. `esc` goes back, and the keybar
  leads with `‹ back`. The picker needs at least 40 columns and 16 rows.
- **Keys:** `↑`/`↓` (or `k`/`j`) move through the list, the actions and the
  options. `←`/`→` (or `h`/`l`) move along the action bar and between yes and
  no. `enter` opens the selected VM (wide: moves focus to its card), runs the
  selected action or chooses an option. On a wide terminal `tab` or `→` from the
  list moves focus to the card, and `tab` moves it back. `esc` goes back one
  step: out of a prompt step, then to the list. `r` refreshes now, `q` quits
  from the list and the card (prompts: `esc` first), `ctrl+c` quits.
- **Mouse:** click a VM row to select it (wide) or open it (phone), an action
  to run it, an option to choose it, or a key in the keybar to press it. The
  wheel moves the list cursor one VM when it is over a row, scrolls the activity
  log one line when it is over the log, and moves the option cursor over a
  prompt's options. Elsewhere, and while an operation runs or a prompt is up
  (except over its options), the wheel does nothing. The `ctrl+c quit` hint is
  not a tap while an operation runs. Your terminal must pass mouse events
  through.
- **Prompts:** a breadcrumb shows the step, for example `Ed › Start › Profile`,
  then `Display`, then `Confirm`. `esc` goes back one step. On a short terminal
  the options always show; if the warnings above the question do not fit, `… N
  more lines` says how many are cut. Start and Restart ask for a profile, then
  headless or window. The profile is preselected in this order: the one the VM
  was last booted with, else the one matching its current vCPU and memory, else
  `small`. Changing the size runs `tart set` before the boot and prints the
  change.
- **Live:** the VMs are read again every 3 seconds while no operation runs, and
  the keybar says when they were last read: `updated 10s ago`, then
  `updated 1m ago` from a minute on. An operation shows its last progress lines
  while it runs, then a result on the keybar for 5 seconds: `✓ Ed stopped`, or
  `✗` with the error. The full text stays in the card's activity log. The
  keybar's right side is never cut mid-word: when it does not fit whole it
  shrinks to `⟳ 10s`, to `✓ Ed` and then `✓`, or to `✗`, and when nothing fits
  it is left out. The quit hint and the back button stay on the keybar at 40 to
  50 columns. While tartui checks something before a prompt (the profile, the
  resume, the host budget) it shows `Checking…`, and `esc` cancels the check.
- **No VMs:** the list says `No Tart VMs yet — create one with tart clone`, and
  the card says to create one and press `r`. There are no actions.
- **Read errors:** when `tart list` fails, a `tart list failed: …` line shows
  above the list. The list keeps the VMs from the last good read. Before any good
  read there is only the line, and the empty hint does not show. The next good
  read clears the line.
- **Unknown sizes:** a VM whose vCPUs or memory tart cannot read shows `-` in
  the list, and `size unknown` on its card. Its host gauges stay empty.
- **Long names** are cut with `…` in the list and in the card's title.
- **Long lists and logs** scroll with the cursor. `↑ N more` and `↓ N more` mark
  the rows out of view, and those rows cannot be clicked. Prompt titles, the spec
  line and notes wrap to the width of the pane. When the activity log is longer
  than its space, the newest lines show and `… N earlier` says how many are cut
  above them. Scrolling back shows `… N newer` for the lines below.

## Try it without Tart

    make mock

Opens the TUI against `smoke/fake-tart.sh`, with three VMs: Ed, Edd and Eddy.
Everything lives in `.mock/` (HOME included), so nothing real is touched. Start,
stop, suspend and profile changes only change files there. Delete `.mock/` to
reset; `make mock` recreates it.

The mock also sets `TARTUI_HOST_CPUS=10` and `TARTUI_HOST_MEM_GIB=32`, so the
host totals (header, budget check, `resources`) read as a 10 CPU, 32 GiB Mac.
These are test and mock overrides: when set, they replace the host's sysctl
totals. Leave them unset on a real Mac. Without them, unknown totals show as
"unknown" and no boot is flagged as over budget.

## Tests

Tests need no Tart and no macOS. The `internal/fake` package replaces the tart
CLI, the process table, the lock state and the clock.

    make test                 # unit tests (every package except smoke/)
    make smoke                # smoke tests: real binary, fake tart
    make check                # gofmt check, vet, unit and smoke tests, once each

- `internal/manager`: start, stop (running and suspended VMs), suspend, restart,
  stale-lock recovery, start retries, a boot still starting, profile changes,
  default profile, host budget. Runs against `fake.Env`.
- `internal/tart`: `tart list` parsing, argument handling and the log of
  `tart run`, checked against a stand-in `tart` shell script.
- `internal/config`: profiles file and per-VM settings.
- `internal/ui`: key and click flows (open a VM, start with profile and mode,
  confirm, refused resume), the mouse wheel, list scrolling, the activity log,
  wrapped prompts, click targets, every screen drawn at phone sizes (40x16 and
  up), edge cases (no VMs, read errors, unknown sizes, long names), live progress,
  the refresh timer, cancelled checks, and that drawing never asks the host.
- `smoke/`: builds the real binary and runs the CLI subcommands, the lifecycle
  through the manager and the TUI, and profile changes, against `smoke/fake-tart.sh`.

## Layout

    main.go               CLI entry point and subcommands
    internal/tart         tart CLI wrapper, VM config.json reader
    internal/host         ps/pgrep/lsof/flock/sysctl (the real host)
    internal/config       settings and profiles (~/.config/tartui)
    internal/manager      VM operations, behind TartAPI and host.Host interfaces
    internal/ui           Bubble Tea screens: model, flows, keys, view, components,
                          Block layout with click targets, theme
    internal/fake         in-memory tart, host and clock for tests
    smoke/                smoke tests and the shell fake tart

## Notes

- Not yet checked on real hardware: a real Tart on macOS (start, suspend,
  stale-lock recovery) and taps from a phone.
