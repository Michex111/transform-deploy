#!/usr/bin/env bash
# Start the whole platform and leave it running for manual testing.
#
#   scripts/e2e/start_e2e.sh                 # dependencies, api + dashboard, worker, edge, host agent
#   scripts/e2e/start_e2e.sh --no-agent      # without the host agent (nothing can be deployed)
#   scripts/e2e/start_e2e.sh --no-worker --no-edge
#   scripts/e2e/stop_e2e.sh
#
# Everything uses .env.e2e (created with fresh secrets on the first run), the dev compose stack
# (Postgres, registry, S3 mock) and the local transform-identity service, so nothing touches
# production. See docs in common.sh for what each piece is.

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=scripts/e2e/common.sh
source "$SCRIPT_DIR/common.sh"

usage() {
	sed -n '2,10p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
	cat <<'USAGE'

Options:
  --no-worker   do not start the build worker
  --no-edge     do not start the edge router
  --no-agent    do not build or start the host agent
  --no-web      do not build the dashboard (the api serves no pages)
  --rebuild-web rebuild the dashboard even if it looks current
  -h, --help    this help
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
	--no-worker) export E2E_WITH_WORKER=0 ;;
	--no-edge) export E2E_WITH_EDGE=0 ;;
	--no-agent) export E2E_WITH_AGENT=0 ;;
	--no-web) export E2E_WITH_WEB_BUILD=0 ;;
	--rebuild-web) export E2E_REBUILD_WEB=1 ;;
	-h | --help) usage; exit 0 ;;
	*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done
WITH_WORKER=${E2E_WITH_WORKER:-1}
WITH_EDGE=${E2E_WITH_EDGE:-1}
WITH_AGENT=${E2E_WITH_AGENT:-1}
WITH_WEB_BUILD=${E2E_WITH_WEB_BUILD:-1}

fail_cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		log "start-up failed; stopping what was started"
		stop_all
	fi
	return "$status"
}
trap fail_cleanup EXIT

bring_up

trap - EXIT
log "stack is up"
print_endpoints
log "check it with: scripts/e2e/smoke.sh      stop it with: scripts/e2e/stop_e2e.sh"
