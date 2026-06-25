#!/usr/bin/env bash
##################################################################
#  Универсальный set: set_active / set_passive / force_stop.
#  Обрабатывает контейнеры (CONTAINERS_INCLUDE_MASK) и/или
#  сервисы systemd (SERVICES_INCLUDE_MASK).
#
#  Использование:
#      set_services.sh set_active  --env /abs/path/default.env
#      set_services.sh set_passive -e   ./rel/path/default.env
#      set_services.sh force_stop  --env /abs/path/default.env
#
#  Exit codes:
#      0 - состояние соответствует desired (ok)
#      1 - ошибка: действие не удалось
#      2 - предупреждение: действие выполнено, требуется повторная проверка
##################################################################

set -u

ACTION="${1:-}"
shift || true

case "$ACTION" in
    set_active|set_passive|force_stop) ;;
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
        set_active)
            if [[ $C_TOTAL -eq 0 ]]; then
                echo "error: no containers found matching filter"
                BLOCK_EXIT=1
            elif [[ $C_NOT_RUNNING -eq 0 ]]; then
                echo "ACTIVE: all $C_TOTAL containers already running"
                BLOCK_EXIT=0
            else
                C_NOT_RUNNING_NAMES="$(echo "$CONTAINERS_LIST" | grep -v "^running:" | cut -d: -f2-)"
                echo "warning: starting $C_NOT_RUNNING of $C_TOTAL containers"
                if ! echo "$C_NOT_RUNNING_NAMES" | xargs -r docker start >/dev/null 2>&1; then
                    echo "error: failed to start some containers"
                    BLOCK_EXIT=1
                else
                    BLOCK_EXIT=2
                fi
            fi
            ;;
        set_passive)
            if [[ $C_RUNNING -eq 0 ]]; then
                echo "PASSIVE: all $C_TOTAL containers already stopped"
                BLOCK_EXIT=0
            else
                C_RUNNING_NAMES="$(echo "$CONTAINERS_LIST" | grep "^running:" | cut -d: -f2-)"
                echo "warning: stopping $C_RUNNING of $C_TOTAL containers (async)"
                while IFS= read -r name; do
                    docker stop "$name" >/dev/null 2>&1 &
                done <<< "$C_RUNNING_NAMES"
                BLOCK_EXIT=2
            fi
            ;;
        force_stop)
            if [[ $C_RUNNING -eq 0 ]]; then
                echo "all $C_TOTAL containers already stopped"
                BLOCK_EXIT=0
            else
                C_RUNNING_NAMES="$(echo "$CONTAINERS_LIST" | grep "^running:" | cut -d: -f2-)"
                echo "force stopping $C_RUNNING containers (async)"
                while IFS= read -r name; do
                    docker stop -t 0 "$name" >/dev/null 2>&1 &
                done <<< "$C_RUNNING_NAMES"
                BLOCK_EXIT=0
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
        set_active)
            if [[ $S_TOTAL -eq 0 ]]; then
                echo "error: no services found matching filter"
                BLOCK_EXIT=1
            elif [[ $S_NOT_RUNNING -eq 0 ]]; then
                echo "ACTIVE: all $S_TOTAL services already running"
                BLOCK_EXIT=0
            else
                S_NOT_RUNNING_NAMES="$(echo "$SERVICES_LIST" | grep -v "^running:" | cut -d: -f2-)"
                echo "warning: starting $S_NOT_RUNNING of $S_TOTAL services"
                if ! echo "$S_NOT_RUNNING_NAMES" | xargs -r systemctl start >/dev/null 2>&1; then
                    echo "error: failed to start some services"
                    BLOCK_EXIT=1
                else
                    BLOCK_EXIT=2
                fi
            fi
            ;;
        set_passive)
            if [[ $S_RUNNING -eq 0 ]]; then
                echo "PASSIVE: all $S_TOTAL services already stopped"
                BLOCK_EXIT=0
            else
                S_RUNNING_NAMES="$(echo "$SERVICES_LIST" | grep "^running:" | cut -d: -f2-)"
                echo "warning: stopping $S_RUNNING of $S_TOTAL services"
                if ! echo "$S_RUNNING_NAMES" | xargs -r systemctl stop >/dev/null 2>&1; then
                    echo "error: failed to stop some services"
                    BLOCK_EXIT=1
                else
                    BLOCK_EXIT=2
                fi
            fi
            ;;
        force_stop)
            if [[ $S_RUNNING -eq 0 ]]; then
                echo "all $S_TOTAL services already stopped"
                BLOCK_EXIT=0
            else
                S_RUNNING_NAMES="$(echo "$SERVICES_LIST" | grep "^running:" | cut -d: -f2-)"
                if ! echo "$S_RUNNING_NAMES" | xargs -r systemctl stop >/dev/null 2>&1; then
                    error_exit "failed to force stop services"
                fi
                echo "force stopped $S_RUNNING services"
                BLOCK_EXIT=0
            fi
            ;;
    esac

    EXIT_CODE=$(update_exit $EXIT_CODE $BLOCK_EXIT)
fi

exit $EXIT_CODE
