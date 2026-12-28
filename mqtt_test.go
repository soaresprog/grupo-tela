package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// redeFalsa entrega na hora, dentro do processo. mexer pode duplicar/sumir pacotes.
type redeFalsa struct {
	mu    sync.Mutex
	quem  map[string]func([]byte)
	mexer func(topico string, b []byte) int // quantas cópias entregar
	visto [][]byte
}

func (r *redeFalsa) quantos() int    { return 1 }
func (r *redeFalsa) pronto(int) bool { return true }
func (r *redeFalsa) publicar(_ int, t string, b []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 1
	if r.mexer != nil {
		n = r.mexer(t, b)
	}
	r.visto = append(r.visto, b)
	for range n {
		if f := r.quem[t]; f != nil {
			f(bytes.Clone(b))
		}
	}
	return nil
}
func (r *redeFalsa) assinar(_ int, t string, f func([]byte)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.quem[t] = f
	return nil
}
func (r *redeFalsa) cancelar(_ int, t string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.quem, t)
}

func montar(t *testing.T) (*redeFalsa, *anfitriao, *sinalizacao, string) {
	rede := &redeFalsa{quem: map[string]func([]byte){}}
	enc, err := novoEncontro(filepath.Join(t.TempDir(), "c.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	s := novaSinalizacao("")
	s.fixo, s.dono = prefixoCodigo+enc.id, enc.id
	srv := httptest.NewServer(s.handler(false))
	t.Cleanup(srv.Close)
	a := novoAnfitriao(rede, enc, strings.TrimPrefix(srv.URL, "http://"))
	a.iniciar()
	for range 100 {
		rede.mu.Lock()
		n := len(rede.quem)
		rede.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return rede, a, s, enc.id
}

// entrarNaSala faz o papel da janela de quem entra, com WebSocket de verdade.
func entrarNaSala(t *testing.T, rede transporte, id, sala, foto string) *websocket.Conn {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := visitar(r.Context(), rede, id)
		if err != nil {
			t.Error(err)
			return
		}
		defer v.largar()
		ws, _ := websocket.Accept(w, r, nil)
		v.escrever(qMensagem, []byte(sala))
		v.ligar(ws)
	}))
	t.Cleanup(srv.Close)
	ws, _, err := websocket.Dial(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(1 << 20)
	if sala == "NADA1" {
		return ws
	}
	c := &clienteTeste{t, ws, context.Background()}
	c.apresentar(chaveDe("uid-do-beto"), sala, perfil{UID: "uid-do-beto", Nome: "Beto", Cor: "#ff6363", Foto: foto})
	return ws
}

func lerWS(t *testing.T, ws *websocket.Conn) (map[string]any, error) {
	ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
	defer c()
	_, b, err := ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(b, &m)
}

func TestMQTTEntrarConversarEFechar(t *testing.T) {
	rede, a, s, id := montar(t)
	rede.mexer = func(string, []byte) int { return 2 } // tudo chega repetido
	s.criarSala("Turma", "TURMA", true)
	s.salas["TURMA"].Acessos[chaveDe("uid-do-beto").id] = acesso{Nome: "Beto", Estado: acessoLiberado}
	foto := "data:image/jpeg;base64," + strings.Repeat("QUJD", 12000) // 48 KB
	ws := entrarNaSala(t, rede, id, "TURMA", foto)
	m, err := lerWS(t, ws)
	if err != nil || m["t"] != "bemvindo" || m["sala"].(map[string]any)["codigoFixo"] != "gn-"+id+"-TURMA" {
		t.Fatalf("bemvindo: %v %v", m, err)
	}
	for _, sl := range s.salas {
		for _, c := range sl.clientes {
			if !c.externo || c.perfil.Foto != foto {
				t.Fatal("visitante deveria ser externo e com a foto inteira")
			}
		}
	}
	for range 60 {
		ws.Write(context.Background(), websocket.MessageText, []byte(`{"t":"chat","texto":"segredinho"}`))
	}
	for i := range 60 {
		if m, err := lerWS(t, ws); err != nil || m["t"] != "chat" || m["msg"].(map[string]any)["id"] != float64(i+1) {
			t.Fatalf("chat %d: %v %v", i, m, err)
		}
	}
	rede.mu.Lock()
	for _, b := range rede.visto {
		if bytes.Contains(b, []byte("segredinho")) || bytes.Contains(b, []byte("TURMA")) {
			t.Fatal("conteúdo legível no servidor público")
		}
	}
	rede.mu.Unlock()
	s.derrubarExternos()
	if _, err := lerWS(t, ws); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("ao parar deveria fechar com 1001: %v", err)
	}
	t0 := time.Now()
	if a.parar(); time.Since(t0) > 2*time.Second {
		t.Fatal("parar demorou")
	}
}

func TestMQTTSalaInexistenteEAnfitriaoFora(t *testing.T) {
	rede, a, _, id := montar(t)
	ws := entrarNaSala(t, rede, id, "NADA1", "")
	if _, err := lerWS(t, ws); websocket.CloseStatus(err) != codSalaFechada {
		t.Fatalf("esperava 4404: %v", err)
	}
	a.parar()
	if _, err := visitar(context.Background(), rede, id); !errors.Is(err, errFechada) {
		t.Fatalf("esperava sala fechada: %v", err)
	}
}

func TestMQTTPacotePerdidoFechaParaReconectar(t *testing.T) {
	rede, _, s, id := montar(t)
	s.criarSala("", "TURMA", false)
	ws := entrarNaSala(t, rede, id, "TURMA", "")
	if _, err := lerWS(t, ws); err != nil {
		t.Fatal(err)
	}
	some := true
	rede.mu.Lock()
	rede.mexer = func(topico string, b []byte) int {
		if some && !strings.HasSuffix(topico, "/h") {
			some = false
			return 0
		}
		return 1
	}
	rede.mu.Unlock()
	for range 3 {
		ws.Write(context.Background(), websocket.MessageText, []byte(`{"t":"chat","texto":"oi"}`))
		time.Sleep(80 * time.Millisecond)
	}
	if _, err := lerWS(t, ws); websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("esperava pedir reconexão: %v", err)
	}
}

func TestMQTTImpostorComOCodigo(t *testing.T) {
	rede, a, _, id := montar(t)
	a.parar()
	falso, _ := novoEncontro(filepath.Join(t.TempDir(), "f.json"), "")
	falso.id = id // sabe o código, mas não tem a chave
	novoAnfitriao(rede, falso, "127.0.0.1:1").iniciar()
	time.Sleep(50 * time.Millisecond)
	if _, err := visitar(context.Background(), rede, id); !errors.Is(err, errFechada) {
		t.Fatalf("aceitou um impostor: %v", err)
	}
}
