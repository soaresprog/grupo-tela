// Servidor de sinalização: troca as mensagens de conexão WebRTC entre as
// pessoas de cada sala e repassa o chat. O vídeo e o som NÃO passam por aqui
// (vão direto de PC para PC).
//
// Cada programa que hospeda roda o seu servidor, com várias salas:
//   - temporárias: somem alguns minutos depois que todo mundo sai;
//   - fixas: código fixo, continuam existindo sem ninguém dentro e ficam
//     gravadas em salas.json (sobrevivem a reinício do programa/PC).
//
// Quem entra se conecta pelo túnel ou pela rede local usando o código da sala.
//
// Identidade: cada aparelho gera um identificador próprio (uid) e guarda
// localmente, junto com nome, cor e foto. O IP não é usado para identificar
// ninguém (muda o tempo todo e várias pessoas podem dividir o mesmo).
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

const (
	maxPorSala      = 12
	maxMensagem     = 96 * 1024 // cabe a foto de perfil (até ~48 KB)
	maxFoto         = 64 * 1024
	maxChat         = 200 // mensagens guardadas por sala (só na memória)
	maxTextoChat    = 1000
	maxSalasTemp    = 50
	intervaloPing   = 20 * time.Second
	esperaSalaVazia = 3 * time.Minute // sala temporária vazia some depois disso
)

var (
	reCodigoSala = regexp.MustCompile(`^[A-Z0-9]{4,12}$`)
	reUID        = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
	reCor        = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	reFoto       = regexp.MustCompile(`^data:image/(jpeg|png|webp);base64,[A-Za-z0-9+/=]+$`)
)

type perfil struct {
	UID  string `json:"uid"`
	Nome string `json:"nome"`
	Cor  string `json:"cor"`
	Foto string `json:"foto,omitempty"`
}

// limpar valida o perfil que veio do aparelho da pessoa.
func (p *perfil) limpar() error {
	if !reUID.MatchString(p.UID) {
		return errors.New("identificador do aparelho inválido")
	}
	p.Nome = strings.Join(strings.Fields(p.Nome), " ")
	if p.Nome == "" {
		p.Nome = "Anônimo"
	}
	if utf8.RuneCountInString(p.Nome) > 32 {
		p.Nome = string([]rune(p.Nome)[:32])
	}
	if !reCor.MatchString(p.Cor) {
		p.Cor = "#9c9c9d"
	}
	if p.Foto != "" && (len(p.Foto) > maxFoto || !reFoto.MatchString(p.Foto)) {
		p.Foto = ""
	}
	return nil
}

type msgChat struct {
	ID    int    `json:"id"`
	De    int    `json:"de"`
	UID   string `json:"uid"`
	Nome  string `json:"nome"`
	Cor   string `json:"cor"`
	Texto string `json:"texto"`
	Hora  int64  `json:"hora"` // unix ms
}

type cliente struct {
	id      int
	chave   string // identidade provada do PC
	perfil  perfil
	estado  json.RawMessage
	envio   chan []byte
	conn    *websocket.Conn
	externo bool // veio pela internet/rede local (não é a janela deste PC)
	sala    *sala
}

type sala struct {
	Codigo     string            `json:"codigo"`
	Nome       string            `json:"nome"`
	Permanente bool              `json:"permanente"`
	CriadaEm   int64             `json:"criadaEm"`
	Acessos    map[string]acesso `json:"acessos,omitempty"` // identidade do PC -> decisão

	clientes   map[int]*cliente
	chat       []msgChat
	proxChat   int
	vaziaDesde time.Time
}

type resumoSala struct {
	Codigo     string   `json:"codigo"`
	Nome       string   `json:"nome"`
	Permanente bool     `json:"permanente"`
	Pessoas    int      `json:"pessoas"`
	Nomes      []string `json:"nomes"`
}

