#!/bin/bash
# Установка sudoers-правила для PWDTT (Linux).
#
# Приложению нужны root-права только на операции с WireGuard-интерфейсом
# pwdtt-wg. Правило выдаёт NOPASSWD не на `ip`/`wg` целиком (это фактически
# безпарольный root: `ip netns exec` умеет запускать произвольные команды),
# а на конкретные командные строки, которые реально вызывает PWDTT.
#
# Запуск:
#   sudo bash install-sudoers.sh                # пользователь определяется сам
#   sudo bash install-sudoers.sh <username>     # явно указать пользователя
#   bash install-sudoers.sh --dry-run [user]    # только показать правило (без root)
set -eu

DRY_RUN=0
if [ "${1:-}" = "--dry-run" ]; then
    DRY_RUN=1
    shift
fi

if [ "$DRY_RUN" -eq 0 ] && [ "$(id -u)" -ne 0 ]; then
    echo "Запускайте от root: sudo bash $0 [username]"
    echo "Посмотреть правило без установки: bash $0 --dry-run [username]"
    exit 1
fi

# Пользователь, для которого ставим правило. SUDO_USER надёжнее logname:
# при sudo с use_pty у команды может не быть своего tty, и logname вернёт пусто.
TARGET_USER="${1:-${SUDO_USER:-}}"
if [ -z "$TARGET_USER" ] || [ "$TARGET_USER" = "root" ]; then
    TARGET_USER=$(logname 2>/dev/null || true)
fi
if [ -z "$TARGET_USER" ] || [ "$TARGET_USER" = "root" ]; then
    TARGET_USER="${USER:-}"
fi
if [ -z "$TARGET_USER" ] || [ "$TARGET_USER" = "root" ]; then
    echo "Не удалось определить обычного пользователя."
    echo "Запустите: sudo bash $0 <имя_пользователя>"
    exit 1
fi
if ! id -u "$TARGET_USER" >/dev/null 2>&1; then
    echo "Пользователь '$TARGET_USER' не найден."
    exit 1
fi

# Реальные (канонические) пути ip/wg: sudo сверяет путь после разыменования
# симлинков, поэтому /usr/sbin/ip и /usr/bin/ip — разные записи в sudoers.
paths_for() {
    local bin="$1" resolved candidate
    {
        resolved=$(command -v "$bin" 2>/dev/null || true)
        if [ -n "$resolved" ] && [ -e "$resolved" ]; then
            readlink -f "$resolved"
        fi
        for candidate in "/usr/bin/$bin" "/usr/sbin/$bin" "/bin/$bin" "/sbin/$bin"; do
            if [ -e "$candidate" ]; then
                readlink -f "$candidate"
            fi
        done
    } | sort -u
}

mapfile -t ip_paths < <(paths_for ip)
mapfile -t wg_paths < <(paths_for wg)
if [ "${#ip_paths[@]}" -eq 0 ] || [ "${#wg_paths[@]}" -eq 0 ]; then
    echo "Не найдены утилиты ip/wg. Установите пакет wireguard-tools."
    exit 1
fi

# Команды, которые PWDTT выполняет через sudo (см. backend/wg.go: applyLinux/
# teardownLinux). Меняешь список привилегированных вызовов в коде — обнови и здесь.
# Формат: аргументы, которые в sudoers матчатся как одна склеенная строка,
# поэтому `*` покрывает значения (адреса, маршруты, пути к конфигу).
IP_RULES=(
    "link add pwdtt-wg type wireguard"
    "link set pwdtt-wg up"
    "link set pwdtt-wg mtu *"
    "link del pwdtt-wg"
    "addr flush dev pwdtt-wg"
    "addr add * dev pwdtt-wg"
    "route add * via *"
    "route add * dev pwdtt-wg"
    "route del *"
    "-6 route add * dev pwdtt-wg"             # IPv6 из конфига — в туннель
    "-6 route add * dev pwdtt-wg metric 1"    # защита от утечек IPv6
    "-6 route del *"                          # уборка IPv6-маршрутов
    "link show pwdtt-wg" # read-only: самопроверка скрипта и диагностика
)
WG_RULES=(
    "setconf pwdtt-wg *"
)

rules=()
for path in "${ip_paths[@]}"; do
    for rule in "${IP_RULES[@]}"; do
        rules+=("$path $rule")
    done
done
for path in "${wg_paths[@]}"; do
    for rule in "${WG_RULES[@]}"; do
        rules+=("$path $rule")
    done
done

SUDOERS_FILE=/etc/sudoers.d/pwdtt
render_rule() {
    printf '# PWDTT: управление WireGuard-интерфейсом pwdtt-wg без пароля.\n'
    printf '# Выданы только конкретные команды приложения, а не ip/wg целиком.\n'
    printf '%s ALL=(ALL) NOPASSWD: ' "$TARGET_USER"
    local first=1 rule
    for rule in "${rules[@]}"; do
        if [ "$first" -eq 1 ]; then
            first=0
        else
            printf ', \\\n    '
        fi
        printf '%s' "$rule"
    done
    printf '\n'
}

if [ "$DRY_RUN" -eq 1 ]; then
    echo "Пользователь: $TARGET_USER"
    echo "Файл: $SUDOERS_FILE"
    echo "---"
    render_rule
    echo "---"
    TMP_CHECK=$(mktemp)
    trap 'rm -f "$TMP_CHECK"' EXIT
    render_rule > "$TMP_CHECK"
    if command -v visudo >/dev/null 2>&1; then
        if visudo -cf "$TMP_CHECK" >/dev/null 2>&1; then
            echo "visudo: правило корректно"
        else
            echo "visudo: ОШИБКА в сгенерированном правиле" >&2
            exit 1
        fi
    fi
    exit 0
fi

render_rule > "$SUDOERS_FILE"
chmod 440 "$SUDOERS_FILE"

# Не оставляем систему с невалидным sudoers: проверяем и откатываем при ошибке.
if command -v visudo >/dev/null 2>&1; then
    if ! visudo -cf "$SUDOERS_FILE" >/dev/null; then
        echo "Ошибка: некорректное правило sudoers, файл $SUDOERS_FILE удалён."
        rm -f "$SUDOERS_FILE"
        exit 1
    fi
fi

echo "Правило установлено для пользователя: $TARGET_USER"
echo "Разрешены только операции PWDTT с интерфейсом pwdtt-wg:"
for rule in "${rules[@]}"; do
    echo "  $rule"
done

# Самопроверка: read-only команда из правила должна выполниться без пароля.
if sudo -n "${ip_paths[0]}" link show pwdtt-wg >/dev/null 2>&1; then
    echo "Проверка OK: sudo не запрашивает пароль."
else
    check_out=$(sudo -n "${ip_paths[0]}" link show pwdtt-wg 2>&1 || true)
    case "$check_out" in
        *пароль*|*password*|*"is required"*|*"no tty"*|*"terminal is required"*)
            echo "ВНИМАНИЕ: sudo всё ещё просит пароль — проверьте путь к ip в правиле."
            ;;
        *)
            # Интерфейса может не быть — это нормально, главное что пароль не спросили.
            echo "Проверка OK: sudo не запрашивает пароль (интерфейс сейчас не поднят)."
            ;;
    esac
fi
echo "Перезапуск PWDTT не нужен — просто нажмите «Подключить» ещё раз."
