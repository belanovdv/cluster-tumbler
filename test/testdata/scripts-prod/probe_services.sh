#!/usr/bin/env bash
##################################################################
#  Универсальный probe: probe_active / probe_passive.
#  Обрабатывает контейнеры (CONTAINERS_INCLUDE_MASK) и/или
#  сервисы systemd (SERVICES_INCLUDE_MASK).
#
#  Использование:
#      probe_services.sh probe_active  --env /abs/path/default.env
#      probe_services.sh probe_passive -e   ./rel/path/default.env
#
#  Exit codes:
#      0 - состояние соответствует desired (ok)
#      1 - ошибка: состояние не соответствует
##################################################################

set -u

ACTION="${1:-}"
shift || true

case "$ACTION" in
    probe_active|probe_passive) ;;
    *) echo "no valid params"; exit 1 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

ENV_FILE=""
while [[ $# -gt 0 ]]; do
    case "$1" in
        -e|--env)
            shift
            ENV_FILE="${1:-}"
            shift
            ;;
        *)
            echo "unknown argument: $1"; exit 1
            ;;
    esac
done

# shellcheck source=common_services.sh
source "$SCRIPT_DIR/common_services.sh"

EXIT_CODE=0

# --- Containers block ---
if [[ "$CONTAINERS_BLOCK_ENABLED" == true ]]; then
    if [[ -n "$CONTAINERS_LIST" ]]; then
        C_TOTAL=$(echo "$CONTAINERS_LIST" | wc -l | tr -d ' ')
        C_RUNNING=$(echo "$CONTAINERS_LIST" | grep -c "^running:" || true)
    else
        C_TOTAL=0
        C_RUNNING=0
    fi
    C_NOT_RUNNING=$((C_TOTAL - C_RUNNING))

    case "$ACTION" in
        probe_active)
            if [[ $C_TOTAL -eq 0 ]]; then
                echo "error: no containers found matching filter"
                BLOCK_EXIT=1
            elif [[ $C_NOT_RUNNING -eq 0 ]]; then
                echo "ACTIVE: all $C_TOTAL containers running"
                print_containers
                BLOCK_EXIT=0
            else
                echo "error: ACTIVE $C_RUNNING/$C_TOTAL containers running, $C_NOT_RUNNING stopped"
                print_containers
                BLOCK_EXIT=1
            fi
            ;;
        probe_passive)
            if [[ $C_TOTAL -eq 0 ]]; then
                echo "error: no containers found matching filter"
                BLOCK_EXIT=1
            elif [[ $C_RUNNING -eq 0 ]]; then
                echo "PASSIVE: all $C_TOTAL containers stopped"
                print_containers
                BLOCK_EXIT=0
            else
                echo "error: PASSIVE $C_RUNNING/$C_TOTAL containers still running"
                print_containers
                BLOCK_EXIT=1
            fi
            ;;
    esac

    EXIT_CODE=$(update_exit $EXIT_CODE $BLOCK_EXIT)
fi

# --- Services block ---
if [[ "$SERVICES_BLOCK_ENABLED" == true ]]; then
    if [[ -n "$SERVICES_LIST" ]]; then
        S_TOTAL=$(echo "$SERVICES_LIST" | wc -l | tr -d ' ')
        S_RUNNING=$(echo "$SERVICES_LIST" | grep -c "^running:" || true)
    else
        S_TOTAL=0
        S_RUNNING=0
    fi
    S_NOT_RUNNING=$((S_TOTAL - S_RUNNING))

    case "$ACTION" in
        probe_active)
            if [[ $S_TOTAL -eq 0 ]]; then
                echo "error: no services found matching filter"
                BLOCK_EXIT=1
            elif [[ $S_NOT_RUNNING -eq 0 ]]; then
                echo "ACTIVE: all $S_TOTAL services running"
                print_services
                BLOCK_EXIT=0
            else
                echo "error: ACTIVE $S_RUNNING/$S_TOTAL services running, $S_NOT_RUNNING stopped"
                print_services
                BLOCK_EXIT=1
            fi
            ;;
        probe_passive)
            if [[ $S_TOTAL -eq 0 ]]; then
                echo "error: no services found matching filter"
                BLOCK_EXIT=1
            elif [[ $S_RUNNING -eq 0 ]]; then
                echo "PASSIVE: all $S_TOTAL services stopped"
                print_services
                BLOCK_EXIT=0
            else
                echo "error: PASSIVE $S_RUNNING/$S_TOTAL services still running"
                print_services
                BLOCK_EXIT=1
            fi
            ;;
    esac

    EXIT_CODE=$(update_exit $EXIT_CODE $BLOCK_EXIT)
fi

exit $EXIT_CODE