type sinalizacao struct {
	mu      sync.Mutex
	salas   map[string]*sala
	proxID  int
	pedidos map[*pedido]bool // esperando quem hospeda ou um adm aceitar
	aoPedir func(nome, sala string)
	dono    string // identidade deste PC
	arquivo string // salas.json (salas fixas)
	fixo    string // "gn-<identidade>": começo do código das salas deste PC
}

func pastaConfig() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = pastaDados()
	}
	d = filepath.Join(d, "go-nate")
	os.MkdirAll(d, 0o755)
	return d
}

func novaSinalizacao(arquivo string) *sinalizacao {
	s := &sinalizacao{salas: map[string]*sala{}, pedidos: map[*pedido]bool{}, arquivo: arquivo}
	s.carregar()
	go s.faxina()
	return s
}

// carregar lê as salas fixas gravadas no disco.
func (s *sinalizacao) carregar() {
	if s.arquivo == "" {
		return
	}
	b, err := os.ReadFile(s.arquivo)
	if err != nil {
		return
	}
	var lista []*sala
	if err := json.Unmarshal(b, &lista); err != nil {
		log.Printf("salas.json ilegível (%v); ignorando", err)
		return
	}
	for _, sl := range lista {
		if !reCodigoSala.MatchString(sl.Codigo) {
			continue
		}
		sl.Permanente = true
		sl.clientes = map[int]*cliente{}
		if sl.Acessos == nil {
			sl.Acessos = map[string]acesso{}
		}
		s.salas[sl.Codigo] = sl
	}
	log.Printf("%d sala(s) fixa(s) carregada(s) de %s", len(lista), s.arquivo)
}

// gravar salva as salas fixas (chame com s.mu travado). Grava num arquivo
// temporário e renomeia, para não corromper se o PC desligar no meio.
func (s *sinalizacao) gravar() error {
	if s.arquivo == "" {
		return nil
	}
	lista := []*sala{}
	for _, sl := range s.salas {
		if sl.Permanente {
			lista = append(lista, sl)
		}
	}
	sort.Slice(lista, func(i, j int) bool { return lista[i].CriadaEm < lista[j].CriadaEm })
	b, _ := json.MarshalIndent(lista, "", "  ")
	tmp := s.arquivo + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.arquivo)
}

// faxina apaga as salas temporárias que ficaram vazias.
func (s *sinalizacao) faxina() {
	for range time.Tick(30 * time.Second) {
		s.mu.Lock()
		for k, sl := range s.salas {
			if !sl.Permanente && len(sl.clientes) == 0 && !sl.vaziaDesde.IsZero() && time.Since(sl.vaziaDesde) > esperaSalaVazia {
				delete(s.salas, k)
				log.Printf("sala temporária %s sumiu (vazia)", k)
			}
		}
		s.mu.Unlock()
	}
}

func (s *sinalizacao) codigoLivre() string {
	for {
		c := aleatorio(6)
		if s.salas[c] == nil {
			return c
		}
	}
}

// criarSala cria uma sala nova. codigo vazio = sorteia um.
func (s *sinalizacao) criarSala(nome, codigo string, permanente bool) (*sala, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nome = strings.Join(strings.Fields(nome), " ")
	if utf8.RuneCountInString(nome) > 40 {
		nome = string([]rune(nome)[:40])
	}
	codigo = strings.ToUpper(strings.TrimSpace(codigo))
	if codigo == "" {
		codigo = s.codigoLivre()
	} else if !reCodigoSala.MatchString(codigo) {
		return nil, errors.New("o código precisa ter de 4 a 12 letras ou números, sem espaço")
	} else if s.salas[codigo] != nil {
		return nil, errors.New("já existe uma sala com esse código")
	}
	if !permanente {
		n := 0
		for _, sl := range s.salas {
			if !sl.Permanente {
				n++
			}
		}
		if n >= maxSalasTemp {
			return nil, errors.New("salas temporárias demais abertas")
		}
	}
	if nome == "" {
		if permanente {
			nome = "Sala " + codigo
		} else {
			nome = "Sala temporária"
		}
	}
	sl := &sala{Codigo: codigo, Nome: nome, Permanente: permanente, CriadaEm: time.Now().UnixMilli(),
		Acessos: map[string]acesso{}, clientes: map[int]*cliente{}, vaziaDesde: time.Now()}
	s.salas[codigo] = sl
	if permanente {
		if err := s.gravar(); err != nil {
			delete(s.salas, codigo)
			return nil, fmt.Errorf("não consegui gravar a sala fixa: %v", err)
		}
	}
	log.Printf("sala criada: %s (%q, fixa=%v)", codigo, nome, permanente)
	return sl, nil
}

