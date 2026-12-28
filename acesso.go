// Quem pode entrar nas salas deste PC.
//
// Cada PC prova quem é assinando um desafio com a própria chave (a mesma de
// encontro.go): copiar o nome, a foto ou o identificador de alguém não basta.
// Numa sala permanente, um PC novo espera quem hospeda aceitar; depois entra
// direto. Os adms da sala também aceitam e recusam. Bloquear vale para qualquer sala. As temporárias pedem só o código.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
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
	Em     int64  `json:"em"`            // unix ms
	Adm    bool   `json:"adm,omitempty"` // também aceita e recusa pedidos
	Por    string `json:"por,omitempty"` // adm que aceitou (vazio = quem hospeda)
}

// pedido é alguém esperando quem hospeda decidir.
type pedido struct {
	id     int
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
	s.proxID++
	n := &pedido{id: s.proxID, sala: sl, chave: chave, perfil: p, quando: time.Now(), fim: make(chan error, 1)}
	s.pedidos[n] = true
	s.avisarAdms(sl)
	if s.aoPedir != nil {
		s.aoPedir(p.Nome, sl.Nome)
	}
	return n, nil
}

// resolverPedido: chame com s.mu travado.
func (s *sinalizacao) resolverPedido(p *pedido, err error) {
	if s.pedidos[p] {
		delete(s.pedidos, p)
		p.fim <- err
		s.avisarAdms(p.sala)
	}
}

func (s *sinalizacao) desistir(p *pedido) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pedidos[p] {
		delete(s.pedidos, p)
		s.avisarAdms(p.sala)
	}
}

// mudarAcesso aplica a decisão de quem hospeda. Quem está na sala é indicado
// pelo id da conexão; os outros, pela identidade do PC.
func (s *sinalizacao) mudarAcesso(acao, codigo, chave string, id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mudarTravado(acao, codigo, chave, id, "")
}

// decidirAdm: um adm da sala aceita ou recusa um pedido. Só isso: remover,
// bloquear e escolher adms continua com quem hospeda. Chame com s.mu travado.
func (s *sinalizacao) decidirAdm(c *cliente, acao string, id int) {
	if !c.sala.adm(c.chave) || acao != "aceitar" && acao != "recusar" {
		return
	}
	for p := range s.pedidos {
		if p.id == id && p.sala == c.sala {
			if err := s.mudarTravado(acao, c.sala.Codigo, p.chave, 0, c.perfil.Nome); err != nil {
				c.mandar(map[string]any{"t": "aviso", "msg": err.Error()})
				return
			}
			log.Printf("sala %s: adm %q escolheu %s para %q", c.sala.Codigo, c.perfil.Nome, acao, p.perfil.Nome)
			return
		}
	}
	c.mandar(map[string]any{"t": "aviso", "msg": "esse pedido já foi resolvido"})
}

func (sl *sala) adm(chave string) bool {
	a := sl.Acessos[chave]
	return sl.Permanente && a.Adm && a.Estado == acessoLiberado
}

// avisarAdms manda a lista de pedidos da sala a cada adm que está nela.
func (s *sinalizacao) avisarAdms(sl *sala) {
	var lista []linhaAcesso
	for _, c := range sl.clientes {
		if !sl.adm(c.chave) {
			continue
		}
		if lista == nil {
			lista = s.pedidosDe(sl)
		}
		c.mandar(map[string]any{"t": "pedidos", "pedidos": lista})
	}
}

// pedidosDe não inclui a identidade do PC de quem pede: só quem hospeda precisa dela.
func (s *sinalizacao) pedidosDe(sl *sala) []linhaAcesso {
	l := []linhaAcesso{}
	for p := range s.pedidos {
		if p.sala == sl {
			l = append(l, linhaAcesso{ID: p.id, NomeSala: sl.Nome, Nome: p.perfil.Nome, Cor: p.perfil.Cor, Foto: p.perfil.Foto})
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].ID < l[j].ID })
	return l
}

// mudarTravado: por = nome do adm que decidiu ("" = quem hospeda).
func (s *sinalizacao) mudarTravado(acao, codigo, chave string, id int, por string) error {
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
		if antes.Estado != acessoLiberado { // quem já entra não perde o adm
			sl.Acessos[chave] = acesso{Nome: nome, Estado: acessoLiberado, Em: time.Now().UnixMilli(), Por: por}
		}
	case "dar-adm", "tirar-adm":
		if !sl.Permanente || antes.Estado != acessoLiberado {
			return errors.New("só dá para dar adm a quem já foi aceito numa sala permanente")
		}
		n := antes
		n.Nome, n.Adm = nome, acao == "dar-adm"
		sl.Acessos[chave] = n
	case "recusar":
		recusa = errors.New("a sua entrada não foi aceita")
	case "remover": // precisa pedir de novo
		delete(sl.Acessos, chave)
		recusa = errors.New("quem hospeda removeu você da sala")
	case "bloquear":
		sl.Acessos[chave] = acesso{Nome: nome, Estado: acessoBloqueado, Em: time.Now().UnixMilli()}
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
	switch acao {
	case "desbloquear":
		return nil
	case "dar-adm", "tirar-adm":
		for _, c := range sl.clientes {
			if c.chave != chave {
				continue
			}
			for _, o := range sl.clientes {
				o.mandar(map[string]any{"t": "adm", "id": c.id, "adm": acao == "dar-adm"})
			}
		}
		s.avisarAdms(sl)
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
	ID       int    `json:"id,omitempty"` // do pedido
	Sala     string `json:"sala,omitempty"`
	NomeSala string `json:"nomeSala"`
	Chave    string `json:"chave,omitempty"`
	Nome     string `json:"nome"`
	Cor      string `json:"cor,omitempty"`
	Foto     string `json:"foto,omitempty"`
	Estado   string `json:"estado,omitempty"`
	Adm      bool   `json:"adm,omitempty"`
	Por      string `json:"por,omitempty"`
	quando   int64
}

func (s *sinalizacao) listarAcessos() (pedidos, pessoas []linhaAcesso) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pedidos, pessoas = []linhaAcesso{}, []linhaAcesso{}
	for p := range s.pedidos {
		pedidos = append(pedidos, linhaAcesso{ID: p.id, Sala: p.sala.Codigo, NomeSala: p.sala.Nome, Chave: p.chave,
			Nome: p.perfil.Nome, Cor: p.perfil.Cor, Foto: p.perfil.Foto, quando: p.quando.UnixMilli()})
	}
	for _, sl := range s.salas {
		for chave, a := range sl.Acessos {
			pessoas = append(pessoas, linhaAcesso{Sala: sl.Codigo, NomeSala: sl.Nome, Chave: chave, Nome: a.Nome,
				Estado: a.Estado, Adm: a.Adm, Por: a.Por, quando: a.Em})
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
