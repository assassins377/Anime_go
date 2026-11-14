#!/usr/bin/env bash
# shellcheck disable=SC2046,SC1087,SC2164 # списки файлов намеренно разбиваются на слова; [ в регэкспах — не массив
# make check-rules: автоматические запреты из CLAUDE.md / docs/spec/rules.md.
# Исключение для строки: комментарий `check-rules:allow <причина>` (оформляется письменно, см. rules.md).
set -uo pipefail
cd "$(dirname "$0")/.."
fail=0
files() { { git ls-files "$@"; git ls-files --others --exclude-standard "$@"; } | sort -u | grep -v '^preview/' | grep -v '^reference/' | grep -v '^docs/'; }
GO_FILES=$(files '*.go' | grep -v '_templ\.go$')
TPL_FILES=$(files '*.templ' '*_templ.go')
ALL_CODE="$GO_FILES $TPL_FILES"

check() { # $1 имя правила, $2 regex, остальное файлы
  local name=$1 re=$2; shift 2
  [ $# -eq 0 ] && return
  local hits
  hits=$(grep -nPH -- "$re" "$@" 2>/dev/null | grep -v 'check-rules:allow' || true)
  if [ -n "$hits" ]; then echo "✗ $name"; echo "$hits" | sed 's/^/    /'; fail=1; else echo "✓ $name"; fi
}

# R1. Небезопасный HTML в шаблонах и коде.
check "R1 templ.Raw / template.HTML|JS|URL|CSS|HTMLAttr запрещены" \
  '\btempl\.Raw\b|\btemplate\.(HTML|JS|JSStr|URL|CSS|HTMLAttr|Srcset)\s*\(' $ALL_CODE
# R2. SQL через fmt.Sprintf / Fprintf.
SQLKW='(?i)\b(select\s|insert\s+into|update\s+\w+\s+set|delete\s+from|\swhere\s|order\s+by|limit\s+%|values\s*\()'
check "R2 SQL через fmt.Sprintf запрещён (только sqlc / параметры \$1)" \
  "fmt\.(Sprintf|Fprintf|Sprint)\s*\(.*\"[^\"]*$SQLKW" $GO_FILES
# R2b. То же, если строка с SQL начинается на следующих строках после fmt.Sprintf( (многострочный вызов).
R2B=$(for f in $GO_FILES; do perl -0777 -ne '
  while (/fmt\.(?:Sprintf|Fprintf|Sprint)\s*\((?:\s*\w+\s*,)?\s*\n\s*["`][^"`]*(?i:\b(?:select\s|insert\s+into|update\s+\w+\s+set|delete\s+from|\swhere\s|order\s+by|values\s*\())/g) {
    my $pre = substr($_, 0, $-[0]); my $ln = ($pre =~ tr/\n//) + 1;
    my ($line) = (split /\n/, $_)[$ln-1];
    print "$ARGV:$ln: $line\n" unless $line =~ /check-rules:allow/;
  }' "$f"; done)
if [ -n "$R2B" ]; then echo "✗ R2b многострочный fmt.Sprintf с SQL"; echo "$R2B" | sed 's/^/    /'; fail=1; else echo "✓ R2b многострочный fmt.Sprintf с SQL"; fi
# R3. SQL строковой конкатенацией.
check "R3 SQL конкатенацией строк запрещён" \
  "\"[^\"]*$SQLKW[^\"]*\"\s*\+|\+\s*\"[^\"]*$SQLKW|\`[^\`]*$SQLKW[^\`]*\`\s*\+" $GO_FILES
# R4. Внешние скрипты/стили с CDN в шаблонах (CSP 'self').
check "R4 внешние <script src>/<link href> на http(s) запрещены" \
  '<(script|link)[^>]+(src|href)=\\?"(https?:)?//' $(files '*.templ' '*.go')
# R5. Секреты не в репозитории.
SECRETS=$(git ls-files '.env' '.env.*' '*/.env' '*/.env.*' '*.pem' '*.key' '*.p12' '*.pfx' 'id_rsa*' 'id_ed25519*' | grep -vE '(^|/)\.env\.example$' || true)
if [ -n "$SECRETS" ]; then echo "$SECRETS" | sed 's/^/    /'
  echo "✗ R5 в git попали .env или ключи"; fail=1; else echo "✓ R5 нет .env и ключей в git"; fi
# R8. Макет и шаблоны не ссылаются на растровые изображения (сторонние постеры); только собственные SVG-заглушки.
# Исключение: иконки PWA в /static/icons/ (свои PNG из текущего логотипа, ADR 0048).
PREVIEW=$({ git ls-files 'preview/*.html' 'preview/*.js' 'preview/*.css'; git ls-files --others --exclude-standard 'preview/*.html' 'preview/*.js' 'preview/*.css'; } | sort -u)
check "R8 нет ссылок на растровые постеры в preview/ и шаблонах (web/static/placeholders)" \
  '["'"'"'(](?!/static/icons/)[^"'"'"'()]*\.(jpe?g|webp|png|avif)["'"'"')]' $PREVIEW $(files '*.templ')
# R9. Без inline-скриптов и стилей в шаблонах (CSP script-src/style-src 'self' без 'unsafe-inline').
check "R9 нет inline <script>/<style>, style=, on*=, javascript: в шаблонах" \
  '<script(?![^>]*\bsrc=)[^>]*>|<style\b|\sstyle=|\son[a-z]+=|javascript:' $(files '*.templ')
# R14. Никаких текстов-обещаний о незавершённых функциях в интерфейсе (CLAUDE.md, правило 4):
# «появится», «на следующих этапах», «в разработке», «скоро будет/появится», «coming soon». Закрытая функция просто не видна.
check "R14 нет текстов-обещаний о будущих функциях в шаблонах" \
  '(?i)появ(ится|ятся)|следующ(их|ем) этап|в разработке|скоро (будет|появ|откро|запуст)|будет доступ|coming soon' $(files '*.templ')
# R10. shellcheck для всех shell-скриптов репозитория (в CI обязателен).
SH=$(git ls-files '*.sh')
if command -v shellcheck >/dev/null 2>&1; then
  # shellcheck disable=SC2086
  if shellcheck -S warning -x $SH; then echo "✓ R10 shellcheck"; else echo "✗ R10 shellcheck"; fail=1; fi
elif [ -n "${CI:-}" ]; then echo "✗ R10 shellcheck не установлен"; fail=1
else echo "⚠ R10 shellcheck не установлен — пропуск (apt install shellcheck)"; fi
# R11. Каждый launch gate в docs/legal имеет строку статуса ОТКРЫТ или ЗАКРЫТ (сам gate может быть открыт).
r11=0
for f in docs/legal/*-launch-gate.md; do
  [ -e "$f" ] || continue
  grep -qE '^- \*\*Статус gate:\*\* (ОТКРЫТ|ЗАКРЫТ)$' "$f" || { echo "  $f: нет строки статуса"; r11=1; }
done
if [ $r11 -eq 0 ]; then echo "✓ R11 статус launch gates"; else echo "✗ R11 статус launch gates"; fail=1; fi
# R12. Caddy не раздаёт файлы с диска (file_server/root): закрытый контент (постеры) — только через приложение и ageGate (ADR 0001).
if grep -nE '^[[:space:]]*(file_server|root[[:space:]])' deploy/server/Caddyfile; then echo "✗ R12 file_server/root в Caddyfile"; fail=1; else echo "✓ R12 Caddy не раздаёт файлы в обход ageGate"; fi
# R13. Runbook'и не описывают приложение под суперпользователем / через DATABASE_URL как текущее состояние (ADR 0003).
r13=$(grep -nE '(^|[^_A-Z])DATABASE_URL|(приложение|сервис)[^.]*(ходит|работает|использует|подключается)[^.]*суперпользовател' docs/runbooks/*.md || true)
if [ -n "$r13" ]; then echo "$r13"; echo "✗ R13 runbook: приложение под суперпользователем/DATABASE_URL"; fail=1; else echo "✓ R13 runbook: приложение только под goanime_app"; fi
# R6/R7. sqlc: сгенерированный код синхронен с SQL, sqlc vet.
if [ -f sqlc.yaml ]; then
  # internal/db/migtest — ручные тесты, не вывод sqlc: их правки не считаются устаревшим кодом.
  if scripts/sqlc.sh generate && git diff --quiet -- internal/db ':!internal/db/migtest' \
     && [ -z "$(git ls-files --others --exclude-standard -- internal/db ':!internal/db/migtest')" ]; then
    echo "✓ R6 sqlc generate без диффа"
  else echo "✗ R6 sqlc-код устарел или не закоммичен: make sqlc и закоммитьте internal/db"; fail=1; fi
  scripts/sqlc.sh vet && echo "✓ R7 sqlc vet" || { echo "✗ R7 sqlc vet"; fail=1; }
else
  echo "- R6/R7 sqlc: пропущено, нет sqlc.yaml"
fi
[ $fail -eq 0 ] && echo "check-rules: OK" || echo "check-rules: НАРУШЕНИЯ"
exit $fail
