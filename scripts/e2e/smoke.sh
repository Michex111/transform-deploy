#!/usr/bin/env bash
# Black-box checks against a running stack: "is the whole platform alive right now?"
#
#   scripts/e2e/smoke.sh                 # every check
#   scripts/e2e/smoke.sh -k dashboard    # only checks whose name contains "dashboard"
#   scripts/e2e/smoke.sh --list
#
# It talks to the stack the way a person or the CLI would: the dashboard's static files, the
# sign-in redirect, the REST API with a bearer token from the local identity service, the agent
# gateway (is the host online?) and the edge router. It creates one organization and deletes it
# at the end. Exit status is the number of failed checks (capped at 100).
#
# run_e2e.sh calls this after the stack is up; it also works on its own once start_e2e.sh ran.

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=scripts/e2e/common.sh
source "$SCRIPT_DIR/common.sh"

FILTER=""
LIST=0
while [ $# -gt 0 ]; do
	case "$1" in
	-k) FILTER="${2:-}"; shift ;;
	--list) LIST=1 ;;
	-h | --help)
		sed -n '2,13p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

ensure_env_file
load_env_file
export_cp_defaults
if [ -f "$USER_FILE" ]; then
	# shellcheck disable=SC1090
	. "$USER_FILE"
fi

PASS=0
FAIL=0
SKIP=0
FAILED_NAMES=()
ORG_MADE=0
ORG_SLUG="e2e-$(head -c 4 /dev/urandom | od -An -tx1 | tr -d ' \n')"
TOKEN=""
WORK=$(mktemp -d)

# Whatever the filter, the organization a run made is deleted when it ends.
cleanup_org() {
	[ "$ORG_MADE" -eq 1 ] || return 0
	api POST "/api/v1/orgs/$ORG_SLUG/delete" "{\"confirm\":\"$ORG_SLUG\"}" >/dev/null 2>&1 || true
	ORG_MADE=0
}
trap 'cleanup_org; rm -rf "$WORK"' EXIT

api() {
	# api METHOD PATH [JSON_BODY] -> prints the body; http_status gives the code
	local method=$1 path=$2 body=${3:-}
	local args=(-sS --max-time 20 -o "$WORK/body" -w '%{http_code}' -X "$method" "$BASE_URL$path"
		-H 'Accept: application/json')
	[ -n "$TOKEN" ] && args+=(-H "Authorization: Bearer $TOKEN")
	[ -n "$body" ] && args+=(-H 'Content-Type: application/json' -d "$body")
	# the status goes through a file: `x=$(api ...)` runs in a subshell, and a variable set there is lost
	curl "${args[@]}" >"$WORK/status" 2>/dev/null || echo 000 >"$WORK/status"
	cat "$WORK/body"
}

http_status() {
	cat "$WORK/status" 2>/dev/null || echo 000
}

expect_status() {
	# expect_status WANT GOT WHAT
	if [ "$2" != "$1" ]; then
		echo "expected HTTP $1 from $3, got $2: $(head -c 300 "$WORK/body" 2>/dev/null)"
		return 1
	fi
}

jq_py() {
	python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"
}

run_check() {
	local name=$1
	if [ -n "$FILTER" ] && [[ "$name" != *"$FILTER"* ]]; then
		return 0
	fi
	if [ "$LIST" -eq 1 ]; then
		echo "$name"
		return 0
	fi
	local out status
	# not `$(...)`: a check runs in this shell so that TOKEN, set by bearer_token, reaches the checks after it
	set +e
	"check_$name" >"$WORK/out" 2>&1
	status=$?
	set -e
	out=$(cat "$WORK/out")
	case "$status" in
	0) PASS=$((PASS + 1)); printf '  PASS  %s\n' "$name" ;;
	77) SKIP=$((SKIP + 1)); printf '  SKIP  %s  (%s)\n' "$name" "$out" ;;
	*)
		FAIL=$((FAIL + 1))
		FAILED_NAMES+=("$name")
		printf '  FAIL  %s\n' "$name"
		printf '        %s\n' "$out"
		;;
	esac
}

skip() { echo "$*"; }

# An access token for the test account, fetched once (so `-k name` works without running bearer_token first).
need_token() {
	[ -n "$TOKEN" ] && return 0
	[ -n "${E2E_USER_NAME:-}" ] || { skip "no test account ($USER_FILE is missing; run start_e2e.sh first)"; return 1; }
	TOKEN=$(user_token 2>/dev/null) || { skip "could not get an access token for the test account"; return 1; }
}

# ---------------------------------------------------------------------------
# Checks
# ---------------------------------------------------------------------------

check_identity_discovery() {
	curl -fsS --max-time 5 "$IDENTITY_URL/.well-known/openid-configuration" | jq_py 'd["issuer"]' >/dev/null
}

check_api_health() {
	curl -fsS --max-time 5 "$BASE_URL/healthz" >/dev/null
	curl -fsS --max-time 5 "$BASE_URL/readyz" >/dev/null
}

