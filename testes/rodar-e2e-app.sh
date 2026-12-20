#!/usr/bin/env bash
# Roda o teste ponta a ponta do programa no Linux (abre uma janela por alguns segundos).
set -uo pipefail
cd "$(dirname "$0")"
DIST=../dist
FAKE="--use-fake-ui-for-media-stream --use-fake-device-for-media-stream --auto-select-desktop-capture-source=Entire"
# Ana: janela Qt real, com depuração remota e mídia falsa
QTWEBENGINE_REMOTE_DEBUGGING=9444 QTWEBENGINE_CHROMIUM_FLAGS="$FAKE" $DIST/go-nate -porta-lan 8799 -salas /tmp/gt-salas-app-ana.json >/tmp/gt-ana.log 2>&1 &
ANA=$!
# Beto: outra instância sem janela; a interface dele roda num Brave headless
$DIST/go-nate -sem-janela -porta-lan 8798 -salas /tmp/gt-salas-app-beto.json >/tmp/gt-beto.log 2>&1 &
BETO=$!
for i in $(seq 40); do URL=$(grep -m1 -o 'http://127.0.0.1:[0-9]*/?t=[0-9a-f]*' /tmp/gt-beto.log) && break; sleep 0.25; done
PERFIL=$(mktemp -d /tmp/gt-e2e-XXXX)
flatpak run com.brave.Browser --headless=new --remote-debugging-port=9333 --user-data-dir="$PERFIL" \
  $FAKE --no-first-run about:blank >/tmp/gt-e2e-brave.log 2>&1 &
for i in $(seq 40); do curl -s 127.0.0.1:9333/json/version >/dev/null && break; sleep 0.5; done
node e2e-app.mjs 9444 9333 "$URL"; R=$?
kill $ANA $BETO 2>/dev/null
pkill -f "user-data-dir=$PERFIL" 2>/dev/null
exit $R
