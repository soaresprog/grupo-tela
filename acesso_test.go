package main

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func esperarPedido(t *testing.T, s *sinalizacao, n int) []linhaAcesso {
	t.Helper()
	for range 200 {
		if p, _ := s.listarAcessos(); len(p) == n {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("esperava %d pedido(s)", n)
	return nil
}

func montarAcesso(t *testing.T) (*sinalizacao, *httptest.Server, string) {
	arq := filepath.Join(t.TempDir(), "salas.json")
	s := novaSinalizacao(arq)
	s.dono = chaveDe("dono").id
	s.criarSala("Turma", "TURMA", true)
	srv := httptest.NewServer(s.handler(true))
	t.Cleanup(srv.Close)
	return s, srv, arq
}

func motivo(c *clienteTeste) string { return c.esperar("erro")["msg"].(string) }

func TestAcessoAceitarRemoverBloquear(t *testing.T) {
	s, srv, arq := montarAcesso(t)
	beto := perfil{UID: "uid-do-beto", Nome: "Beto"}
	chave := chaveDe(beto.UID).id
	exige := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	b := conectarTeste(t, srv, "TURMA", beto)
	b.esperar("esperando")
	p := esperarPedido(t, s, 1)
	if p[0].Chave != chave || p[0].Nome != "Beto" || s.quantos() != 0 {
		t.Fatalf("não deveria entrar antes de aceitar: %+v", p)
	}
	b.mandar(map[string]any{"t": "chat", "texto": "furei a fila"})
	exige(s.mudarAcesso("aceitar", "TURMA", chave, 0))
	if h := b.esperar("bemvindo")["chat"]; h != nil {
		t.Fatalf("mensagem de quem esperava não pode valer: %v", h)
	}
	esperarPedido(t, s, 0)

	// reiniciou: continua aceito
	s2 := novaSinalizacao(arq)
	s2.dono = s.dono
	srv2 := httptest.NewServer(s2.handler(true))
	defer srv2.Close()
	b2 := conectarTeste(t, srv2, "TURMA", beto)
	id := int(b2.esperar("bemvindo")["id"].(float64))

	exige(s2.mudarAcesso("remover", "TURMA", "", id))
	if m := motivo(b2); !strings.Contains(m, "removeu") || s2.quantos() != 0 {
		t.Fatalf("remover: %q", m)
	}
	b3 := conectarTeste(t, srv2, "TURMA", beto)
	b3.esperar("esperando")
	esperarPedido(t, s2, 1)
	exige(s2.mudarAcesso("bloquear", "TURMA", chave, 0))
	if m := motivo(b3); !strings.Contains(m, "bloqueou") {
		t.Fatal(m)
	}
	s3 := novaSinalizacao(arq) // bloqueio também sobrevive ao reinício
	s3.dono = s.dono
	srv3 := httptest.NewServer(s3.handler(true))
	defer srv3.Close()
	if m := motivo(conectarTeste(t, srv3, "TURMA", beto)); !strings.Contains(m, "bloqueou") {
		t.Fatal(m)
	}
	exige(s3.mudarAcesso("desbloquear", "TURMA", chave, 0))
	b4 := conectarTeste(t, srv3, "TURMA", beto)
	b4.esperar("esperando")
	esperarPedido(t, s3, 1)
	exige(s3.mudarAcesso("recusar", "TURMA", chave, 0))
	if m := motivo(b4); !strings.Contains(m, "não aceitou") {
		t.Fatal(m)
	}
}

func TestAcessoDesistirEApagarSala(t *testing.T) {
	s, srv, _ := montarAcesso(t)
	b := conectarTeste(t, srv, "TURMA", perfil{UID: "uid-do-beto", Nome: "Beto"})
	b.esperar("esperando")
	esperarPedido(t, s, 1)
	b.conn.CloseNow()
	esperarPedido(t, s, 0)
	c := conectarTeste(t, srv, "TURMA", perfil{UID: "uid-da-caio", Nome: "Caio"})
	c.esperar("esperando")
	s.apagarSala("TURMA")
	if m := motivo(c); !strings.Contains(m, "apagada") {
		t.Fatal(m)
	}
}

func TestAcessoNaoDaParaSePassarPorOutro(t *testing.T) {
	s, srv, _ := montarAcesso(t)
	beto := perfil{UID: "uid-do-beto", Nome: "Beto"}
	s.salas["TURMA"].Acessos[chaveDe(beto.UID).id] = acesso{"Beto", acessoLiberado, 1}
	b := conectarTeste(t, srv, "TURMA", beto)
	b.esperar("bemvindo")

	abrir := func() *clienteTeste {
		conn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?sala=TURMA", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		return &clienteTeste{t, conn, b.ctx}
	}
	// copiou uid, nome e foto, mas o PC é outro: espera aprovação e não derruba o Beto
	x := abrir()
	x.apresentar(chaveDe("intruso"), "TURMA", beto)
	x.esperar("esperando")
	if s.quantos() != 1 {
		t.Fatal("o Beto verdadeiro caiu")
	}
	// prova de outro desafio, de outra sala, ou nenhuma: recusado
	bk := chaveDe(beto.UID)
	for nome, f := range map[string]func(string) ([]byte, []byte){
		"desafio antigo":  func(string) ([]byte, []byte) { return bk.provar(s.dono, "TURMA", novoDesafio()) },
		"outra sala":      func(d string) ([]byte, []byte) { return bk.provar(s.dono, "OUTRA", d) },
		"outro anfitriao": func(d string) ([]byte, []byte) { return bk.provar(chaveDe("mau").id, "TURMA", d) },
		"versao antiga":   func(string) ([]byte, []byte) { return nil, nil },
		"chave de um, assinatura de outro": func(d string) ([]byte, []byte) {
			pub, _ := bk.provar(s.dono, "TURMA", d)
			_, ass := chaveDe("intruso").provar(s.dono, "TURMA", d)
			return pub, ass
		},
	} {
		c := abrir()
		pub, ass := f(c.esperar("desafio")["desafio"].(string))
		c.mandar(map[string]any{"t": "ola", "perfil": beto, "pub": pub, "ass": ass})
		if m := motivo(c); !strings.Contains(m, "identidade") && !strings.Contains(m, "desatualizado") {
			t.Fatalf("%s: %q", nome, m)
		}
	}
	if s.quantos() != 1 {
		t.Fatal("alguém entrou")
	}
}

func TestAcessoTemporariaSoCodigoMasBloqueia(t *testing.T) {
	s, srv, _ := montarAcesso(t)
	sl, _ := s.criarSala("", "", false)
	beto := perfil{UID: "uid-do-beto", Nome: "Beto"}
	b := conectarTeste(t, srv, sl.Codigo, beto)
	id := int(b.esperar("bemvindo")["id"].(float64))
	if err := s.mudarAcesso("bloquear", sl.Codigo, "", id); err != nil {
		t.Fatal(err)
	}
	motivo(b)
	if m := motivo(conectarTeste(t, srv, sl.Codigo, beto)); !strings.Contains(m, "bloqueou") {
		t.Fatal(m)
	}
}