// apagarSala fecha a sala (derruba quem estiver dentro) e, se for fixa, tira do arquivo.
func (s *sinalizacao) apagarSala(codigo string) error {
	s.mu.Lock()
	sl := s.salas[strings.ToUpper(codigo)]
	if sl == nil {
		s.mu.Unlock()
		return errors.New("sala não encontrada")
	}
	delete(s.salas, sl.Codigo)
	for p := range s.pedidos {
		if p.sala == sl {
			s.resolverPedido(p, errors.New("a sala foi apagada"))
		}
	}
	var err error
	if sl.Permanente {
		err = s.gravar()
	}
	cs := make([]*cliente, 0, len(sl.clientes))
	for _, c := range sl.clientes {
		cs = append(cs, c)
	}
	s.mu.Unlock()
	for _, c := range cs {
		c.conn.Close(websocket.StatusGoingAway, "sala fechada")
	}
	log.Printf("sala apagada: %s", sl.Codigo)
	return err
}

// apagarTemporarias encerra as salas temporárias.
func (s *sinalizacao) apagarTemporarias() {
	for _, r := range s.listar() {
		if !r.Permanente {
			s.apagarSala(r.Codigo)
		}
	}
}

// derrubarExternos desconecta quem veio de fora (ao parar de hospedar).
func (s *sinalizacao) derrubarExternos() {
	s.mu.Lock()
	var cs []*cliente
	for p := range s.pedidos {
		s.resolverPedido(p, errors.New("quem hospeda fechou as salas"))
	}
	for _, sl := range s.salas {
		for _, c := range sl.clientes {
			if c.externo {
				cs = append(cs, c)
			}
		}
	}
	s.mu.Unlock()
	for _, c := range cs {
		c.conn.Close(websocket.StatusGoingAway, "sala fechada")
	}
}

func (s *sinalizacao) listar() []resumoSala {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := []resumoSala{}
	for _, sl := range s.salas {
		rs := resumoSala{Codigo: sl.Codigo, Nome: sl.Nome, Permanente: sl.Permanente, Pessoas: len(sl.clientes), Nomes: []string{}}
		for _, c := range sl.clientes {
			rs.Nomes = append(rs.Nomes, c.perfil.Nome)
		}
		sort.Strings(rs.Nomes)
		r = append(r, rs)
	}
	sort.Slice(r, func(i, j int) bool {
		if r[i].Permanente != r[j].Permanente {
			return r[i].Permanente
		}
		return r[i].Nome < r[j].Nome
	})
	return r
}

func (s *sinalizacao) temPermanente() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sl := range s.salas {
		if sl.Permanente {
			return true
		}
	}
	return false
}

func (s *sinalizacao) quantos() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sl := range s.salas {
		n += len(sl.clientes)
	}
	return n
}

func (c *cliente) mandar(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case c.envio <- b:
	default: // fila cheia: cliente travado; o ping derruba a conexão
	}
}

type parInfo struct {
	ID     int             `json:"id"`
	Perfil perfil          `json:"perfil"`
	Estado json.RawMessage `json:"estado,omitempty"`
	Adm    bool            `json:"adm,omitempty"`
}

