// Quem pode entrar nas salas deste PC.
//
// Cada PC prova quem é assinando um desafio com a própria chave (a mesma de
// encontro.go): copiar o nome, a foto ou o identificador de alguém não basta.
// Numa sala permanente, um PC novo espera quem hospeda aceitar; depois entra
// direto. Bloquear vale para qualquer sala. As temporárias pedem só o código.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"time"
)

const (
	acessoLiberado  = "liberado"
	acessoBloqueado = "bloqueado"
	maxPedidos      = 20
	esperaPedido    = 10 * time.Minute
)

type acesso struct {
	Nome   string `json:"nome"`
	Estado string `json:"estado"`
	Em     int64  `json:"em"` // unix ms
}

// pedido é alguém esperando quem hospeda decidir.
type pedido struct {
	sala   *sala
	chave  string
	perfil perfil
	quando time.Time
	fim    chan error // nil = aceito
}

var reDesafio = regexp.MustCompile(`^[0-9a-f]{32}$`)

func novoDesafio() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// O texto inclui o anfitrião e a sala: uma prova dada a um não serve para outro.
func textoProva(anfitriao, sala, desafio string) []byte {
	return []byte("go-nate entrar " + anfitriao + " " + sala + " " + desafio)
}

func (e *encontro) provar(anfitriao, sala, desafio string) (pub, ass []byte) {
	return e.chave.Public().(ed25519.PublicKey), ed25519.Sign(e.chave, textoProva(anfitriao, sala, desafio))
}

// conferirProva devolve a identidade do PC que assinou.
func conferirProva(anfitriao, sala, desafio string, pub, ass []byte) (string, error) {
	if len(pub) != ed25519.PublicKeySize {
		return "", errors.New("o programa está desatualizado; baixe a versão nova do Go Nate")
	}
	if !ed25519.Verify(pub, textoProva(anfitriao, sala, desafio), ass) {
		return "", errors.New("não consegui confirmar a identidade deste PC")
	}
	return identidadeDe(pub), nil
}

// pedirEntrada: nil, nil = pode entrar; pedido = tem que esperar.
func (s *sinalizacao) pedirEntrada(codigo, chave string, p perfil) (*pedido, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sl := s.salas[codigo]
	if sl == nil {
		return nil, errors.New("sala não encontrada")
	}
	if chave == s.dono {
		return nil, nil
	}
	switch sl.Acessos[chave].Estado {
	case acessoBloqueado:
		return nil, errors.New("quem hospeda bloqueou a sua entrada nesta sala")
	case acessoLiberado:
		return nil, nil
	}
	if !sl.Permanente {
		return nil, nil
	}
	for velho := range s.pedidos {
		if velho.sala == sl && velho.chave == chave { // reconectou: vale o novo
			s.resolverPedido(velho, errors.New("você pediu para entrar de novo em outra janela"))
		}
	}
	if len(s.pedidos) >= maxPedidos {
		return nil, errors.New("há gente demais esperando para entrar; tente daqui a pouco")
	}
	n := &pedido{sala: sl, chave: chave, perfil: p, quando: time.Now(), fim: make(chan error, 1)}
	s.pedidos[n] = true
	return n, nil
}

// resolverPedido: chame com s.mu travado.
func (s *sinalizacao) resolverPedido(p *pedido, err error) {
	if s.pedidos[p] {
		delete(s.pedidos, p)
		p.fim <- err
	}
}

func (s *sinalizacao) desistir(p *pedido) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pedidos, p)
}

