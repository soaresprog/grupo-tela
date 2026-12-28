# Go Nate

Programa para compartilhar a tela com os amigos (Linux ↔ Windows), no lugar do Go Live.
Quem hospeda cria salas e manda o código. Quem recebe o código abre o programa, cola e entra.
**O vídeo e o som vão direto de um PC para o outro** (WebRTC P2P). O programa de quem hospeda
só troca as mensagens de conexão e o chat.

- **Windows**: `dist/GoNate.exe`, um arquivo só, portátil (janela com o WebView2 do Edge).
- **Linux**: `dist/go-nate` (núcleo) + `dist/go-nate-janela` (janela Qt WebEngine, a do KDE).
  Comando `go-nate` (link em `~/.local/bin/go-nate` → `dist/go-nate`) e atalho “Go Nate” no menu
  (`~/.local/share/applications/go-nate.desktop`). Ele abre a **janela nativa Qt**; o Brave em modo
  aplicativo só entra se o `go-nate-janela` não existir (plano B).
- Sem conta, sem domínio, sem servidor na nuvem.
- **Atualiza sozinho** pelo GitHub Releases: os amigos instalam uma vez e o programa avisa quando
  sai versão nova (veja “Atualização automática”).

## Novidades da versão 3.1

| | O que faz |
|---|---|
| **Tela cheia consertada** | Botão ⤢ na tela, clique duplo, **F11** (janela toda) e **Esc** para sair. A janela nativa acompanha a página nos dois sistemas: no Linux a janela Qt entra/sai e volta como estava (maximizada ou não), e se você sair pela tecla do KDE a página sai junto; no Windows a janela do WebView2 cobre o monitor inteiro sem bordas e volta para a posição de antes. Dá para trocar de uma tela para outra direto, os avisos aparecem dentro da tela cheia e o botão vira “Sair da tela cheia”. |
| **Método de captura** | Botão de engrenagem (**Configurações**) → **Captura de tela**: Automático ou um método da plataforma (Linux: portal do sistema/PipeWire ou X11 direto; Windows: Windows Graphics Capture ou Clássico DXGI/GDI). Fica salvo neste PC em `config.json` e vale ao reabrir (há o botão **Reabrir agora**). |
| **Ocultar telas** | Na tela recebida, botão 👁 **Ocultar esta tela** (só no seu PC: some da grade e fica muda). Na lista **Na sala**, o olho ao lado da pessoa oculta **todas** as telas dela. As ocultas ficam na faixa **Ocultas para você**, com **Mostrar**. Na sua própria tela (“Você está enviando”), o olho **oculta da sala sem parar o envio**: a imagem deixa de ir e os amigos veem “Fulano ocultou esta tela”; o som continua (tire pelo seletor de som, se quiser). |
| **Atualização automática** | Ao abrir, o programa confere a última release no GitHub. Se houver versão nova, aparece o aviso com **Atualizar agora**: baixa, confere o SHA256 e troca o programa sozinho, reabrindo em seguida. |
| **Perfil não se perde mais** | A interface agora usa sempre a mesma porta local (127.0.0.1:47890; se estiver ocupada, outra qualquer). Antes a porta era sorteada a cada abertura e o navegador embutido tratava como outro “site”, perdendo nome, cor, foto e escolhas. |

## Novidades da versão 3

| | O que faz |
|---|---|
| **Visual novo** | Feito com o catálogo **VIU**: estilo “Raycast” (escuro, cartões com borda fina e a sombra de “tecla”, botões neutros e o coral só na marca e no “ao vivo”), fontes Inter + Geist Mono (OFL) e ícones Lucide (ISC). As fontes e os ícones ficam dentro do programa: nada é baixado da internet ao abrir. |
| **Som só do app escolhido** | Cada tela leva o som de **um programa só** (Spotify, navegador, jogo…), não o do PC inteiro. Veja “Som” abaixo. |
| **Música na sala** | Botão **Tocar música**: escolha o app que está tocando (Spotify, YouTube no navegador…) e o som dele vai ao vivo para a sala, em estéreo. Nada é baixado nem gravado: é o som que você já está ouvindo. |
| **Chat** | Botão de balão no topo da sala. Quem entra depois vê as últimas 200 mensagens. Fica só na memória do programa de quem hospeda: some quando ele fecha. |
| **Silenciar cada tela** | Em cada tela recebida: botão de som (silenciar/ativar) e volume. Só muda no seu PC. |
| **Várias telas por pessoa** | Dá para enviar até 4 coisas ao mesmo tempo (telas, janelas, músicas). Cada uma aparece separada para os amigos e tem o próprio botão de parar, qualidade e som em “Você está enviando”. |
| **Salas fixas** | Sala com código que não muda, que continua existindo vazia e sobrevive a reiniciar o PC (fica em `salas.json`). Fechar a janela não fecha a sala: o programa fica ligado com um ícone perto do relógio. |
| **Perfil sem conta** | Nome, cor e foto. O aparelho gera um identificador próprio e guarda tudo localmente. |

