package main

// Testes do servidor de sinalização: salas fixas gravadas em arquivo (sobrevivem
// a reinício), identidade pelo identificador do aparelho (não pelo IP), chat
// com histórico e validação do perfil. Rode com: go test -run Sinal -v
import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type clienteTeste struct {
	t    *testing.T
	conn *websocket.Conn
	ctx  context.Context
}

func conectarTeste(t *testing.T, srv *httptest.Server, sala string, p perfil) *clienteTeste {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?sala=" + sala
	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	conn.SetReadLimit(1 << 20)
	t.Cleanup(func() { conn.CloseNow() })
	c := &clienteTeste{t, conn, ctx}
	c.apresentar(chaveDe(p.UID), sala, p)
	return c
}

// chaveDe: cada uid de teste é um PC com a sua chave.
func chaveDe(uid string) *encontro {
	h := sha256.Sum256([]byte(uid))
	k := ed25519.NewKeyFromSeed(h[:])
	return &encontro{chave: k, id: identidadeDe(k.Public().(ed25519.PublicKey))}
}

func (c *clienteTeste) apresentar(e *encontro, sala string, p perfil) {
	d := c.esperar("desafio")
	pub, ass := e.provar(d["anfitriao"].(string), sala, d["desafio"].(string))
	c.mandar(map[string]any{"t": "ola", "perfil": p, "pub": pub, "ass": ass})
}

