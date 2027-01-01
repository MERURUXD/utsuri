#!/bin/sh
# Run Utsuri's formatting, static analysis, and test suites.
# Usage: scripts/check.sh [-q]

set -eu

quick=0
while [ "$#" -gt 0 ]; do
	case "$1" in
	-q)
		quick=1
		;;
	-h|--help)
		printf 'usage: %s [-q]\n' "$0"
		exit 0
		;;
	*)
		printf 'usage: %s [-q]\n' "$0" >&2
		exit 2
		;;
	esac
	shift
done

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd)
cd -- "$repo_root"

tmp_base=${TMPDIR:-/tmp}
tmp_base=${tmp_base%/}
tmp_dir=$(mktemp -d "$tmp_base/utsuri-check.XXXXXX")
mkdir -p -- "$tmp_dir/gotmp"
GOTMPDIR="$tmp_dir/gotmp"
export GOTMPDIR
child_pids=""
status=0
failed_steps=""

remove_pid() {
	target_pid=$1
	remaining=""
	for p in $child_pids; do
		if [ "$p" != "$target_pid" ]; then
			remaining="$remaining $p"
		fi
	done
	child_pids=$remaining
}

kill_tree() {
	roots=$1
	all=$roots
	# Walk the process table via POSIX ps so grandchildren (e.g. compiled
	# `go test` binaries) also stop when `go` is terminated.
	if table=$(ps -eo pid=,ppid= 2>/dev/null); then
		frontier=$roots
		while [ -n "$frontier" ]; do
			next=""
			for parent in $frontier; do
				kids=$(printf '%s\n' "$table" | awk -v p="$parent" '$2 == p { print $1 }')
				if [ -n "$kids" ]; then
					next="$next $kids"
					all="$all $kids"
				fi
			done
			frontier=$next
		done
	fi
	# shellcheck disable=SC2086
	kill -TERM $all 2>/dev/null || true
}

stop_children() {
	if [ -z "$child_pids" ]; then
		return
	fi
	kill_tree "$child_pids"
	# shellcheck disable=SC2086
	wait $child_pids 2>/dev/null || true
	child_pids=""
}

cleanup() {
	rm -rf -- "$tmp_dir"
}

on_signal() {
	sig=$1
	trap - INT TERM HUP
	stop_children
	cleanup
	case "$sig" in
	HUP)  exit 129 ;;
	INT)  exit 130 ;;
	TERM) exit 143 ;;
	*)    exit 1 ;;
	esac
}

trap cleanup EXIT
trap 'on_signal HUP' HUP
trap 'on_signal INT' INT
trap 'on_signal TERM' TERM

collect_step() {
	step_name=$1
	step_pid=$2
	step_log=$3
	step_fail_on_output=$4

	set +e
	wait "$step_pid"
	step_rc=$?
	set -e
	remove_pid "$step_pid"

	if [ "$step_rc" -eq 0 ] && [ "$step_fail_on_output" = "1" ] && [ -s "$step_log" ]; then
		step_rc=1
	fi

	if [ "$step_rc" -eq 0 ]; then
		printf 'PASS %s\n' "$step_name"
	else
		status=1
		if [ -z "$failed_steps" ]; then
			failed_steps=$step_name
		else
			failed_steps="$failed_steps, $step_name"
		fi
		printf 'FAIL %s (exit %d)\n' "$step_name" "$step_rc" >&2
		if [ -s "$step_log" ]; then
			cat -- "$step_log" >&2
		fi
	fi
}

# Wave 1: lightweight independent checks run in parallel.
gofmt_log="$tmp_dir/gofmt.log"
vet_log="$tmp_dir/vet.log"
vet_mpv_log="$tmp_dir/vet-mpv.log"

gofmt -l . >"$gofmt_log" 2>&1 &
gofmt_pid=$!
child_pids="$child_pids $gofmt_pid"

CGO_ENABLED=0 go vet ./... >"$vet_log" 2>&1 &
vet_pid=$!
child_pids="$child_pids $vet_pid"

CGO_ENABLED=0 go vet -tags mpv ./... >"$vet_mpv_log" 2>&1 &
vet_mpv_pid=$!
child_pids="$child_pids $vet_mpv_pid"

collect_step "gofmt -l ." "$gofmt_pid" "$gofmt_log" 1
collect_step "go vet ./..." "$vet_pid" "$vet_log" 0
collect_step "go vet -tags mpv ./..." "$vet_mpv_pid" "$vet_mpv_log" 0

if [ "$(uname -s)" = Darwin ]; then
	bash -n scripts/runtime.sh
	bash -n scripts/release.sh
	python3 -B scripts/test_publish_dev.py
	printf 'PASS macOS packaging scripts and dev rollout\n'
	swift_log="$tmp_dir/swift.log"
	swift test --package-path cmd/utsuri-desktop/swift --scratch-path "$tmp_dir/swift" >"$swift_log" 2>&1 &
	swift_pid=$!
	child_pids="$child_pids $swift_pid"
	collect_step "swift test (playback bar)" "$swift_pid" "$swift_log" 0
fi

# Wave 2: standard test suite (already parallelizes across packages).
test_log="$tmp_dir/test.log"
CGO_ENABLED=0 go test ./... >"$test_log" 2>&1 &
test_pid=$!
child_pids="$child_pids $test_pid"
collect_step "go test ./..." "$test_pid" "$test_log" 0

if [ "$quick" -eq 0 ]; then
	# Wave 3: race detector requires cgo and runs on its own to avoid CPU contention.
	race_log="$tmp_dir/race.log"
	CGO_ENABLED=1 go test -race ./... >"$race_log" 2>&1 &
	race_pid=$!
	child_pids="$child_pids $race_pid"
	collect_step "go test -race ./..." "$race_pid" "$race_log" 0

	# Wave 4: real libmpv suites run after the race pass.
	# Hosted Apple silicon VMs may lack an accelerated OpenGL renderer.
	# Probe it separately so a broken libmpv or app binding still fails CI.
	set --
	if [ "$(uname -s)" = Darwin ] && [ "${RUNNER_ENVIRONMENT:-}" = github-hosted ]; then
		xcrun clang -framework OpenGL scripts/check-opengl.c -o "$tmp_dir/check-opengl"
		opengl=$("$tmp_dir/check-opengl")
		if [ "$opengl" = unavailable ]; then
			gpu='TestSurface|TestSurfaceResizeWhileTaking|TestSurfaceLifecycle|TestSurfaceUpscales|TestJourneyResize'
			set -- -skip "^($gpu)$"
			printf '::warning::No accelerated OpenGL 3.2 on this runner. Skipping hardware tests %s\n' "$gpu"
			printf 'No accelerated OpenGL 3.2 on this runner. Run `scripts/check.sh` on a Mac with a GPU for `%s`.\n' "$gpu" >> "$GITHUB_STEP_SUMMARY"
		fi
	fi
	mpv_log="$tmp_dir/mpv.log"
	CGO_ENABLED=0 go test -tags mpv "$@" ./internal/playback/mpv ./internal/testmedia ./cmd/... >"$mpv_log" 2>&1 &
	mpv_pid=$!
	child_pids="$child_pids $mpv_pid"
	collect_step "go test -tags mpv ./internal/playback/mpv ./internal/testmedia ./cmd/..." "$mpv_pid" "$mpv_log" 0
fi

if [ "$status" -ne 0 ]; then
	printf 'FAILED: %s\n' "$failed_steps" >&2
	exit "$status"
fi
