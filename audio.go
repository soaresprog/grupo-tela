// Áudio de um aplicativo só (para "áudio da janela escolhida" e "música na
// sala"). O navegador embutido não sabe capturar o som de um programa
// específico, então o próprio Go Nate faz isso no sistema:
//   - Linux: PipeWire (pw-record + pw-link ligam só as saídas daquele app);
//   - Windows: WASAPI "process loopback" (Windows 10 2004 ou mais novo).
//
// O som é entregue à página por um WebSocket local (só 127.0.0.1, com o token
// da janela), em PCM s16le 48 kHz estéreo; a página transforma em uma faixa de
// áudio WebRTC (AudioWorklet) e manda para a sala junto com a tela.
package main

import (
	"context"
	"crypto/subtle"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/coder/websocket"
)

type appAudio struct {
	ID      string `json:"id"`      // Linux: "app:<nome>"; Windows: "pid:1234"
	Nome    string `json:"nome"`    // ex.: "Spotify"
	Detalhe string `json:"detalhe"` // título da janela ou da mídia
	Tocando bool   `json:"tocando"` // tem som saindo agora
}

// fonteAudio entrega PCM s16le, 48000 Hz, estéreo intercalado.
type fonteAudio interface {
	Read(p []byte) (int, error) // bloqueia até ter dados; io.EOF depois de Close
	Close() error
}

// bloco de 20 ms (960 amostras x 2 canais x 2 bytes)
const bytesBlocoAudio = 960 * 2 * 2

func (a *app) apiAudio(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/audio/apps":
		apps, err := listarAppsAudio(os.Getpid())
		res := map[string]any{"disponivel": audioPorAppDisponivel(), "sistema": runtime.GOOS, "apps": apps}
		if err != nil {
			res["erro"] = err.Error()
		}
		if apps == nil {
			res["apps"] = []appAudio{}
		}
		responderJSON(w, 200, res)
	case "/api/audio/janela":
		hwnd, _ := strconv.ParseUint(r.URL.Query().Get("hwnd"), 10, 64)
		id, err := appDaJanela(uintptr(hwnd))
		if err != nil {
			responderJSON(w, 404, map[string]any{"erro": err.Error()})
			return
		}
		responderJSON(w, 200, map[string]any{"id": id})
	default:
		http.NotFound(w, r)
	}
}

// pcm: WebSocket que manda o som do app em blocos binários de 20 ms.
// O token vai na URL porque o WebSocket do navegador não manda cabeçalhos.
func (a *app) pcm(w http.ResponseWriter, r *http.Request, hostUI string) {
	if r.Host != hostUI || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("t")), []byte(a.token)) != 1 {
		http.Error(w, "proibido", http.StatusForbidden)
		return
	}
	fonte, err := abrirCapturaApp(r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer fonte.Close()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{hostUI}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := conn.CloseRead(r.Context()) // a página não manda nada; fecha quando ela fechar
	go func() { <-ctx.Done(); fonte.Close() }()
	buf := make([]byte, bytesBlocoAudio)
	for {
		if _, err := io.ReadFull(fonte, buf); err != nil {
			conn.Close(websocket.StatusNormalClosure, "fim do áudio")
			return
		}
		wctx, c := context.WithTimeout(ctx, 5*time.Second)
		err := conn.Write(wctx, websocket.MessageBinary, buf)
		c()
		if err != nil {
			return
		}
	}
}