## Como usar

1. Abra o Go Nate. Na tela inicial, preencha **Seu perfil** (nome, cor e, se quiser, foto).
2. **Para hospedar**: clique em **Sala rápida** (ou crie uma **Sala fixa** e clique em **Entrar**).
   Copie o código no topo da sala e mande no grupo.
3. **Para entrar**: cole o código em **Entrar na sala de um amigo**.
4. Na sala: **Compartilhar tela** (pode repetir para mandar mais de uma), **Tocar música**, chat no
   botão de balão. Passe o mouse numa tela para ver som, volume, destacar ⤢ e tela cheia (clique duplo também).

No topo da tela inicial aparece se as salas deste PC estão abertas para os amigos
(**Abrir pela internet**, **Só rede local** ou **Parar**). Isso vale para todas as salas deste PC.

### O código da sala

`<endereço>-<SALA>`, por exemplo `alguma-coisa-aleatoria-palavras-K7Q2XM` (internet) ou
`192.168.1.8:8790-K7Q2XM` (rede local).

- A parte `SALA` é a da sala. Numa **sala fixa** ela nunca muda (pode escolher, ex.: `POE2`).
- A parte do endereço depende de como você abriu as salas:
  - **Rede local**: fixa (IP do PC + porta 8790). O código inteiro não muda.
  - **Internet**: `gn-<identidade do PC>-<SALA>`. **Não muda nunca**, nem reabrindo o programa. A identidade fica em
    `~/.config/go-nate/chave-salas.json` (perdeu o arquivo, mudam os códigos). O PC de quem hospeda precisa estar
    ligado, com o Go Nate aberto (pode ser só o ícone); ao abrir, as salas permanentes voltam a ficar acessíveis sozinhas (a menos que você tenha clicado em **Parar**).
    Todos precisam da versão 3.3 ou mais nova.

### Tema de Natal

Ligado por padrão; volta ao clássico em **Configurações → Aparência**. Fica em `web/natal.css`, `web/natal.js` e
`web/natal/`. A neve só cai na tela inicial e com a janela em foco, para não pesar durante o jogo. A árvore é do
Tabler Icons (MIT), pelo catálogo VIU.

### Quem pode entrar

- **Sala permanente**: na primeira vez, quem hospeda vê "Fulano quer entrar" e escolhe **Aceitar**, **Recusar** ou
  **Bloquear**. Depois de aceito, aquele PC entra direto. O nome não prova nada: confirme com a pessoa.
- **Sala temporária**: basta o código, mas dá para remover e bloquear.
- **Remover** e **Bloquear** ficam ao lado de cada pessoa, em **Na sala**, e no botão **Quem pode entrar** da lista de
  salas (lá também se desbloqueia). Removido precisa pedir de novo; bloqueado nem consegue pedir.
- Cada PC prova quem é assinando um desafio com a própria chave (`acesso.go`); copiar nome, foto ou identificador não
  adianta. Quem apagar os dados do programa vira um PC novo: volta a precisar de aprovação na sala permanente.
- **Adm**: quem hospeda pode dar adm (o escudo ao lado do nome, ou em **Quem pode entrar**) a quem já foi aceito numa sala permanente. O adm vê os
  pedidos quando está na sala e só pode **aceitar** ou **recusar**; remover, bloquear e escolher adms continua com quem hospeda.
- As decisões ficam em `salas.json`. O modo `-servidor` não tem janela para aceitar: aceite antes pelo programa.

### Como as pessoas se encontram (MQTT, sem conta)

