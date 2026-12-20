#!/usr/bin/env bash
# Gera o Go Nate em dist/:
#   dist/GoNate.exe        -> Windows (um arquivo só, portátil; manda para os amigos)
#   dist/go-nate           -> Linux (núcleo)
#   dist/go-nate-janela    -> Linux (janela Qt WebEngine; compilada num container Fedora)
# Uso: ./build.sh            (tudo)
#      ./build.sh windows    (só o .exe)
set -euo pipefail
cd "$(dirname "$0")"
export PATH="/home/linuxbrew/.linuxbrew/bin:$HOME/go/bin:$PATH" CGO_ENABLED=0
ALVO="${1:-tudo}"
mkdir -p dist

if [[ $ALVO == tudo || $ALVO == windows ]]; then
  command -v go-winres >/dev/null || go install github.com/tc-hib/go-winres@latest
  # ícone + manifesto + versão do .exe (tirada da constante Versao em atualizacao.go)
  VERSAO=$(sed -n 's/^const Versao = "\([^"]*\)".*/\1/p' atualizacao.go); V4="${VERSAO%%-*}.0"
  sed -E -e "s/(\"(version|file_version|product_version)\": )\"[0-9.]+\"/\1\"$V4\"/g" \
         -e "s/(\"(ProductVersion|FileVersion)\": )\"[^\"]*\"/\1\"$VERSAO\"/g" winres/winres.json > winres/.winres-versao.json
  (cd winres && go-winres make --in .winres-versao.json --out ../rsrc --arch amd64)
  rm -f winres/.winres-versao.json
  GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H=windowsgui" -o dist/GoNate.exe .
fi

if [[ $ALVO == tudo || $ALVO == linux ]]; then
  GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o dist/go-nate .
  # A janela Qt usa as bibliotecas Qt do próprio sistema; os cabeçalhos (-devel)
  # não existem no Bazzite, então compila num container Fedora da mesma versão.
  IMG=registry.fedoraproject.org/fedora-toolbox:$(rpm -E %fedora)
  if ! podman container exists gt-build; then
    podman run -d --name gt-build -v "$PWD/janela-linux:/src:Z" "$IMG" sleep infinity
    podman exec gt-build dnf install -y -q gcc-c++ qt6-qtwebengine-devel qt6-qtbase-devel pkgconf-pkg-config
  fi
  podman start gt-build >/dev/null
  podman exec -w /src gt-build bash -c \
    'g++ -O2 -std=c++17 -fPIC janela.cpp -o go-nate-janela $(pkg-config --cflags --libs Qt6WebEngineWidgets Qt6Widgets) -Wl,--as-needed -s'
  podman stop -t 1 gt-build >/dev/null
  install -m755 janela-linux/go-nate-janela dist/go-nate-janela.novo && mv -f dist/go-nate-janela.novo dist/go-nate-janela
fi
ls -lh dist/
