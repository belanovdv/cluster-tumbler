##################################################################
#  Shared variables, functions and prerequisite checks for
#  probe_postgresql.sh and set_postgresql.sh.
#  Intended to be sourced, not executed directly.
#
#  Required from the calling script:
#      SCRIPT_DIR  - absolute path to the script directory
#      ACTION      - action name (probe_active|probe_passive|
#                    set_active|set_passive|force_stop)
#
#  Exports to the calling script:
#      JQ                  - path to jq executable
#      AUTH                - user:password for Patroni REST API
#      PATRONI_API         - base URL for Patroni REST API
#      PATRONI_STATE       - patroni process state: running | stopped | starting | stopping
#      PATRONI_ROLE_STATE  - node role in cluster: primary | replica | promoted | demoted
#      PATRONI_NAME        - node name in patroni cluster
#
#  Exit codes:
#      0 - state matches desired (ok)
#      1 - error: state does not match, convergence required
#      2 - warning: role in acceptable state but requires attention
##################################################################

if [[ -f "$SCRIPT_DIR/default.env" ]]; then
    set -a
    # shellcheck source=/dev/null
    source "$SCRIPT_DIR/default.env"
    set +a
fi

ROLE_DIR=${ROLE_DIR:-"."}
JQ=${JQ_PATH:-"test/testdata/bin/jq"}

error_exit() {
    echo "$1"
    exit 1
}

print_json() {
    echo "$status" | "$JQ" .
}

# set_nofailover VALUE — silently patches nofailover tag; does not affect exit code
set_nofailover() {
    curl -kfsS -u "$AUTH" -X PATCH -H "Content-Type: application/json" \
        --max-time 5 "$PATRONI_API/config" \
        -d "{\"tags\":{\"nofailover\":$1}}" >/dev/null 2>&1 || true
}

# --- Prerequisites ---
command -v docker >/dev/null 2>&1 || error_exit "docker command not found"
docker info >/dev/null 2>&1     || error_exit "docker command not working"
command -v curl >/dev/null 2>&1 || error_exit "curl command not found"
[[ -x "$JQ" ]]                  || error_exit "jq is not executable: $JQ"
echo '{"ok":true}' | "$JQ" -e '.ok == true' >/dev/null 2>&1 || error_exit "jq is not working"

PATRONI_API_USER=${PATRONI_API_USER:-"patroni"}
PATRONI_API_PASSWORD=${PATRONI_API_PASSWORD:-"P@ssw0rd"}
PATRONI_CONTAINER_FILTER='name=patroni.*hatools'
AUTH="$PATRONI_API_USER:$PATRONI_API_PASSWORD"
PATRONI_API="${PATRONI_API:-https://localhost:8008}"

# --- Container ---
CONTAINER_ID="$(docker ps -aqf "$PATRONI_CONTAINER_FILTER" | head -n1)"
[[ -n "$CONTAINER_ID" ]] || error_exit "patroni container not found"

CONTAINER_STATUS="$(docker inspect -f '{{.State.Status}}' "$CONTAINER_ID" 2>/dev/null)"
if [[ "$CONTAINER_STATUS" != "running" ]]; then
    echo "patroni container is not running"
    case "$ACTION" in
        force_stop) echo "patroni container already stopped"; exit 0 ;;
        set_active|set_passive) docker start "$CONTAINER_ID" >/dev/null 2>&1 || true ;;
    esac
    exit 1
fi

# force_stop: container is running - stop it and exit
if [[ "$ACTION" == "force_stop" ]]; then
    docker stop "$CONTAINER_ID" >/dev/null 2>&1 || error_exit "failed to stop patroni container"
    echo "patroni container forced stopped"
    exit 0
fi

# --- Patroni API ---
status="$(curl -kfsS --max-time 3 "$PATRONI_API/patroni" 2>/dev/null)" \
    || error_exit "failed to get patroni status json"
echo "$status" | "$JQ" -e . >/dev/null 2>&1 \
    || error_exit "failed to get valid patroni status json"

config="$(curl -kfsS --max-time 3 "$PATRONI_API/config" 2>/dev/null)" \
    || error_exit "failed to get patroni config json"
echo "$config" | "$JQ" -e . >/dev/null 2>&1 \
    || error_exit "failed to get valid patroni config json"


PATRONI_STATE="$(echo "$status"      | "$JQ" -r '.state // empty')"   # running | stopped | starting | stopping
PATRONI_ROLE_STATE="$(echo "$status" | "$JQ" -r '.role // empty')"    # primary | replica | promoted | demoted
PATRONI_NAME="$(echo "$status"       | "$JQ" -r '.patroni.name // empty')"
PATRONI_PAUSED="$(echo "$config" | "$JQ" -r '.pause // false')" # must be true, to disable autofailover. But false after container restart
PATRONI_NOFAILOVER="$(echo "$config" | "$JQ" -r '.tags.nofailover // empty')" # true - autofailover disabled, false - enabled


[[ -n "$PATRONI_STATE" ]]     || error_exit "invalid patroni api response: empty state"
[[ -n "$PATRONI_ROLE_STATE" ]] || error_exit "invalid patroni api response: empty role"
[[ -n "$PATRONI_NAME" ]]    || error_exit "invalid patroni api response: empty patroni.name"