A sinalização e o chat passam por servidores MQTT públicos e grátis (HiveMQ, Mosquitto e EMQX, o primeiro que responder),
cifrados de ponta a ponta e assinados por quem hospeda (`mqtt.go`). O vídeo e o som continuam indo direto de PC para PC.
Os servidores públicos não têm garantia; se nenhum responder, o Go Nate usa de **reserva** o túnel da Cloudflare (aí sim
precisa do `cloudflared`) e publica o endereço cifrado no `ntfy.sh` (`encontro.go`). Para usar outros servidores:
`GN_MQTT="ssl://meu.servidor:8883"` (vale para quem hospeda e para quem entra; `nenhum` força a reserva).

### Salas fixas sempre disponíveis (modo servidor)

As salas só ficam acessíveis enquanto o programa de quem hospeda está aberto. Para um PC que
fica ligado, use o modo servidor, sem janela:

```bash
go-nate -servidor            # rede local, porta 8790; mostra os códigos das salas fixas no log
go-nate -servidor -tunel     # também pela internet (código gn-…, não muda)
```

As salas fixas ficam em `~/.config/go-nate/salas.json` (Windows: `%AppData%\go-nate\salas.json`).
Crie e apague pela tela inicial do programa (**Nova sala fixa** / lixeira).

## Som (áudio só da janela ou do app escolhido)

O navegador embutido não sabe pegar o som de um programa só, então o próprio Go Nate faz isso
no sistema e entrega o som à página por uma conexão local (só neste PC):

- **Linux**: PipeWire. O programa cria uma entrada de gravação que não está ligada a nada e liga nela
  **só** as saídas do app escolhido (com `pw-record` e `pw-link`). O app continua tocando normal nas caixas de som.
- **Windows**: captura de áudio por processo do Windows (WASAPI “process loopback”), que pega o som
  do programa e dos processos filhos dele.

Na janela **Compartilhar tela**, campo **Som que vai junto**:

| Opção | Windows | Linux |
|---|---|---|
| **Automático** | Se você escolher uma **janela**, vai só o som do programa dela. | não existe (veja o limite) |
| **Só o <app>** | Lista dos apps com som (● = tocando agora). | igual |
| **Sem som** | | |
| **Som do PC inteiro** | Só quando você escolhe a **tela inteira** (é o som do sistema do Windows). | Usa o “Monitor de …” da saída de som. Leva também o som das outras pessoas da sala, se você estiver ouvindo, e elas vão ouvir eco. |

Dá para trocar o som de uma tela no meio, em **Você está enviando**.

**Limites (importante):**

- **Linux**: o seletor de tela do KDE (portal) **não diz de qual programa é a janela escolhida**, nem o
  PipeWire. Então no Linux não existe o “automático”: você escolhe o app numa lista. O som que vai
  é mesmo só o daquele app.
- **Windows**: o “automático” depende de o WebView2 informar o identificador da janela escolhida na faixa
  de vídeo (o Chromium usa `window:<número>`). Se não vier, o programa avisa e você escolhe o app na lista.
  A captura por processo precisa do **Windows 10 versão 2004 ou mais novo** (a Microsoft documenta como
  garantida a partir do build 20348; em alguns Windows 10 antigos a lista pode aparecer e a captura falhar
  com um aviso). **Nada disso foi testado num Windows de verdade ainda.**
- **Tela inteira** não tem “um programa”: escolha o app na lista (ou o som do PC inteiro).
- Apps que tocam som por um serviço separado (ex.: alguns jogos com anti-cheat ou som pelo Wine/Proton)
  aparecem com o nome que o sistema der (no Linux, às vezes `PathOfExileSteam.exe`, `Wine`…).

## Tela cheia

- **Uma tela recebida**: passe o mouse e clique em ⤢ (ou clique duas vezes no vídeo). Clique de novo, ou **Esc**, para sair.
  Clicar em ⤢ de outra tela troca direto.
- **A janela toda**: **F11** (de novo para sair).
- Linux: a janela Qt (`janela-linux/janela.cpp`) atende o pedido de tela cheia da página, guarda se estava maximizada e a
  posição, e volta igual. Se a janela sair da tela cheia por fora (atalho do KDE), a página também sai. O Esc é tratado pela
  própria janela enquanto está em tela cheia.
- Windows: o WebView2 sozinho só deixava o elemento do tamanho da janela (era o “bug”). Agora a página avisa o programa
  (`goNateTelaCheia`, ligado no `janela_windows.go`) e a janela Win32 tira a borda e cobre o monitor onde está; ao sair,
  devolve a borda, a posição e o maximizado. **Não testado num Windows de verdade ainda.**

