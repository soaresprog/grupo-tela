#!/usr/bin/env bash
# Novidades da 3.1 (tela cheia, ocultar telas, configurações, aviso de versão
# nova) com duas instâncias sem janela e um Brave invisível. Nada vai para a
# internet: sala na rede local e um latest.json de teste servido localmente.
# Uso: testes/rodar-e2e-novidades.sh [binário] [pasta-prints]
set -uo pipefail
cd "$(dirname "$0")"
BIN=${1:-../dist/go-nate}; PRINTS=${2:-}
T=$(mktemp -d /tmp/gn-novidades-XXXX)
mkdir -p $T/srv
echo '{"versao":"9.9.9","notas":"Versão de teste do aviso.","arquivos":{"linux-amd64":{"nome":"go-nate","url":"http://127.0.0.1:8897/go-nate","sha256":"'$(printf '0%.0s' {1..64})'"}}}' >$T/srv/latest.json
python3 -I -m http.server 8897 --bind 127.0.0.1 --directory $T/srv >/dev/null 2>&1 & HTTP=$!
for i in $(seq 40); do curl -s 127.0.0.1:8897/latest.json >/dev/null && break; sleep 0.25; done
iniciar() { # $1 nome, $2 porta-ui, $3 porta-lan
  mkdir -p $T/$1
  XDG_CONFIG_HOME=$T/$1/cfg XDG_CACHE_HOME=$T/$1/cache GN_ATUALIZACAO_URL=http://127.0.0.1:8897/latest.json \
    $BIN -sem-janela -porta-ui $2 -porta-lan $3 >$T/$1.log 2>&1 &
  echo $! >$T/$1.pid
  for i in $(seq 40); do grep -q -m1 'http://127.0.0.1' $T/$1.log && break; sleep 0.25; done
}
url() { grep -m1 -o 'http://127.0.0.1:[0-9]*/?t=[0-9a-f]*' $T/$1.log; }
iniciar ana 47911 8796
iniciar beto 47912 8795
flatpak run com.brave.Browser --headless=new --remote-debugging-port=9337 --user-data-dir="$T/perfil" --no-first-run \
  --use-fake-ui-for-media-stream --use-fake-device-for-media-stream --auto-select-desktop-capture-source=Entire \
  --autoplay-policy=no-user-gesture-required about:blank >$T/brave.log 2>&1 &
for i in $(seq 40); do curl -s 127.0.0.1:9337/json/version >/dev/null && break; sleep 0.5; done
timeout 240 node e2e-novidades.mjs 9337 "$(url ana)" "$(url beto)" "$PRINTS"; R=$?
kill "$(cat $T/ana.pid)" "$(cat $T/beto.pid)" $HTTP 2>/dev/null
pkill -f "user-data-dir=$T/perfil" 2>/dev/null
sleep 1; rm -rf "$T"
exit $R
