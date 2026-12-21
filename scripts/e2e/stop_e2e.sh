#!/usr/bin/env bash
# Stop what start_e2e.sh / run_e2e.sh started.
#
#   scripts/e2e/stop_e2e.sh            # api, worker, edge, agent (dependencies keep running)
#   scripts/e2e/stop_e2e.sh --deps     # also stop Postgres, registry and S3 mock (data is kept)
#   scripts/e2e/stop_e2e.sh --purge    # --deps, and delete the compose volumes and .e2e-run/ state
#                                      #   (the env file and the identity account are not touched)

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=scripts/e2e/common.sh
source "$SCRIPT_DIR/common.sh"

DEPS=0
PURGE=0
while [ $# -gt 0 ]; do
	case "$1" in
	--deps) DEPS=1 ;;
	--purge) DEPS=1; PURGE=1 ;;
	-h | --help) sed -n '2,8p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
	*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

stop_all
# Containers the worker and the agent started for builds and deployments carry these labels; leave them
# alone unless asked, since they hold the deployed services.
if [ "$PURGE" -eq 1 ]; then
	log "removing the dev compose volumes and $RUN_DIR"
	compose down -v >/dev/null 2>&1 || true
	rm -rf "$RUN_DIR"
elif [ "$DEPS" -eq 1 ]; then
	stop_deps
fi
log "stopped"
