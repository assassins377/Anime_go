#!/usr/bin/env bash
# Аудит 2026-11-23, Н4 (ADR 0071): ужесточение sshd и fail2ban без риска потерять доступ.
# Запуск на сервере от root, вручную по RUNBOOK-audit-2026-11-23.md. Режимы:
#   apply     — проверить ключи root, поставить drop-in, sshd -t и sshd -T, взвести автооткат
#               через REVERT_MIN минут (по умолчанию 10) и только потом reload ssh
#   confirm   — из НОВОЙ ssh-сессии: снять автооткат (вход по ключу работает)
#   revert    — убрать drop-in (вернуть прежний, если был), sshd -t, reload ssh
#   fail2ban  — установить fail2ban, jail sshd, проверка fail2ban-client -t, включить
#   status    — действующие значения sshd и состояние jail
# Уже открытые ssh-сессии reload sshd не разрывает.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
SELF="$HERE/$(basename "$0")"
SRC_SSHD="$HERE/hardening/sshd-goanime.conf"
SRC_JAIL="$HERE/hardening/fail2ban-goanime-sshd.local"
DROPIN=${DROPIN:-/etc/ssh/sshd_config.d/01-goanime-hardening.conf}
BACKUP=${BACKUP:-/root/sshd-goanime-hardening.conf.before}
JAIL=${JAIL:-/etc/fail2ban/jail.d/goanime-sshd.local}
REVERT_UNIT=goanime-ssh-revert
REVERT_MIN=${REVERT_MIN:-10}

[ "$(id -u)" = 0 ] || { echo "нужен root" >&2; exit 1; }

sshd_bin() { command -v sshd 2>/dev/null || echo /usr/sbin/sshd; }
reload_ssh() { # Ubuntu: ssh.service (не socket-активация на srv177); проверяем, какой активен
  if systemctl is-active --quiet ssh.service; then systemctl reload ssh.service
  elif systemctl is-active --quiet sshd.service; then systemctl reload sshd.service
  else echo "ssh.service не активен (socket-активация?) — новые соединения прочитают конфиг сами" >&2; fi
}
effective() { "$(sshd_bin)" -T -C user=root,host=localhost,addr=127.0.0.1 2>/dev/null; }

check_effective() {
  local t bad=0 kv
  t=$(effective) || { echo "sshd -T не выполнился" >&2; return 1; }
  # permitrootlogin: OpenSSH до 10.x печатает without-password, новее (Ubuntu 26.04) — prohibit-password.
  for kv in "pubkeyauthentication yes" "passwordauthentication no" "kbdinteractiveauthentication no" \
            "permitrootlogin (without|prohibit)-password" "maxauthtries 3" "x11forwarding no" "permitemptypasswords no"; do
    if ! grep -qxE "$kv" <<<"$t"; then
      echo "действующее значение не совпало: ожидалось «$kv», есть «$(grep -m1 "^${kv%% *} " <<<"$t" || echo нет)»" >&2; bad=1
    fi
  done
  return "$bad"
}

revert() {
  if [ -f "$BACKUP" ]; then cp -a "$BACKUP" "$DROPIN"; else rm -f "$DROPIN"; fi
  "$(sshd_bin)" -t && reload_ssh
  echo "откат sshd выполнен ($(date '+%F %T %Z'))"
}

case "${1-}" in
apply)
  # Защита от блокировки: у root должны быть ключи (вход по паролю уже выключен).
  if ! grep -qsE '^(ssh-|ecdsa-|sk-)' /root/.ssh/authorized_keys; then
    echo "у root нет ключей в /root/.ssh/authorized_keys — стоп" >&2; exit 1
  fi
  "$(sshd_bin)" -t || { echo "текущий конфиг sshd уже невалиден — стоп" >&2; exit 1; }
  if [ -f "$DROPIN" ] && [ ! -f "$BACKUP" ]; then cp -a "$DROPIN" "$BACKUP"; fi
  install -m 644 "$SRC_SSHD" "$DROPIN"
  if ! "$(sshd_bin)" -t; then echo "sshd -t: ошибка — drop-in убран" >&2; revert; exit 1; fi
  if ! check_effective; then echo "drop-in не дал нужных значений — откат" >&2; revert; exit 1; fi
  # Автооткат ДО reload: если новая сессия не войдёт, через REVERT_MIN минут всё вернётся само.
  systemctl stop "$REVERT_UNIT.timer" 2>/dev/null || true
  systemd-run --quiet --unit="$REVERT_UNIT" --on-active="${REVERT_MIN}min" --timer-property=AccuracySec=10s \
    /bin/bash "$SELF" revert
  reload_ssh
  echo "sshd перечитал конфиг. Автооткат через $REVERT_MIN мин (systemctl list-timers $REVERT_UNIT.timer)."
  echo "СЕЙЧАС, не закрывая эту сессию: новая сессия «ssh -o IdentitiesOnly=yes -i <ключ> root@<сервер>»"
  echo "и в ней: bash $SELF confirm"
  ;;
confirm)
  systemctl stop "$REVERT_UNIT.timer" 2>/dev/null || true
  if systemctl list-timers --all --no-legend | grep -q "$REVERT_UNIT"; then echo "таймер автооткат ещё есть — проверьте" >&2; exit 1; fi
  check_effective
  echo "автооткат снят; sshd: вход только по ключу, MaxAuthTries 3, X11Forwarding no"
  ;;
revert)
  revert
  ;;
fail2ban)
  export DEBIAN_FRONTEND=noninteractive
  command -v fail2ban-client >/dev/null 2>&1 || apt-get install -y -qq fail2ban python3-systemd
  install -D -m 644 "$SRC_JAIL" "$JAIL"
  if ! fail2ban-client -t >/dev/null; then echo "fail2ban-client -t: ошибка — jail убран" >&2; rm -f "$JAIL"; exit 1; fi
  systemctl enable fail2ban >/dev/null 2>&1
  systemctl restart fail2ban
  sleep 3
  fail2ban-client status sshd
  ;;
status)
  effective | grep -E '^(pubkeyauthentication|passwordauthentication|kbdinteractiveauthentication|permitrootlogin|maxauthtries|x11forwarding) '
  if command -v fail2ban-client >/dev/null 2>&1; then fail2ban-client status sshd || true; fi
  ;;
*)
  sed -n '2,10p' "$0" >&2; exit 2
  ;;
esac
