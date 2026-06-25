#!/usr/bin/env bash

##################################################################
#  set_active / set_passive / force_stop for PostgreSQL/Patroni.
#  Performs active actions to converge role to desired state.
#
#  Exit codes:
#      0 - state matches desired (ok)
#      1 - error: action failed or state does not match
#      2 - warning: action performed, recheck required
##################################################################

set -u

ACTION="${1:-}"
case "$ACTION" in
    set_active|set_passive|force_stop) ;;
    *) echo "no valid params"; exit 1 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "$SCRIPT_DIR/common.sh"

# patroni auto-failover must be disabled - fail to avoid false positives and split-brain risk
if [[  "$PATRONI_NOFAILOVER" != "true" ]]; then
    echo "warning: autofailover is not disabled (nofailover tag is $PATRONI_NOFAILOVER)"    
    curl -ksS -u "$AUTH" -X PATCH -H "Content-Type: application/json" \
                     --connect-timeout 2 \
                     --max-time 3 \
                     "$PATRONI_API/config" -d "{\"tags\":{\"nofailover\":true}}" >/dev/null 2>&1 || true
                
    exit 2
fi

# postgresql process is not running yet -  restart node to enable postgresql start
if [[ "$PATRONI_STATE" == "stopped" ]]; then
    echo "warning: patroni state is $PATRONI_STATE"
    curl -ksS -u "$AUTH" -X POST \
                     --connect-timeout 2 \
                     --max-time 3 \
                     "$PATRONI_API/restart" >/dev/null 2>&1 || true
    exit 2
fi

# postgresql is running but patroni not paused - set true to disable autofailover 
if [[ "$PATRONI_PAUSED" == "false" ]]; then
    echo "warning: patroni is not paused, autofailover must disabled"
    curl -ksS -u "$AUTH" -X PATCH -H "Content-Type: application/json" \
                     --connect-timeout 2 \
                     --max-time 3 \
                     "$PATRONI_API/config" -d '{"pause": true}' >/dev/null 2>&1 || true                     
    
    exit 2
fi

# --- Role check ---
case "$ACTION" in
    set_active)
        case "$PATRONI_ROLE_STATE" in
            primary)
                echo "ACTIVE role primary ok"
                print_json
                exit 0
                ;;
            promoted)
                echo "warning: ACTIVE transient patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 2
                ;;
            replica|demoted)
                echo "warning: ACTIVE patroni role is replica. Perform promote request"
                curl -ksS -u "$AUTH" -X POST -H "Content-Type: application/json" \
                     --connect-timeout 2 \
                     --max-time 3 \
                     "$PATRONI_API/failover" -d "{\"candidate\":\"$PATRONI_NAME\"}" >/dev/null 2>&1 || true
                print_json
                exit 2
                ;;
            *)
                echo "error: ACTIVE role in unexpected patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 1
                ;;
        esac
        ;;

    set_passive)
        set_nofailover true

        case "$PATRONI_ROLE_STATE" in
            replica)
                echo "PASSIVE role replica ok"
                print_json
                exit 0
                ;;
            promoted|demoted)
                echo "warning: PASSIVE transient patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 2
                ;;
            primary)
                echo "warning: PASSIVE patroni role is primary. Waiting for replica to be promoted"
                print_json
                exit 2
                ;;
            *)
                echo "error: PASSIVE role in unexpected patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 1
                ;;
        esac
        ;;
esac
