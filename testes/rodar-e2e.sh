#!/usr/bin/env bash
# Teste ponta a ponta no Linux, sem abrir janela: duas instâncias (Ana e Beto),
# interface num Brave invisível com tela falsa, sala na rede local (porta 8799).
# Toca dois "apps" de teste pelo PipeWire (um tom e um silêncio) que NÃO saem
# nas caixas de som (--target 0). Precisa de: dist/go-nate, npm i em testes/.
set -uo pipefail
cd "$(dirname "$0")"
DIST=../dist; T=/tmp/gt-teste; mkdir -p $T; rm -f $T/salas-e2e.json $T/codigo.txt
python3 -I -c "
import math,struct,sys
amostras=bytearray()
for i in range(48000*2):
    v=int(16000*math.sin(2*math.pi*440*i/48000)); amostras+=struct.pack('<hh',v,v)
open('$T/tom.raw','wb').write(bytes(amostras)*60)
open('$T/silencio.raw','wb').write(bytes(48000*4*120))"
pw-play --raw --rate 48000 --channels 2 --format s16 --target 0 -P '{ application.name = "TesteTomGT" node.name = "TesteTomGT" }' $T/tom.raw & TOM=$!
pw-play --raw --rate 48000 --channels 2 --format s16 --target 0 -P '{ application.name = "TesteSilencioGT" node.name = "TesteSilencioGT" }' $T/silencio.raw & SIL=$!

iniciar() { # $1 = nome, demais = opções
  local n=$1; shift
  $DIST/go-nate -sem-janela "$@" >$T/$n.log 2>&1 &
  echo $! >$T/$n.pid
  for i in $(seq 40); do grep -q -m1 'http://127.0.0.1' $T/$n.log && break; sleep 0.25; done
}
url() { grep -m1 -o 'http://127.0.0.1:[0-9]*/?t=[0-9a-f]*' $T/$1.log; }
iniciar ana -porta-lan 8799 -salas $T/salas-e2e.json
iniciar beto -porta-lan 8798 -salas $T/salas-beto.json
PERFIL=$(mktemp -d /tmp/gt-e2e-XXXX)
flatpak run com.brave.Browser --headless=new --remote-debugging-port=9336 --user-data-dir="$PERFIL" --no-first-run \
  --use-fake-ui-for-media-stream --use-fake-device-for-media-stream --auto-select-desktop-capture-source=Entire \
  --autoplay-policy=no-user-gesture-required about:blank >$T/brave-e2e.log 2>&1 &
for i in $(seq 40); do curl -s 127.0.0.1:9336/json/version >/dev/null && break; sleep 0.5; done

timeout 240 node e2e.mjs fase1 9336 "$(url ana)" "$(url beto)"; R1=$?
echo "--- reiniciando o programa da Ana (mesmo arquivo de salas) ---"
kill "$(cat $T/ana.pid)"; sleep 1
iniciar ana -porta-lan 8799 -salas $T/salas-e2e.json
grep -h 'sala(s) fixa' $T/ana.log
timeout 120 node e2e.mjs fase2 9336 "$(url ana)" "$(url beto)"; R2=$?

kill "$(cat $T/ana.pid)" "$(cat $T/beto.pid)" $TOM $SIL 2>/dev/null
pkill -f "user-data-dir=$PERFIL" 2>/dev/null
rm -rf "$PERFIL" $T/tom.raw $T/silencio.raw
[[ $R1 == 0 && $R2 == 0 ]]
