#!/usr/bin/env bash
# One-command end-to-end run: start the stack, check it, stop it.
#
#   scripts/e2e/run_e2e.sh                     # start everything, run the smoke checks, stop the stack
#   scripts/e2e/run_e2e.sh --keep              # leave the stack up afterwards (sign in and test by hand)
#   scripts/e2e/run_e2e.sh -k dashboard        # only the smoke checks whose name contains "dashboard"
#   scripts/e2e/run_e2e.sh --no-worker         # without the build worker
#   scripts/e2e/run_e2e.sh --no-api            # use an API that is already running
#   scripts/e2e/run_e2e.sh --go-tests          # then also run the control plane's Docker-backed Go suite
#
# Extra arguments are forwarded to smoke.sh. The environment profile is $E2E_ENV_FILE
# (.env.e2e by default); see scripts/e2e/env.example.

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=scripts/e2e/common.sh
source "$SCRIPT_DIR/common.sh"

KEEP=0
GO_TESTS=0
START_API_PROCESS=1
SMOKE_ARGS=()

usage() {
	sed -n '2,13p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
	cat <<'USAGE'

Options:
  --keep         Leave everything running after the checks (print the addresses and the test login).
  --no-worker    Do not start the build worker.
  --no-edge      Do not start the edge router.
  --no-agent     Do not build or start the host agent.
  --no-web       Do not build the dashboard.
  --rebuild-web  Rebuild the dashboard even if it looks current.
  --no-api       Do not start the API (it must already be running on the configured address).
  --go-tests     After the smoke checks, run `make test-docker` in control-plane/ (slow; touches only cp-it-* containers).
  -h, --help     Show this help.
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
	--keep) KEEP=1 ;;
	--no-worker) export E2E_WITH_WORKER=0 ;;
	--no-edge) export E2E_WITH_EDGE=0 ;;
	--no-agent) export E2E_WITH_AGENT=0 ;;
	--no-web) export E2E_WITH_WEB_BUILD=0 ;;
	--rebuild-web) export E2E_REBUILD_WEB=1 ;;
	--no-api) START_API_PROCESS=0 ;;
	--go-tests) GO_TESTS=1 ;;
	-h | --help) usage; exit 0 ;;
	--) shift; SMOKE_ARGS+=("$@"); break ;;
	*) SMOKE_ARGS+=("$1") ;;
	esac
	shift
done
WITH_WORKER=${E2E_WITH_WORKER:-1}
WITH_EDGE=${E2E_WITH_EDGE:-1}
WITH_AGENT=${E2E_WITH_AGENT:-1}
WITH_WEB_BUILD=${E2E_WITH_WEB_BUILD:-1}

cleanup() {
	local status=$?
	if [ "$KEEP" -eq 1 ] && [ "$status" -eq 0 ]; then
		log "leaving the stack running (--keep)"
		print_endpoints
	elif [ "$KEEP" -eq 1 ]; then
		log "the run failed; leaving the stack running (--keep) so you can look. Logs: $LOG_DIR"
		print_endpoints
	else
		stop_all
	fi
	return "$status"
}
trap cleanup EXIT

if [ "$START_API_PROCESS" -eq 1 ]; then
	bring_up
else
	mkdir -p "$RUN_DIR" "$LOG_DIR" "$PID_DIR" "$DATA_DIR"
	ensure_env_file
	load_env_file
	require_identity
	export_cp_defaults
	api_is_up || die "--no-api was given but nothing answers at $BASE_URL"
	log "assuming the API at $BASE_URL is already running (--no-api)"
fi

set +e
"$SCRIPT_DIR/smoke.sh" ${SMOKE_ARGS[@]+"${SMOKE_ARGS[@]}"}
STATUS=$?
set -e

if [ "$GO_TESTS" -eq 1 ]; then
	log "running the control plane's Docker-backed Go tests (make test-docker)"
	set +e
	(cd "$CP_DIR" && make test-docker)
	GO_STATUS=$?
	set -e
	[ "$STATUS" -eq 0 ] && STATUS=$GO_STATUS
fi

exit "$STATUS"