## Método de captura de tela

Engrenagem (no topo da tela inicial ou da sala) → **Configurações** → **Captura de tela**. Salvo em
`~/.config/go-nate/config.json` (Windows: `%AppData%\go-nate\config.json`). Como o método é escolhido quando o motor web
abre, a troca vale ao reabrir o programa (botão **Reabrir agora**).

| Sistema | Método | Como funciona | Quando usar |
|---|---|---|---|
| Linux | **Automático** | Wayland → portal; sessão X11 → X11 | padrão |
| Linux | **Portal do sistema (PipeWire)** | xdg-desktop-portal + PipeWire: abre o seletor do KDE | padrão no Wayland |
| Linux | **X11 direto (XWayland)** | a janela roda pelo XWayland e o Go Nate mostra a própria lista de telas e janelas X11 | o seletor do KDE não abre, ou a tela chega preta. No Wayland só enxerga janelas X11 (jogos pelo Wine/Proton costumam ser) e as telas inteiras |
| Windows | **Automático** | o WebView2 decide (normalmente Windows Graphics Capture) | padrão |
| Windows | **Windows Graphics Capture** | força a WGC para telas e janelas (`--enable-features=AllowWgcScreenCapturer,AllowWgcWindowCapturer`) | jogos/vídeo; pode desenhar a borda amarela do Windows |
| Windows | **Clássico (DXGI / GDI)** | desliga a WGC (`--disable-features=…`): tela pela duplicação DXGI, janelas pelo GDI | tela preta, travando, seletor falhando. Janelas de jogos podem sair pretas neste modo |

No Windows as flags vão pela variável `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` antes de criar o WebView2. A Microsoft avisa
que flags do navegador podem mudar entre versões do WebView2; se um método parar de fazer diferença, volte para Automático.

## Ocultar telas

- **De um amigo, só para você**: botão 👁 na barra da tela (ou o olho ao lado do nome em **Na sala** para ocultar todas as
  telas da pessoa, inclusive as que ela abrir depois). A tela some da grade, o som dela fica mudo e ela aparece em
  **Ocultas para você** com **Mostrar**. Você continua na sala; ninguém fica sabendo. (O vídeo continua chegando pela rede:
  ocultar não economiza internet.)
- **A sua, para a sala**: em **Você está enviando**, o olho ao lado do “parar”. O envio continua, mas a imagem deixa de ir
  (`replaceTrack(null)`, sem renegociar) e os amigos veem “Fulano ocultou esta tela”. Quem entra enquanto está oculta também
  não vê. Clique de novo para mostrar.

## Atualização automática (GitHub Releases)

Sem servidor próprio, sem conta e sem assinatura de código: tudo pelo GitHub Releases do repositório público
`soaresprog/grupo-tela`.

1. **Checagem**: ao abrir, o programa lê em segundo plano
   `https://github.com/soaresprog/grupo-tela/releases/latest/download/latest.json` e compara a versão de lá com a constante
   `Versao` (em `atualizacao.go`) usando versão semântica (3.10.0 > 3.9.0; 3.1.0-beta < 3.1.0). Sem internet, ou sem
   release publicada, fica quieto (só anota no log). Dá para procurar de novo em **Configurações → Atualizações**.
2. **Aviso**: havendo versão nova, aparece um cartão no canto com as notas e **Atualizar agora** (ou **Depois**, que esconde
   até reabrir).
3. **Atualização**: baixa o binário da plataforma para um arquivo temporário **na mesma pasta do programa**, confere o
   **SHA256** contra o `latest.json` e só então troca:
   - **Linux**: troca `go-nate` (e o `go-nate-janela`, que vai junto como “extra”), guardando os antigos como `.old`; se uma
     troca falhar, volta tudo; depois apaga os `.old` e reabre o programa no mesmo processo (`exec`).
   - **Windows**: renomeia `GoNate.exe` → `GoNate.exe.old` (o Windows deixa renomear o .exe em uso, não apagar), põe o novo
     no lugar, abre o novo e fecha o antigo; o novo espera o antigo terminar e apaga o `.old` ao iniciar. Se a troca falhar,
     o `.old` volta a ser `GoNate.exe`.
   - Hash diferente ou download incompleto: nada é trocado e o aviso mostra o erro com **Tentar de novo**.
   - O programa precisa poder gravar na própria pasta. Se o amigo deixou o .exe em `C:\Program Files`, o aviso pede para
     mover para uma pasta dele (Documentos, Área de trabalho).

