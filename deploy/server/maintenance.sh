#!/bin/sh
# Ежедневное обслуживание (goanime-maintenance.service, ADR 0008): cleanup, audit-purge, retention-purge (ADR 0085),
# views-purge, posters-gc, avatars-gc.
# Ставится install.sh вне релиза (/usr/local/lib/goanime/maintenance.sh), поэтому переживает откат:
# команды, которых нет в установленном bin/admin (старый релиз), пропускаются с сообщением, а не валят таймер.
# Старый бинарник без «commands» — выполняется только cleanup (есть во всех версиях).
# Переопределение для тестов: ADMIN_BIN.
B=${ADMIN_BIN:-/opt/anime_go/bin/admin}
L=$("$B" commands 2>/dev/null) || L=cleanup
r=0
for c in cleanup audit-purge retention-purge views-purge posters-gc avatars-gc; do
  if printf '%s\n' "$L" | grep -qx -- "$c"; then
    "$B" "$c" || { echo "обслуживание: $c завершилась с ошибкой" >&2; r=1; }
  else
    echo "обслуживание: пропуск $c — нет в установленном bin/admin"
  fi
done
exit $r