check_dashboard_index() {
	local html
	html=$(curl -fsS --max-time 10 "$BASE_URL/")
	grep -q '<div id="root"' <<<"$html" || { echo "no #root in /"; return 1; }
	# the built script is served with its own content type and is not an HTML fallback
	local asset type
	asset=$(grep -oE '/assets/[^"]+\.js' <<<"$html" | head -n1)
	[ -n "$asset" ] || { echo "index.html names no script under /assets/"; return 1; }
	type=$(curl -fsS --max-time 10 -o /dev/null -w '%{content_type}' "$BASE_URL$asset")
	case "$type" in *javascript*) ;; *) echo "$asset is $type"; return 1 ;; esac
}

check_dashboard_deep_links() {
	local path
	for path in /login /home /pricing /docs /acme /acme/p/some-project/deployments; do
		curl -fsS --max-time 10 "$BASE_URL$path" | grep -q '<div id="root"' || { echo "$path did not serve the app"; return 1; }
	done
}

check_dashboard_api_paths_are_not_pages() {
	# the control plane's own paths must never fall back to index.html
	local body
	body=$(curl -sS --max-time 10 -H 'Accept: application/json' "$BASE_URL/api/v1/nothing-here" || true)
	if grep -q '<div id="root"' <<<"$body"; then echo "/api/v1/nothing-here returned the dashboard"; return 1; fi
}

check_cli_config() {
	local issuer
	issuer=$(curl -fsS --max-time 5 "$BASE_URL/api/v1/cli/config" | jq_py 'd["issuer"]')
	[ "${issuer%/}" = "${CP_IDENTITY_ISSUER%/}" ] || { echo "issuer is $issuer, expected $CP_IDENTITY_ISSUER"; return 1; }
}

check_signed_out_is_401() {
	local saved=$TOKEN
	TOKEN=""
	api GET /api/v1/me >/dev/null
	TOKEN=$saved
	expect_status 401 "$(http_status)" "GET /api/v1/me without credentials"
}

# The dashboard's own sign-in: a password posted to the control plane starts a session that /me accepts.
check_password_sign_in() {
	[ -n "${E2E_USER_NAME:-}" ] || { skip "no test account ($USER_FILE is missing; run start_e2e.sh first)"; return 77; }
	local jar status
	jar=$(mktemp)
	# The password goes in on stdin, so it is in no process listing.
	status=$(python3 -c 'import json,os,sys; print(json.dumps({"login": sys.argv[1], "password": sys.stdin.read()}))' \
		"$E2E_USER_NAME" < <(printf '%s' "$E2E_USER_PASSWORD") |
		curl -sS --max-time 15 -o /dev/null -w '%{http_code}' -c "$jar" -H 'content-type: application/json' --data-binary @- "$BASE_URL/api/v1/auth/login")
	[ "$status" = 204 ] || { rm -f "$jar"; echo "sign-in answered $status"; return 1; }
	status=$(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' -b "$jar" "$BASE_URL/api/v1/me")
	rm -f "$jar"
	[ "$status" = 200 ] || { echo "GET /api/v1/me with the session answered $status"; return 1; }
}

check_bearer_token() {
	need_token || return 77
	local me
	me=$(api GET /api/v1/me)
	expect_status 200 "$(http_status)" "GET /api/v1/me with the test account's token" || return 1
	jq_py 'd["user"]["email"] or d["user"]["name"] or "ok"' <<<"$me" >/dev/null 2>&1 || true
}

# Creates the organization the checks share, once.
need_org() {
	need_token || return 1
	[ "$ORG_MADE" -eq 1 ] && return 0
	api POST /api/v1/orgs "{\"slug\":\"$ORG_SLUG\",\"name\":\"E2E $ORG_SLUG\"}" >/dev/null
	expect_status 201 "$(http_status)" "POST /api/v1/orgs" || return 1
	ORG_MADE=1
}

check_org_lifecycle() {
	need_org || return 77
	api GET "/api/v1/orgs/$ORG_SLUG" >/dev/null
	expect_status 200 "$(http_status)" "GET /api/v1/orgs/$ORG_SLUG" || return 1
	local listed
	listed=$(api GET /api/v1/orgs)
	grep -q "$ORG_SLUG" <<<"$listed" || { echo "the new organization is not in GET /api/v1/orgs"; return 1; }
	api GET "/api/v1/orgs/$ORG_SLUG/members" >/dev/null
	expect_status 200 "$(http_status)" "members" || return 1
}

check_org_read_endpoints() {
	need_org || return 77
	local path
	for path in plan usage billing projects stores sandboxes disks events audit invoices webhooks protection blob-regions; do
		api GET "/api/v1/orgs/$ORG_SLUG/$path" >/dev/null
		case "$(http_status)" in
		200) ;;
		# a plan that does not include the feature answers 402/403; that is an answer, not an outage
		402 | 403) ;;
		*) echo "GET /api/v1/orgs/$ORG_SLUG/$path -> $(http_status): $(head -c 200 "$WORK/body")"; return 1 ;;
		esac
	done
	api GET /api/v1/plans >/dev/null
	expect_status 200 "$(http_status)" "GET /api/v1/plans"
}