Formato do `latest.json` (o script gera sozinho):

```json
{
  "versao": "3.2.0",
  "notas": "O que mudou",
  "data": "2026-12-20T12:00:00Z",
  "arquivos": {
    "windows-amd64": { "nome": "GoNate.exe", "url": "https://github.com/soaresprog/grupo-tela/releases/download/v3.2.0/GoNate.exe", "sha256": "…" },
    "linux-amd64": { "nome": "go-nate", "url": "…/v3.2.0/go-nate", "sha256": "…",
                     "extras": [ { "nome": "go-nate-janela", "url": "…/v3.2.0/go-nate-janela", "sha256": "…" } ] }
  }
}
```

### Como publicar uma versão nova (passo a passo)

1. Faça as mudanças e teste (`go test ./...` e `./build.sh`).
2. Suba o número em `atualizacao.go`: `const Versao = "3.2.0"` (sempre maior que a última publicada).
3. Commit e push: `git commit -am "Go Nate 3.2.0: …"` e `git push` (o script se recusa a publicar se houver mudança sem commit
   ou se o seu commit for diferente do `origin/main`, porque a release é criada a partir da `main` do GitHub).
4. Rode **`scripts/publicar.sh "O que mudou nesta versão"`** (ou `scripts/publicar.sh -f notas.md`; sem notas, usa a lista
   de commits desde a última tag). Ele:
   - confere se o `gh` está logado, se a tag `v3.2.0` ainda não existe e se a versão é maior que a última release;
   - roda `./build.sh` (Linux + Windows) e confere que `dist/go-nate -versao` diz 3.2.0;
   - copia `GoNate.exe`, `go-nate` e `go-nate-janela` para `dist/release-v3.2.0/`, gera o `SHA256SUMS.txt` e o `latest.json`;
   - mostra tudo e **pergunta antes** de publicar; com “s”, roda `gh release create v3.2.0 --latest` anexando os 5 arquivos.
5. Pronto: na próxima vez que os amigos abrirem o Go Nate, aparece o aviso **Atualizar agora**.

Quem ainda está na **3.0.0** (sem atualizador) precisa baixar o `GoNate.exe` da release **uma última vez**; a partir da 3.1
o programa se atualiza sozinho.

Para testar sem publicar: `GN_ATUALIZACAO_URL=http://127.0.0.1:8899/latest.json go-nate` usa outro `latest.json`;
`GN_SEM_ATUALIZACAO=1` desliga a checagem (o modo `-servidor` não checa).

## Perfil e identidade (sem conta)

- Na primeira vez o programa gera um **identificador aleatório do aparelho** (um UUID) e guarda junto
  com nome, cor e foto (reduzida para 128×128, uns 10 KB) no armazenamento do próprio programa.
- Ao entrar numa sala, o perfil vai junto. Se o mesmo aparelho entrar de novo (recarregou, caiu a
  internet), o servidor troca a conexão antiga pela nova em vez de mostrar a pessoa duas vezes.
- **O IP não é usado para identificar ninguém**: ele muda (operadora, 4G, Wi-Fi diferente), várias
  pessoas dividem o mesmo IP (mesma casa, CGNAT da operadora) e, pelo túnel, todo mundo chega com o
  mesmo IP. Por isso o IP sozinho não identifica ninguém de forma confiável.
- Sem senha: o identificador não é uma prova de quem a pessoa é (quem copiar os dados do programa
  vira “ela”). Para um grupo de amigos isso basta; o que protege a sala é o código.

## Build

```bash
./build.sh            # tudo: dist/GoNate.exe, dist/go-nate e dist/go-nate-janela
./build.sh windows    # só o .exe
```

Precisa do Go (brew). A janela Qt do Linux compila num container Fedora (podman), porque o Bazzite
não tem os cabeçalhos do Qt. O `.exe` não é assinado: o Windows SmartScreen avisa (“Mais informações →
Executar assim mesmo”) e o Firewall pergunta se libera a rede. Se o Windows não tiver o
“WebView2 Runtime”, o programa mostra o link oficial da Microsoft.