func (s *sinalizacao) entrar(codigo, chave string, p perfil, conn *websocket.Conn, externo bool) (*cliente, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sl := s.salas[codigo]
	if sl == nil {
		return nil, errors.New("sala não encontrada")
	}
	if e := sl.Acessos[chave].Estado; chave != s.dono && (e == acessoBloqueado || sl.Permanente && e != acessoLiberado) {
		return nil, errors.New("quem hospeda não liberou a sua entrada") // mudou de ideia no meio do caminho
	}
	// O mesmo aparelho entrando de novo (recarregou, caiu a rede): troca a
	// conexão antiga pela nova em vez de aparecer duas vezes.
	var antigo *cliente
	for _, o := range sl.clientes {
		if o.chave == chave { // pela chave: o uid todo mundo da sala vê e poderia copiar
			antigo = o
		}
	}
	if antigo == nil && len(sl.clientes) >= maxPorSala {
		return nil, fmt.Errorf("sala cheia (máximo %d pessoas)", maxPorSala)
	}
	if antigo != nil {
		s.sairTravado(antigo)
		go antigo.conn.Close(websocket.StatusPolicyViolation, "você entrou de novo em outra janela")
	}
	s.proxID++
	c := &cliente{id: s.proxID, chave: chave, perfil: p, envio: make(chan []byte, 512), conn: conn, externo: externo, sala: sl}
	pares := []parInfo{}
	for _, o := range sl.clientes {
		pares = append(pares, parInfo{o.id, o.perfil, o.estado, sl.adm(o.chave)})
		o.mandar(map[string]any{"t": "entrou", "id": c.id, "perfil": c.perfil, "adm": sl.adm(chave)})
	}
	sl.clientes[c.id] = c
	sl.vaziaDesde = time.Time{}
	info := map[string]any{"codigo": sl.Codigo, "nome": sl.Nome, "permanente": sl.Permanente, "adm": sl.adm(chave)}
	if sl.Permanente && s.fixo != "" {
		info["codigoFixo"] = s.fixo + "-" + sl.Codigo // quem entrou por um endereço temporário guarda este
	}
	c.mandar(map[string]any{"t": "bemvindo", "id": c.id, "pares": pares, "chat": sl.chat, "sala": info})
	if sl.adm(chave) {
		c.mandar(map[string]any{"t": "pedidos", "pedidos": s.pedidosDe(sl)})
	}
	log.Printf("sala %s: %q entrou (%d na sala)", sl.Codigo, p.Nome, len(sl.clientes))
	return c, nil
}

func (s *sinalizacao) sair(c *cliente) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sairTravado(c)
}

func (s *sinalizacao) sairTravado(c *cliente) {
	sl := c.sala
	if _, ok := sl.clientes[c.id]; !ok {
		return
	}
	delete(sl.clientes, c.id)
	for _, o := range sl.clientes {
		o.mandar(map[string]any{"t": "saiu", "id": c.id})
	}
	if len(sl.clientes) == 0 {
		sl.vaziaDesde = time.Now()
	}
	log.Printf("sala %s: %q saiu (%d na sala)", sl.Codigo, c.perfil.Nome, len(sl.clientes))
}

type msgCliente struct {
	T      string          `json:"t"`
	Para   int             `json:"para"`
	Dados  json.RawMessage `json:"dados"`
	Texto  string          `json:"texto"`
	Perfil *perfil         `json:"perfil"`
	Pub    []byte          `json:"pub"` // resposta do desafio (só no "ola")
	Ass    []byte          `json:"ass"`
	Acao   string          `json:"acao"` // decisão de um adm
	Pedido int             `json:"pedido"`
}