// esperar lê mensagens até chegar uma do tipo pedido.
func (c *clienteTeste) esperar(tipo string) map[string]any {
	c.t.Helper()
	for {
		_, b, err := c.conn.Read(c.ctx)
		if err != nil {
			c.t.Fatalf("esperando %q: %v", tipo, err)
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		if m["t"] == tipo {
			return m
		}
	}
}

func (c *clienteTeste) mandar(v any) {
	b, _ := json.Marshal(v)
	c.conn.Write(c.ctx, websocket.MessageText, b)
}

func TestSinalSalaFixaSobreviveReinicio(t *testing.T) {
	arq := filepath.Join(t.TempDir(), "salas.json")
	s1 := novaSinalizacao(arq)
	sl, err := s1.criarSala("Turma do PoE", "poe2", true)
	if err != nil {
		t.Fatal(err)
	}
	if sl.Codigo != "POE2" {
		t.Fatalf("código esperado POE2, veio %s", sl.Codigo)
	}
	tmp, _ := s1.criarSala("", "", false)
	if _, err := s1.criarSala("x", "POE2", true); err == nil {
		t.Fatal("deixou criar duas salas com o mesmo código")
	}
	if _, err := s1.criarSala("x", "ab", true); err == nil {
		t.Fatal("aceitou código curto demais")
	}

	// "reinicia": um servidor novo lendo o mesmo arquivo
	s2 := novaSinalizacao(arq)
	if !s2.salaExiste("poe2") {
		t.Fatal("a sala fixa não voltou depois do reinício")
	}
	if s2.salaExiste(tmp.Codigo) {
		t.Fatal("a sala temporária não deveria ser gravada")
	}
	// e alguém já aceito entra na sala fixa vazia pelo código de sempre
	s2.salas["POE2"].Acessos[chaveDe("aparelho-ana-1234").id] = acesso{Nome: "Ana", Estado: acessoLiberado}
	srv := httptest.NewServer(s2.handler(true))
	defer srv.Close()
	a := conectarTeste(t, srv, "POE2", perfil{UID: "aparelho-ana-1234", Nome: "Ana", Cor: "#59d499"})
	bv := a.esperar("bemvindo")
	if bv["sala"].(map[string]any)["nome"] != "Turma do PoE" {
		t.Fatalf("bemvindo sem o nome da sala: %v", bv)
	}
	// apagar tira do arquivo
	if err := s2.apagarSala("POE2"); err != nil {
		t.Fatal(err)
	}
	if novaSinalizacao(arq).salaExiste("POE2") {
		t.Fatal("sala apagada continuou no arquivo")
	}
}

func TestSinalIdentidadeEChat(t *testing.T) {
	s := novaSinalizacao(filepath.Join(t.TempDir(), "salas.json"))
	sl, _ := s.criarSala("Teste", "", false)
	srv := httptest.NewServer(s.handler(true))
	defer srv.Close()

	ana := conectarTeste(t, srv, sl.Codigo, perfil{UID: "uid-ana-aaaa", Nome: "  Ana   Paula ", Cor: "#59d499",
		Foto: "data:image/jpeg;base64,AAAA"})
	ana.esperar("bemvindo")
	beto := conectarTeste(t, srv, sl.Codigo, perfil{UID: "uid-beto-bbbb", Nome: "Beto", Cor: "nao-e-cor"})
	bv := beto.esperar("bemvindo")
	pares := bv["pares"].([]any)
	if len(pares) != 1 {
		t.Fatalf("Beto deveria ver 1 pessoa, viu %d", len(pares))
	}
	pa := pares[0].(map[string]any)["perfil"].(map[string]any)
	if pa["nome"] != "Ana Paula" || pa["cor"] != "#59d499" || pa["foto"] != "data:image/jpeg;base64,AAAA" {
		t.Fatalf("perfil da Ana chegou errado: %v", pa)
	}
	ent := ana.esperar("entrou")
	if ent["perfil"].(map[string]any)["cor"] != "#9c9c9d" {
		t.Fatalf("cor inválida não foi trocada pela padrão: %v", ent)
	}

	// chat chega para todos, com nome e cor de quem mandou
	beto.mandar(map[string]any{"t": "chat", "texto": "  oi gente  "})
	m := ana.esperar("chat")["msg"].(map[string]any)
	if m["texto"] != "oi gente" || m["nome"] != "Beto" || m["uid"] != "uid-beto-bbbb" {
		t.Fatalf("chat errado: %v", m)
	}
	beto.esperar("chat")

	// perfil atualizado (nome novo) é repassado
	ana.mandar(map[string]any{"t": "perfil", "perfil": map[string]any{"uid": "tentando-trocar", "nome": "Aninha", "cor": "#ff6363"}})
	pf := beto.esperar("perfil")["perfil"].(map[string]any)
	if pf["nome"] != "Aninha" || pf["uid"] != "uid-ana-aaaa" {
		t.Fatalf("troca de perfil errada (o uid não pode mudar): %v", pf)
	}

	// o MESMO aparelho entrando de novo substitui a conexão antiga (não duplica)
	beto2 := conectarTeste(t, srv, sl.Codigo, perfil{UID: "uid-beto-bbbb", Nome: "Beto", Cor: "#56c2ff"})
	bv2 := beto2.esperar("bemvindo")
	if n := len(bv2["pares"].([]any)); n != 1 {
		t.Fatalf("depois de reconectar o Beto deveria ver só a Ana, viu %d", n)
	}
	if h := bv2["chat"].([]any); len(h) != 1 {
		t.Fatalf("quem entra deveria receber o histórico do chat (1 msg), veio %d", len(h))
	}
	ana.esperar("saiu")
	ana.esperar("entrou")
	if s.quantos() != 2 {
		t.Fatalf("deveria ter 2 pessoas, tem %d", s.quantos())
	}

	// identificador inválido é recusado
	ruim := conectarTeste(t, srv, sl.Codigo, perfil{UID: "x", Nome: "Hacker"})
	if e := ruim.esperar("erro"); !strings.Contains(e["msg"].(string), "identificador") {
		t.Fatalf("esperava recusa do identificador: %v", e)
	}
}

func TestSinalCodigoErradoRecusado(t *testing.T) {
	s := novaSinalizacao("")
	srv := httptest.NewServer(s.handler(true))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?sala=NAOEXISTE", nil)
	if err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("sala inexistente deveria dar 403 (err=%v)", err)
	}
}