Opções: `-porta-lan` (8790), `-porta-ui` (0 = tenta 47890, senão qualquer livre), `-salas arquivo.json`, `-servidor`, `-tunel`,
`-stun`, `-turn …`, `-sem-janela` (testes), `-versao`. (`-reiniciado-de` é de uso interno da atualização.)

## Se não conectar (“falhou (rede)” na lista)

A conexão direta usa STUN grátis do Google/Cloudflare e funciona na maioria das redes domésticas.
Em algumas (CGNAT duplo, rede de faculdade/empresa) falha e é preciso um servidor **TURN** que
repasse o vídeo. Os grátis exigem conta. Quando precisar: `-turn turn:servidor:3478 -turn-usuario X -turn-senha Y`
(ou as variáveis `GT_TURN_URL`, `GT_TURN_USUARIO`, `GT_TURN_SENHA`).

## Limites gerais

- Malha P2P: quem compartilha envia uma cópia para cada pessoa. Em 1080p60 são uns 8 Mbps por pessoa
  assistindo e por tela. Com várias telas ao mesmo tempo, baixe a qualidade.
- Até 12 pessoas por sala; até 4 envios por pessoa.
- Sala rápida vazia some depois de 3 minutos. O chat não é gravado em disco.
- Quem entra precisa da versão 3 do programa (a 2.0 não fala o mesmo protocolo).

## Testes

- `go test -v .`: servidor (sala fixa sobrevive a reinício, código errado recusado, identidade pelo
  aparelho sem duplicar ao reconectar, chat com histórico, validação de perfil) e captura de som de um
  app só no Linux (toca um tom num “app” e um silêncio em outro, que não saem nas caixas de som, e confere
  que só o tom chega).
- `testes/rodar-e2e.sh`: duas instâncias numa aba invisível do Brave, sala na rede local: perfil com foto,
  sala fixa, chat, duas telas da mesma pessoa, som só do app escolhido, música, silenciar uma tela, trocar o som
  no meio, recarregar sem duplicar e, depois de reiniciar o programa, entrar de novo na sala fixa vazia.
- `testes/rodar-e2e-app.sh`: o mesmo básico com a janela Qt de verdade (abre uma janela por alguns segundos).
- `testes/rodar-e2e-novidades.sh [binário] [pasta-prints]`: novidades da 3.1 com duas instâncias e Brave invisível: aviso
  de versão nova (latest.json de teste local), configurações de captura (salvar, “Reabrir agora”), tela cheia (entrar,
  trocar de tela, Esc, clique duplo), ocultar tela/pessoa e mostrar, e ocultar a própria tela para a sala.
- `go test -run 'Versoes|SHA256|Trocar|Atualizar|Internet' -v .`: atualização — comparação de versões semânticas,
  conferência de SHA256, troca com desfazer em caso de falha, fluxo completo com servidor de teste (hash errado não troca
  nada; hash certo troca) e “sem internet fica quieto”.
- Precisam de `npm i` em `testes/`.

## Pendências

- **Nada foi testado num Windows de verdade**: tela cheia da janela Win32, métodos de captura do WebView2 (flags da WGC),
  troca do .exe com `.old` e o reinício (sair do job object) foram escritos com a API documentada e compilam, mas precisam
  de um teste com um amigo. No Linux o ciclo inteiro foi testado (baixar → conferir → trocar → reabrir no mesmo processo).
- **Nenhuma release foi publicada ainda** (nem push). Até a primeira release com `latest.json`, a checagem recebe 404 e fica
  quieta. Para os amigos que já têm a 3.0.0, mande o `GoNate.exe` da primeira release uma última vez.
- O SHA256 protege contra download corrompido ou trocado no caminho, mas **não** é uma assinatura: quem tiver acesso à conta
  `soaresprog` no GitHub consegue publicar uma versão. Proteja a conta com 2FA.
- Sem assinatura de código, o Windows SmartScreen pode avisar de novo no primeiro uso de cada versão nova baixada pelo
  navegador; a troca feita pelo próprio programa normalmente não marca o arquivo como “baixado da internet”.
- Modo X11 no Wayland só vê janelas XWayland; o portal continua sendo o recomendado.
- O binário Linux da release (`go-nate-janela`) usa o Qt 6 do sistema: serve para Fedora/Bazzite recentes; outras distros
  podem precisar compilar com o `./build.sh`.