func (s *sinalizacao) tratar(c *cliente, m msgCliente) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sl := c.sala
	if sl.clientes[c.id] != c {
		return
	}
	switch m.T {
	case "decidir":
		s.decidirAdm(c, m.Acao, m.Pedido)
	case "sinal":
		if o := sl.clientes[m.Para]; o != nil {
			o.mandar(map[string]any{"t": "sinal", "de": c.id, "dados": m.Dados})
		}
	case "estado":
		c.estado = m.Dados
		for _, o := range sl.clientes {
			if o != c {
				o.mandar(map[string]any{"t": "estado", "de": c.id, "dados": m.Dados})
			}
		}
	case "perfil":
		if m.Perfil == nil {
			return
		}
		p := *m.Perfil
		p.UID = c.perfil.UID // o identificador não muda no meio da conexão
		if p.limpar() != nil {
			return
		}
		c.perfil = p
		for _, o := range sl.clientes {
			o.mandar(map[string]any{"t": "perfil", "de": c.id, "perfil": p})
		}
	case "chat":
		txt := strings.TrimSpace(strings.ToValidUTF8(m.Texto, ""))
		if txt == "" {
			return
		}
		if utf8.RuneCountInString(txt) > maxTextoChat {
			txt = string([]rune(txt)[:maxTextoChat])
		}
		sl.proxChat++
		msg := msgChat{ID: sl.proxChat, De: c.id, UID: c.perfil.UID, Nome: c.perfil.Nome, Cor: c.perfil.Cor,
			Texto: txt, Hora: time.Now().UnixMilli()}
		sl.chat = append(sl.chat, msg)
		if len(sl.chat) > maxChat {
			sl.chat = append([]msgChat(nil), sl.chat[len(sl.chat)-maxChat:]...)
		}
		for _, o := range sl.clientes {
			o.mandar(map[string]any{"t": "chat", "msg": msg})
		}
	}
}

func (s *sinalizacao) salaExiste(codigo string) bool {
	codigo = strings.ToUpper(strings.TrimSpace(codigo))
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.salas {
		if subtle.ConstantTimeCompare([]byte(k), []byte(codigo)) == 1 {
			return true
		}
	}
	return false
}

// handler expõe só o /ws (é isto que o túnel/rede local enxergam).
// externo = conexões que chegam por este handler vêm de outros PCs.
func (s *sinalizacao) handler(externo bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		// Pelo túnel a conexão chega de 127.0.0.1, mas o cloudflared marca com Cf-Ray.
		s.ws(w, r, externo || r.Header.Get(cabecalhoPonte) != "" || r.Header.Get("Cf-Ray") != "" || r.Header.Get("Cf-Connecting-Ip") != "")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "Go Nate: abra o programa e digite o código da sala.")
	})
	return mux
}

