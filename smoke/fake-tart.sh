#!/bin/sh
# Stand-in for the tart CLI, used by smoke tests and `make mock`.
# VM state: one file per VM under $FAKE_TART_STATE (running|stopped|paused).
# VM configs: $TART_HOME/vms/<name>/config.json. Every call is logged to
# $FAKE_TART_STATE/calls.
state="$FAKE_TART_STATE"
echo "$*" >> "$state/calls"
cmd="$1"; shift
case "$cmd" in
list)
  printf '['
  sep=""
  for dir in "$TART_HOME"/vms/*; do
    [ -d "$dir" ] || continue
    name=$(basename "$dir")
    st=$(cat "$state/$name.state" 2>/dev/null || echo stopped)
    printf '%s{"Name":"%s","State":"%s","Source":"local"}' "$sep" "$name" "$st"
    sep=","
  done
  printf ']\n' ;;
get)
  echo '{"OS":"darwin"}' ;;
run)
  for a; do name=$a; done
  echo running > "$state/$name.state" ;;
set)
  name="$1"; shift; cpu=0; mem=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --cpu) cpu=$2; shift 2 ;;
      --memory) mem=$2; shift 2 ;;
      *) shift ;;
    esac
  done
  printf '{"cpuCount":%s,"memorySize":%s}\n' "$cpu" "$((mem * 1048576))" > "$TART_HOME/vms/$name/config.json" ;;
stop)
  for a; do name=$a; done
  echo stopped > "$state/$name.state" ;;
suspend)
  echo paused > "$state/$1.state" ;;
*)
  echo "fake tart: unknown command $cmd" >&2; exit 1 ;;
esac
