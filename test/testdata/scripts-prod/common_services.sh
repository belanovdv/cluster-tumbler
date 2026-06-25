##################################################################
#  Общая инициализация для probe_services.sh и set_services.sh.
#  Файл предназначен для source, не для прямого запуска.
#
#  Ожидает от вызывающего скрипта:
#      SCRIPT_DIR  — абсолютный путь к директории скрипта
#      ACTION      — имя действия
#      ENV_FILE    — путь к env-файлу (обязателен; ошибка если не задан)
#
#  Экспортирует в вызывающий скрипт:
#      CONTAINERS_BLOCK_ENABLED  — true если CONTAINERS_INCLUDE_MASK задан
#      SERVICES_BLOCK_ENABLED    — true если SERVICES_INCLUDE_MASK задан
#      CONTAINERS_LIST           — список контейнеров (state:name), если блок включён
#      SERVICES_LIST             — список сервисов (substate:unit), если блок включён
##################################################################

CONTAINERS_LIST=""
SERVICES_LIST=""

error_exit() {
    echo "$1"
    exit 1
}

# update_exit: приоритет 1 > 2 > 0
# Usage: EXIT_CODE=$(update_exit $EXIT_CODE $BLOCK_EXIT)
update_exit() {
    local cur=$1 new=$2
    if   [[ $new -eq 1 ]];                   then echo 1
    elif [[ $new -eq 2 && $cur -ne 1 ]]; then echo 2
    else echo "$cur"
    fi
}

# --- Env file loading ---
[[ -n "${ENV_FILE:-}" ]] || error_exit "error: --env flag is required"

# Resolve path: relative (not starting with /) → relative to script dir
if [[ "$ENV_FILE" != /* ]]; then
    ENV_FILE="$SCRIPT_DIR/${ENV_FILE#./}"
fi

[[ -f "$ENV_FILE" ]] || error_exit "error: env file not found: $ENV_FILE"

set -a
# shellcheck source=/dev/null
source "$ENV_FILE"
set +a

# --- Determine which blocks are enabled ---
CONTAINERS_BLOCK_ENABLED=false
SERVICES_BLOCK_ENABLED=false

[[ -n "${CONTAINERS_INCLUDE_MASK:-}" ]] && CONTAINERS_BLOCK_ENABLED=true
[[ -n "${SERVICES_INCLUDE_MASK:-}" ]]   && SERVICES_BLOCK_ENABLED=true

if [[ "$CONTAINERS_BLOCK_ENABLED" == false && "$SERVICES_BLOCK_ENABLED" == false ]]; then
    error_exit "error: neither CONTAINERS_INCLUDE_MASK nor SERVICES_INCLUDE_MASK is set in env"
fi

# --- Containers block initialization ---
if [[ "$CONTAINERS_BLOCK_ENABLED" == true ]]; then
    command -v docker >/dev/null 2>&1 || error_exit "docker command not found"
    docker info >/dev/null 2>&1       || error_exit "docker command not working"

    CONTAINERS_EXCLUDE_MASK="${CONTAINERS_EXCLUDE_MASK:-^$}"

    refresh_containers() {
        CONTAINERS_LIST="$(docker ps -a --format "{{.State}}:{{.Names}}" \
            | grep -E  "$CONTAINERS_INCLUDE_MASK" \
            | grep -Ev "$CONTAINERS_EXCLUDE_MASK")"
    }

    print_containers() {
        echo "$CONTAINERS_LIST" | sed 's/:/: /'
    }

    refresh_containers
fi

# --- Services block initialization ---
if [[ "$SERVICES_BLOCK_ENABLED" == true ]]; then
    command -v systemctl >/dev/null 2>&1 || error_exit "systemctl not found"
    systemctl list-units --type=service --no-pager >/dev/null 2>&1 || error_exit "systemctl not accessible"

    SERVICES_EXCLUDE_MASK="${SERVICES_EXCLUDE_MASK:-^$}"

    refresh_services() {
        SERVICES_LIST="$(systemctl list-units --type=service --all --plain --no-legend --no-pager \
            | awk '{print $4":"$1}' \
            | grep -E  "$SERVICES_INCLUDE_MASK" \
            | grep -Ev "$SERVICES_EXCLUDE_MASK")"
    }

    print_services() {
        echo "$SERVICES_LIST" | sed 's/:/: /'
    }

    refresh_services
fi
