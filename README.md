# Go Nate

Programa para compartilhar a tela com os amigos (Linux ↔ Windows), no lugar do Go Live.
Quem hospeda cria salas e manda o código. Quem recebe o código abre o programa, cola e entra.
**O vídeo e o som vão direto de um PC para o outro** (WebRTC P2P). O programa de quem hospeda
só troca as mensagens de conexão e o chat.

- **Windows**: `dist/GoNate.exe`, um arquivo só, portátil (janela com o WebView2 do Edge).
- **Linux**: `dist/go-nate` (núcleo) + `dist/go-nate-janela` (janela Qt WebEngine, a do KDE).
  Comando `go-nate` (atalho em `~/.local/bin`).
- Sem conta, sem domínio, sem servidor na nuvem.

## Novidades da versão 3

| | O que faz |
|---|---|
| **Visual novo** | Feito com o catálogo **VIU**: estilo “Raycast” (escuro, cartões com borda fina e a sombra de “tecla”, botões neutros e o coral só na marca e no “ao vivo”), fontes Inter + Geist Mono (OFL) e ícones Lucide (ISC). As fontes e os ícones ficam dentro do programa: nada é baixado da internet ao abrir. |
| **Som só do app escolhido** | Cada tela leva o som de **um programa só** (Spotify, navegador, jogo…), não o do PC inteiro. Veja “Som” abaixo. |
| **Música na sala** | Botão **Tocar música**: escolha o app que está tocando (Spotify, YouTube no navegador…) e o som dele vai ao vivo para a sala, em estéreo. Nada é baixado nem gravado: é o som que você já está ouvindo. |
| **Chat** | Botão de balão no topo da sala. Quem entra depois vê as últimas 200 mensagens. Fica só na memória do programa de quem hospeda: some quando ele fecha. |
| **Silenciar cada tela** | Em cada tela recebida: botão de som (silenciar/ativar) e volume. Só muda no seu PC. |
| **Várias telas por pessoa** | Dá para enviar até 4 coisas ao mesmo tempo (telas, janelas, músicas). Cada uma aparece separada para os amigos e tem o próprio botão de parar, qualidade e som em “Você está enviando”. |
| **Salas fixas** | Sala com código que não muda, que continua existindo vazia e sobrevive a fechar o programa ou reiniciar o PC (fica em `salas.json`). |
| **Perfil sem conta** | Nome, cor e foto. O aparelho gera um identificador próprio e guarda tudo localmente. |

## Como usar

1. Abra o Go Nate. Na tela inicial, preencha **Seu perfil** (nome, cor e, se quiser, foto).
2. **Para hospedar**: clique em **Sala rápida** (ou crie uma **Sala fixa** e clique em **Entrar**).
   Na primeira vez o programa pergunta se pode baixar o `cloudflared` (programa oficial e grátis
   da Cloudflare, ~40 MB) para abrir as salas pela internet. Copie o código no topo da sala e mande no grupo.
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
  - **Internet (túnel rápido da Cloudflare)**: o endereço é sorteado cada vez que o programa
    abre o túnel. **Limite**: na internet só a parte da sala é fixa; o começo do código muda e
    você precisa mandar o código novo. Endereço 100% fixo pela internet exige uma destas
    opções, todas dependendo de você: abrir a porta 8790 no roteador (se a operadora não usar
    CGNAT) com IP fixo ou DNS dinâmico, ou um túnel nomeado da Cloudflare (exige conta e domínio).
    Nada disso foi feito.

### Salas fixas sempre disponíveis (modo servidor)

As salas só ficam acessíveis enquanto o programa de quem hospeda está aberto. Para um PC que
fica ligado, use o modo servidor, sem janela:

```bash
go-nate -servidor            # rede local, porta 8790; mostra os códigos das salas fixas no log
go-nate -servidor -tunel     # também pela internet (túnel rápido; o endereço muda a cada início)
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

Opções: `-porta-lan` (8790), `-salas arquivo.json`, `-servidor`, `-tunel`, `-stun`, `-turn …`, `-sem-janela` (testes).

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
- Precisam de `npm i` em `testes/`.