func (s *sinalizacao) ws(w http.ResponseWriter, r *http.Request, externo bool) {
	q := r.URL.Query()
	codigo := q.Get("sala")
	if codigo == "" {
		codigo = q.Get("senha") // códigos da versão 2.0
	}
	codigo = strings.ToUpper(strings.TrimSpace(codigo))
	if !s.salaExiste(codigo) {
		time.Sleep(500 * time.Millisecond) // atrasa quem tenta adivinhar
		http.Error(w, "sala não encontrada", http.StatusForbidden)
		return
	}

	// O código protege a sala. A origem é sempre o programa local de cada
	// pessoa (http://127.0.0.1:porta), então não dá para fixar uma origem.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxMensagem)
	ctx, cancelar := context.WithCancel(r.Context())
	defer cancelar()
	fechar := func(msg string) {
		b, _ := json.Marshal(map[string]any{"t": "erro", "msg": msg})
		conn.Write(ctx, websocket.MessageText, b)
		conn.Close(websocket.StatusPolicyViolation, "recusado")
	}

	// Um leitor só durante a conexão inteira: quem espera a aprovação também
	// precisa ser lido, para o ping funcionar e a desistência ser percebida.
	recebidas := make(chan []byte)
	go func() {
		defer cancelar()
		for {
			_, b, err := conn.Read(ctx)
			if err != nil {
				return
			}
			select {
			case recebidas <- b:
			case <-ctx.Done():
				return
			}
		}
	}()

	desafio := novoDesafio()
	b, _ := json.Marshal(map[string]any{"t": "desafio", "desafio": desafio, "anfitriao": s.dono})
	conn.Write(ctx, websocket.MessageText, b)

	// A primeira mensagem tem que ser o perfil ("ola"), com a resposta do desafio.
	select {
	case b = <-recebidas:
	case <-ctx.Done():
		conn.CloseNow()
		return
	case <-time.After(20 * time.Second):
		conn.CloseNow()
		return
	}
	var ola msgCliente
	if json.Unmarshal(b, &ola) != nil || ola.T != "ola" || ola.Perfil == nil {
		fechar("o programa está desatualizado; baixe a versão nova do Go Nate")
		return
	}
	p := *ola.Perfil
	if err := p.limpar(); err != nil {
		fechar(err.Error())
		return
	}
	chave := s.dono // a janela deste PC
	if externo {
		if chave, err = conferirProva(s.dono, codigo, desafio, ola.Pub, ola.Ass); err != nil {
			fechar(err.Error())
			return
		}
		ped, err := s.pedirEntrada(codigo, chave, p)
		if err == nil && ped != nil {
			err = s.esperarDecisao(ctx, conn, ped, recebidas)
		}
		if ctx.Err() != nil {
			conn.CloseNow()
			return
		}
		if err != nil {
			fechar(err.Error())
			return
		}
	}
	c, err := s.entrar(codigo, chave, p, conn, externo)
	if err != nil {
		fechar(err.Error())
		return
	}
	defer s.sair(c)

	go func() { // escritor
		ping := time.NewTicker(intervaloPing)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-c.envio:
				wctx, wc := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, b)
				wc()
				if err != nil {
					cancelar()
					return
				}
			case <-ping.C:
				pctx, pc := context.WithTimeout(ctx, 15*time.Second)
				err := conn.Ping(pctx)
				pc()
				if err != nil {
					cancelar()
					return
				}
			}
		}
	}()

	for {
		select {
		case b := <-recebidas:
			var m msgCliente
			if json.Unmarshal(b, &m) == nil {
				s.tratar(c, m)
			}
		case <-ctx.Done():
			conn.CloseNow()
			return
		}
	}
}

// esperarDecisao segura a conexão até quem hospeda aceitar ou recusar.
func (s *sinalizacao) esperarDecisao(ctx context.Context, conn *websocket.Conn, p *pedido, recebidas <-chan []byte) error {
	defer s.desistir(p)
	log.Printf("sala %s: %q (%s) quer entrar", p.sala.Codigo, p.perfil.Nome, p.chave)
	b, _ := json.Marshal(map[string]any{"t": "esperando", "nome": p.sala.Nome})
	conn.Write(ctx, websocket.MessageText, b)
	ping := time.NewTicker(intervaloPing)
	defer ping.Stop()
	limite := time.After(esperaPedido)
	for {
		select {
		case err := <-p.fim:
			return err
		case <-recebidas: // ainda não entrou: nada do que manda vale
		case <-ctx.Done():
			return ctx.Err()
		case <-limite:
			return errors.New("ninguém respondeu ao seu pedido; tente de novo mais tarde")
		case <-ping.C:
			pctx, pc := context.WithTimeout(ctx, 15*time.Second)
			err := conn.Ping(pctx)
			pc()
			if err != nil {
				return err
			}
		}
	}
}

// expulsar manda o motivo e fecha.
func (c *cliente) expulsar(msg string) {
	ctx, cancelar := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelar()
	b, _ := json.Marshal(map[string]any{"t": "erro", "msg": msg})
	c.conn.Write(ctx, websocket.MessageText, b)
	c.conn.Close(websocket.StatusPolicyViolation, "recusado")
}
