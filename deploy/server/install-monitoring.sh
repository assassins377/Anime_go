#!/usr/bin/env bash
# Ставит Prometheus, Alertmanager и node_exporter на srv177 (только 127.0.0.1, хранение 7 дней).
# Не печатает секреты. Канонический пароль SMTP — /root/goanime-smtp.password (0600).
# Копия для процесса Alertmanager (user prometheus): /etc/prometheus/smtp.password (0640 root:prometheus).
# Запускать от root из корня релиза (/opt/anime_go) или из checkout: bash deploy/server/install-monitoring.sh
set -euo pipefail
cd "$(dirname "$0")/../.."
[ "$(id -u)" -eq 0 ] || { echo "нужен root" >&2; exit 1; }
[ -f /root/goanime-smtp.password ] || { echo "нет /root/goanime-smtp.password (0600) — сначала перенести пароль SMTP" >&2; exit 1; }
chmod 600 /root/goanime-smtp.password
install -d -m 755 /etc/prometheus
install -m 640 -o root -g prometheus /root/goanime-smtp.password /etc/prometheus/smtp.password
# Пакеты. После apt сразу глушим службы, пока не повесили loopback-override (пакеты по умолчанию слушают 0.0.0.0).
export DEBIAN_FRONTEND=noninteractive
apt-get install -y -qq prometheus prometheus-alertmanager prometheus-node-exporter
systemctl stop prometheus prometheus-alertmanager prometheus-node-exporter 2>/dev/null || true
install -d -m 755 /etc/systemd/system/prometheus.service.d
install -d -m 755 /etc/systemd/system/prometheus-alertmanager.service.d
install -d -m 755 /etc/systemd/system/prometheus-node-exporter.service.d
install -d -m 755 /etc/prometheus/rules
install -d -m 755 /var/lib/node_exporter/textfile
install -m 644 deploy/monitoring/systemd/prometheus.service.d/override.conf /etc/systemd/system/prometheus.service.d/override.conf
install -m 644 deploy/monitoring/systemd/prometheus-alertmanager.service.d/override.conf /etc/systemd/system/prometheus-alertmanager.service.d/override.conf
install -m 644 deploy/monitoring/systemd/prometheus-node-exporter.service.d/override.conf /etc/systemd/system/prometheus-node-exporter.service.d/override.conf
install -m 644 deploy/monitoring/prometheus.yml /etc/prometheus/prometheus.yml
install -m 640 deploy/monitoring/alertmanager.yml /etc/prometheus/alertmanager.yml
chown root:prometheus /etc/prometheus/alertmanager.yml
if command -v promtool >/dev/null && [ -f deploy/monitoring/alerts.yml ]; then
  promtool check rules deploy/monitoring/alerts.yml
  install -m 644 deploy/monitoring/alerts.yml /etc/prometheus/rules/goanime.yml
fi
if command -v amtool >/dev/null; then
  amtool check-config /etc/prometheus/alertmanager.yml
fi
# Копия текущего backup.prom в textfile, если есть (0644, без секретов).
if [ -f /var/lib/goanime/backup.prom ]; then
  cp -f /var/lib/goanime/backup.prom /var/lib/node_exporter/textfile/goanime_backup.prom
  chmod 644 /var/lib/node_exporter/textfile/goanime_backup.prom
fi
systemctl daemon-reload
systemctl enable --now prometheus-node-exporter prometheus-alertmanager prometheus
# Проверка, что слушаем только loopback.
sleep 1
ss -lntup | awk '/:9090|:9093|:9100|:9101/ {print}'
echo "мониторинг установлен: Prometheus 127.0.0.1:9090, Alertmanager 127.0.0.1:9093, node_exporter 127.0.0.1:9100"
