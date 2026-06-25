#!/usr/bin/env bash

##################################################################
#  probe_active / probe_passive for PostgreSQL/Patroni.
#  Checks the actual role state without making any changes.
#
#  Exit codes:
#      0 - state matches desired (ok)
#      1 - error: state does not match
#      2 - warning: role in acceptable state but requires attention
##################################################################

set -u

ACTION="${1:-}"
case "$ACTION" in
    probe_active|probe_passive) ;;
    *) echo "no valid params"; exit 1 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=common.sh
source "$SCRIPT_DIR/common.sh"

# patroni auto-failover must be disabled - fail to avoid false positives and split-brain risk
if [[  "$PATRONI_NOFAILOVER" != "true" ]]; then
    echo "warning: autofailover is not disabled (nofailover tag is $PATRONI_NOFAILOVER)"    
    exit 1
fi

# postgresql process is not running yet -  disable pause once to allow run postgresql
if [[ "$PATRONI_STATE" == "stopped" ]]; then
    echo "warning: patroni state is $PATRONI_STATE"
    print_json
    exit 1
fi

# postgresql is running but patroni not paused - set true to disable autofailover 
if [[ "$PATRONI_PAUSED" != "true" ]]; then
    echo "warning: patroni is not paused, pausing to disable autofailover"
    print_json
    exit 1
fi


# --- Role check ---
case "$ACTION" in
    probe_active)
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
                echo "fail: ACTIVE patroni role is replica"
                print_json
                exit 1
                ;;
            *)
                echo "error: ACTIVE role in unexpected patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 1
                ;;
        esac
        ;;

    probe_passive)
        case "$PATRONI_ROLE_STATE" in
            replica)
                echo "PASSIVE role replica ok"
                ;;
            promoted|demoted)
                echo "warning: PASSIVE transient patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 2
                ;;
            primary)
                echo "warning: PASSIVE patroni role is primary. Waiting for current replica to be promoted"
                print_json
                exit 2
                ;;
            *)
                echo "error: PASSIVE role in unexpected patroni state:$PATRONI_ROLE_STATE"
                print_json
                exit 1
                ;;
        esac

        curl -kfsS --max-time 3 "$PATRONI_API/replica?lag=15MB&mode=apply" >/dev/null 2>&1 \
            || { echo "error: replica lag more than 15MB"; print_json; exit 1; }
        curl -kfsS --max-time 3 "$PATRONI_API/replica?lag=3MB&mode=apply" >/dev/null 2>&1 \
            || { echo "warning: replica lag more than 3MB"; print_json; exit 2; }

        print_json
        exit 0
        ;;
esac
