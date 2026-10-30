#!/usr/bin/env bash
# Проверка готовности к L3/публичному запуску: падает, пока открыт любой launch gate.
# Не входит в обычный CI (gate открыт намеренно); запускать перед релизом L3.
set -euo pipefail
cd "$(dirname "$0")/.."
fail=0
for f in docs/legal/*-launch-gate.md; do
  status=$(grep -m1 -E '^- \*\*Статус gate:\*\*' "$f" | sed -E 's/.*\*\* *//')
  if [ "$status" = "ЗАКРЫТ" ]; then echo "✓ $f: ЗАКРЫТ"
  else echo "✗ $f: ${status:-статус не найден} — блокирует L3"; fail=1; fi
done
[ $fail -eq 0 ] && echo "launch-readiness: OK" || echo "launch-readiness: НЕ ГОТОВО"
exit $fail