// mudarAcesso aplica a decisão de quem hospeda. Quem está na sala é indicado
// pelo id da conexão; os outros, pela identidade do PC.
func (s *sinalizacao) mudarAcesso(acao, codigo, chave string, id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sl := s.salas[codigo]
	if sl == nil {
		return errors.New("sala não encontrada")
	}
	if id != 0 {
		c := sl.clientes[id]
		if c == nil {
			return errors.New("essa pessoa já saiu")
		}
		chave = c.chave
	}
	if chave == "" || chave == s.dono {
		return errors.New("não dá para mudar o acesso deste PC")
	}
	nome := sl.Acessos[chave].Nome
	for p := range s.pedidos {
		if p.sala == sl && p.chave == chave {
			nome = p.perfil.Nome
		}
	}
	for _, c := range sl.clientes {
		if c.chave == chave {
			nome = c.perfil.Nome
		}
	}
	if nome == "" {
		return errors.New("essa pessoa não está mais esperando")
	}
	antes, tinha := sl.Acessos[chave]
	var recusa error
	switch acao {
	case "aceitar":
		sl.Acessos[chave] = acesso{nome, acessoLiberado, time.Now().UnixMilli()}
	case "recusar":
		recusa = errors.New("quem hospeda não aceitou a sua entrada")
	case "remover": // precisa pedir de novo
		delete(sl.Acessos, chave)
		recusa = errors.New("quem hospeda removeu você da sala")
	case "bloquear":
		sl.Acessos[chave] = acesso{nome, acessoBloqueado, time.Now().UnixMilli()}
		recusa = errors.New("quem hospeda bloqueou a sua entrada nesta sala")
	case "desbloquear":
		delete(sl.Acessos, chave)
	default:
		return errors.New("ação desconhecida")
	}
	if sl.Permanente {
		if err := s.gravar(); err != nil {
			if delete(sl.Acessos, chave); tinha {
				sl.Acessos[chave] = antes
			}
			return fmt.Errorf("não consegui salvar: %v", err)
		}
	}
	if acao == "desbloquear" {
		return nil
	}
	for p := range s.pedidos {
		if p.sala == sl && p.chave == chave {
			s.resolverPedido(p, recusa)
		}
	}
	if recusa != nil {
		for _, c := range sl.clientes {
			if c.chave == chave {
				s.sairTravado(c)
				go c.expulsar(recusa.Error())
			}
		}
	}
	return nil
}

type linhaAcesso struct {
	Sala     string `json:"sala"`
	NomeSala string `json:"nomeSala"`
	Chave    string `json:"chave"`
	Nome     string `json:"nome"`
	Cor      string `json:"cor,omitempty"`
	Foto     string `json:"foto,omitempty"`
	Estado   string `json:"estado,omitempty"`
	quando   int64
}

func (s *sinalizacao) listarAcessos() (pedidos, pessoas []linhaAcesso) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pedidos, pessoas = []linhaAcesso{}, []linhaAcesso{}
	for p := range s.pedidos {
		pedidos = append(pedidos, linhaAcesso{p.sala.Codigo, p.sala.Nome, p.chave, p.perfil.Nome, p.perfil.Cor, p.perfil.Foto, "", p.quando.UnixMilli()})
	}
	for _, sl := range s.salas {
		for chave, a := range sl.Acessos {
			pessoas = append(pessoas, linhaAcesso{sl.Codigo, sl.Nome, chave, a.Nome, "", "", a.Estado, a.Em})
		}
	}
	for _, l := range [][]linhaAcesso{pedidos, pessoas} {
		sort.Slice(l, func(i, j int) bool { return l[i].quando < l[j].quando })
	}
	return
}

// apiAcesso: GET lista; POST decide. apiProvar: a janela pede a assinatura do desafio.
func (a *app) apiAcesso(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var p struct {
			Acao  string `json:"acao"`
			Sala  string `json:"sala"`
			Chave string `json:"chave"`
			ID    int    `json:"id"`
		}
		lerJSON(r, &p)
		if err := a.sinal.mudarAcesso(p.Acao, p.Sala, p.Chave, p.ID); err != nil {
			responderJSON(w, 400, map[string]any{"erro": err.Error()})
			return
		}
	}
	pedidos, pessoas := a.sinal.listarAcessos()
	responderJSON(w, 200, map[string]any{"pedidos": pedidos, "pessoas": pessoas})
}

func (a *app) apiProvar(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Anfitriao string `json:"anfitriao"`
		Sala      string `json:"sala"`
		Desafio   string `json:"desafio"`
	}
	lerJSON(r, &p)
	if a.enc == nil || !reDesafio.MatchString(p.Desafio) || !reCodigoSala.MatchString(p.Sala) ||
		(p.Anfitriao != "" && !reIdentidade.MatchString(p.Anfitriao)) {
		responderJSON(w, 400, map[string]any{"erro": "não consegui provar a identidade deste PC"})
		return
	}
	pub, ass := a.enc.provar(p.Anfitriao, p.Sala, p.Desafio)
	responderJSON(w, 200, map[string]any{"pub": pub, "ass": ass})
}
