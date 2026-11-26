# tartui

Terminal UI for local [Tart](https://github.com/cirruslabs/tart) VMs. Go and the
Charm stack (Bubble Tea, Bubbles, Lip Gloss). Same features as the shell
`tart-manager`, plus a layout that works on a phone.

## Build and run

    make build                # bin/tartui
    make run                  # build and open the picker
    make install              # into /usr/local/bin (PREFIX=... to change)
    ./bin/tartui doctor       # disk-lock report
    ./bin/tartui resources    # vCPU/memory per VM, live host usage
    ./bin/tartui unlock <vm>  # clear a stale disk lock
    ./bin/tartui help

Needs `tart` on PATH, or set `TART=/path/to/tart`. Environment variables match
`tart-manager`. Settings and profiles live in `~/.config/tartui`; logs in
`~/Library/Logs/tartui/`. An empty environment variable counts as unset.

## Profiles

Start and Restart ask for a resource profile. Profiles are read from
`~/.config/tartui/profiles`, one per line: `name vcpu memory_gib`, for example
`medium 4 6`. Blank lines and `#` comments are skipped. A line that does not
parse is skipped with a warning. The built-in profiles are used when
the file is missing or has no valid line: `small 2 4`, `medium 4 6`, `large 6 6`
and `xlarge 6 8`.

## Using the picker

- **Wide terminals (80+ columns):** a status sidebar on the left lists every VM
  with its state, vCPU and memory, the running totals, and usage bars against
  the host. The middle pane has the VM list, then the action menu and prompts.
- **Phone terminals (under 80 columns, e.g. 50x40):** no sidebar. The totals
  move into the header, and the VM list is one column of tap targets.
- **Keys:** `↑`/`↓` move, `enter` opens or confirms, `esc` goes back or cancels,
  `r` refreshes, `q` quits.
- **Live:** the list reads the VMs again every 3 seconds while no operation
  runs. A running VM's actions screen shows its size and, when known, what it
  costs the host: `2 vCPU · 4.0 GiB · host 12.3% CPU, 2.1 GiB`. An operation
  shows its last progress lines while it runs. While tartui checks something
  before a prompt (the profile, the resume, the host budget) it shows
  `Checking…`, and `esc` cancels the check. A note about the VM you opened is
  shown on its actions screen; on the list, the last note is on the line above
  the keys.
- **Long lists** scroll with the cursor. `↑ N more` and `↓ N more` mark the rows
  out of view, and those rows cannot be clicked. Prompt titles and notes wrap to
  the width of the pane instead of being cut.
- **Mouse:** every VM row, action, confirm answer and footer button can be
  clicked. Your terminal must pass mouse events through.
- **Start and Restart** ask for a profile, then headless or window. The profile
  is preselected in this order: the one the VM was last booted with, else the
  one matching its current vCPU and memory, else `small`. Changing the size
  runs `tart set` before the boot and prints the change.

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
  confirm, refused resume), list scrolling, wrapped prompts, click targets, every
  screen drawn at phone sizes, live progress, the refresh timer, cancelled
  checks, and that drawing never asks the host.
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

- The shell version's help text shows `large 4 8` in its example profiles file,
  but its built-in default is `large 6 6`. tartui uses the built-in default.
- Not yet checked on real hardware: a real Tart on macOS (start, suspend,
  stale-lock recovery) and taps from a phone.
