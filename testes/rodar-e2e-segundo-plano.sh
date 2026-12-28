#!/usr/bin/env bash
# Uso: testes/rodar-e2e-segundo-plano.sh [binário] [pasta-prints]
# Roda num D-Bus separado: não aparece ícone nem aviso na sessão de quem testa.
set -uo pipefail
AQUI=$(cd "$(dirname "$0")" && pwd); BIN=$(readlink -f "${1:-$AQUI/../dist/go-nate}"); PRINTS=${2:+$(realpath -m "$2")}
cd "$AQUI"
T=$(mktemp -d /var/tmp/gn-plano-XXXX); [[ -n $PRINTS ]] && mkdir -p "$PRINTS"
timeout 100 dbus-run-session -- node e2e-segundo-plano.mjs "$BIN" "$T" "$PRINTS"; R=$?
[[ $R == 0 ]] && rm -rf "$T" || { echo "registros em $T"; tail -n 8 "$T"/*/log; }
exit $R