check_personal_access_token() {
	need_token || return 77
	local made pat
	made=$(api POST /api/v1/me/tokens '{"name":"e2e smoke","expires_in_days":1}')
	if [ "$(http_status)" = "403" ]; then skip "creating a token needs a browser sign-in, not a bearer token"; return 77; fi
	expect_status 201 "$(http_status)" "POST /api/v1/me/tokens" || return 1
	pat=$(jq_py 'd.get("value") or ""' <<<"$made")
	[ -n "$pat" ] || { echo "the answer holds no token"; return 1; }
	local saved=$TOKEN
	TOKEN=$pat
	api GET /api/v1/me >/dev/null
	TOKEN=$saved
	expect_status 200 "$(http_status)" "GET /api/v1/me with the personal access token" || return 1
	local id
	id=$(jq_py 'd["token"].get("id") or ""' <<<"$made")
	[ -n "$id" ] && api DELETE "/api/v1/me/tokens/$id" >/dev/null
	return 0
}

check_host_online() {
	is_running agent || { skip "the host agent is not running (started with --no-agent?)"; return 77; }
	need_token || return 77
	local hosts
	hosts=$(api GET /api/v1/hosts)
	[ "$(http_status)" = "403" ] && { skip "the test account is not a platform administrator (CP_BOOTSTRAP_ADMIN_SUBS)"; return 77; }
	expect_status 200 "$(http_status)" "GET /api/v1/hosts" || return 1
	local state
	# retry for a few seconds: the agent dials in right after it starts
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		state=$(jq_py '",".join(sorted({h.get("status") or h.get("state") or "?" for h in (d if isinstance(d, list) else d.get("hosts", d.get("items", [])))}))' <<<"$hosts" 2>/dev/null || true)
		case "$state" in *online* | *connected* | *ready*) return 0 ;; esac
		sleep 2
		hosts=$(api GET /api/v1/hosts)
	done
	echo "no host reports online (state: ${state:-none}); see $(log_file agent)"
	return 1
}

check_edge_router() {
	is_running edge || { skip "the edge router is not running (started with --no-edge?)"; return 77; }
	local status
	status=$(curl -sS --max-time 5 -o /dev/null -w '%{http_code}' -H 'Host: nothing.'"$EDGE_DOMAIN" "http://127.0.0.1:$EDGE_PORT/" || echo 000)
	case "$status" in
	404 | 421 | 503) ;;
	*) echo "the router answered $status for an unknown host (expected 404/421/503)"; return 1 ;;
	esac
}

check_registry() {
	curl -fsS --max-time 5 "http://$CP_REGISTRY_ADDR/v2/" >/dev/null
}

check_object_storage() {
	curl -fsS --max-time 5 "http://$CP_S3_ENDPOINT/$CP_S3_BUCKET?list-type=2" >/dev/null
}

check_cli_whoami() {
	[ -x "$BIN_DIR/transform" ] || { skip "the transform CLI was not built"; return 77; }
	need_token || return 77
	TRANSFORM_TOKEN=$TOKEN TRANSFORM_SERVER=$BASE_URL TRANSFORM_CONFIG_DIR="$WORK/cli" \
		"$BIN_DIR/transform" whoami >/dev/null
}

check_zz_cleanup_org() {
	[ "$ORG_MADE" -eq 1 ] || { skip "no organization was created"; return 77; }
	api POST "/api/v1/orgs/$ORG_SLUG/delete" "{\"confirm\":\"$ORG_SLUG\"}" >/dev/null
	case "$(http_status)" in 200 | 202 | 204) ;; *) echo "deleting $ORG_SLUG -> $(http_status): $(head -c 200 "$WORK/body")"; return 1 ;; esac
	ORG_MADE=0
	api GET "/api/v1/orgs/$ORG_SLUG" >/dev/null
	[ "$(http_status)" = "404" ] || { echo "$ORG_SLUG is still there after deleting it (HTTP $(http_status))"; return 1; }
}

CHECKS=(
	identity_discovery
	api_health
	dashboard_index
	dashboard_deep_links
	dashboard_api_paths_are_not_pages
	cli_config
	signed_out_is_401
	password_sign_in
	registry
	object_storage
	bearer_token
	org_lifecycle
	org_read_endpoints
	personal_access_token
	host_online
	edge_router
	cli_whoami
	zz_cleanup_org
)

[ "$LIST" -eq 1 ] || log "smoke checks against $BASE_URL"
for name in "${CHECKS[@]}"; do
	run_check "$name"
done

if [ "$LIST" -eq 1 ]; then
	exit 0
fi
printf '\n  %d passed, %d failed, %d skipped\n' "$PASS" "$FAIL" "$SKIP" >&2
if [ "$FAIL" -gt 0 ]; then
	printf '  failed: %s\n' "${FAILED_NAMES[*]}" >&2
	exit $((FAIL > 100 ? 100 : FAIL))
fi
