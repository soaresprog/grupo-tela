// Caminho principal entre quem hospeda e quem entra numa sala pela internet:
// servidores MQTT públicos (grátis, sem conta, sem programa extra). Por eles só
// passa a sinalização e o chat; o vídeo e o som vão direto de PC para PC.
//
// O servidor de sinalização e a página continuam falando WebSocket: este arquivo
// só liga um ao outro. Quem hospeda escuta num tópico tirado da identidade do
// código; cada pessoa que entra abre um canal com um número sorteado.
//
// Segurança: o servidor público só vê bytes cifrados. O aperto de mão troca
// chaves X25519 descartáveis (cifradas com a chave que sai do código) e o
// anfitrião assina a troca com a chave dele, então nem outro amigo com o código
// consegue se passar por ele ou ler o canal dos outros.
package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Em ordem de preferência (o último descarta mensagens em rajada).
const servidoresMQTT = "ssl://broker.hivemq.com:8883,ssl://test.mosquitto.org:8886,ssl://broker.emqx.io:8883"

const (
	tamSID      = 16
	pctOla      = 1 // aperto de mão
	pctDados    = 2
	maxPedaco   = 16 * 1024
	juntarPor   = 40 * time.Millisecond // junta mensagens próximas num pacote só
	pingCanal   = 20 * time.Second
	silencioMax = 50 * time.Second
	maxCanais   = 64
	maxQuadro   = 4 << 20 // cabe a entrada numa sala cheia, com fotos e chat
)

// ---------------- servidores ----------------

// transporte é o que os canais precisam da rede (os testes usam um de mentira).
type transporte interface {
	quantos() int
	pronto(i int) bool
	publicar(i int, topico string, b []byte) error
	assinar(i int, topico string, f func([]byte)) error
	cancelar(i int, topico string)
}

type redeMQTT struct {
	mu        sync.Mutex
	enderecos []string
	clientes  []mqtt.Client
	assinados []map[string]mqtt.MessageHandler
}

func novaRedeMQTT() *redeMQTT {
	lista := os.Getenv("GN_MQTT")
	if lista == "" {
		lista = servidoresMQTT
	}
	r := &redeMQTT{}
	for _, u := range strings.Split(lista, ",") {
		if u = strings.TrimSpace(u); u != "" && u != "nenhum" {
			r.enderecos = append(r.enderecos, u)
		}
	}
	return r
}

// conectar liga nos servidores em segundo plano (só na primeira vez).
func (r *redeMQTT) conectar() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clientes != nil {
		return
	}
	for i, u := range r.enderecos {
		r.assinados = append(r.assinados, map[string]mqtt.MessageHandler{})
		o := mqtt.NewClientOptions().AddBroker(u).SetClientID("gn" + aleatorio(18)).
			SetConnectTimeout(8 * time.Second).SetConnectRetry(true).SetConnectRetryInterval(10 * time.Second).
			SetAutoReconnect(true).SetMaxReconnectInterval(30 * time.Second).SetKeepAlive(30 * time.Second)
		o.SetOnConnectHandler(func(c mqtt.Client) {
			r.mu.Lock()
			defer r.mu.Unlock()
			for t, h := range r.assinados[i] { // a sessão é nova: assina tudo de novo
				c.Subscribe(t, 1, h)
			}
			log.Printf("mqtt: ligado em %s", u)
		})
		o.SetConnectionLostHandler(func(_ mqtt.Client, err error) { log.Printf("mqtt: %s caiu (%v)", u, err) })
		c := mqtt.NewClient(o)
		r.clientes = append(r.clientes, c)
		c.Connect()
	}
}

func (r *redeMQTT) quantos() int { return len(r.enderecos) }

func (r *redeMQTT) cliente(i int) mqtt.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.clientes) {
		return nil
	}
	return r.clientes[i]
}

func (r *redeMQTT) pronto(i int) bool {
	c := r.cliente(i)
	return c != nil && c.IsConnectionOpen()
}

func esperarToken(t mqtt.Token) error {
	if !t.WaitTimeout(10 * time.Second) {
		return errors.New("o servidor não respondeu")
	}
	return t.Error()
}

func (r *redeMQTT) publicar(i int, topico string, b []byte) error {
	return esperarToken(r.cliente(i).Publish(topico, 1, false, b))
}

func (r *redeMQTT) assinar(i int, topico string, f func([]byte)) error {
	h := func(_ mqtt.Client, m mqtt.Message) { f(m.Payload()) }
	r.mu.Lock()
	r.assinados[i][topico] = h
	c := r.clientes[i]
	r.mu.Unlock()
	if !c.IsConnectionOpen() {
		return nil // assina ao conectar
	}
	return esperarToken(c.Subscribe(topico, 1, h))
}

func (r *redeMQTT) cancelar(i int, topico string) {
	r.mu.Lock()
	delete(r.assinados[i], topico)
	c := r.clientes[i]
	r.mu.Unlock()
	if c.IsConnectionOpen() {
		c.Unsubscribe(topico)
	}
}

func algumPronto(t transporte) bool {
	for i := range t.quantos() {
		if t.pronto(i) {
			return true
		}
	}
	return false
}

func esperarAlgum(ctx context.Context, t transporte, limite time.Duration) bool {
	ctx, cancelar := context.WithTimeout(ctx, limite)
	defer cancelar()
	for t.quantos() > 0 {
		if algumPronto(t) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return false
}

// ---------------- canal cifrado ----------------

// canal é uma conexão confiável por cima do MQTT. O conteúdo é uma sequência de
// quadros [tamanho uint32][tipo][dados], cortada em pacotes numerados. Pacote
// repetido é ignorado; se faltar um, o canal fecha e a página reconecta.
type canal struct {
	mandar  func([]byte) error
	tx, rx  cipher.AEAD
	entrada chan []byte
	fila    chan []byte
	fim     chan struct{}
	umaVez  sync.Once
	saiu    chan struct{} // o escritor terminou

	nRx uint64
	buf []byte
}

const (
	qMensagem = 0
	qPing     = 1
	qFechar   = 2 // código (2 bytes) + motivo
)

type fechado struct {
	codigo websocket.StatusCode
	motivo string
}

func (f fechado) Error() string { return "fechado: " + f.motivo }

func novoCanal(mandar func([]byte) error, tx, rx cipher.AEAD) *canal {
	return &canal{mandar: mandar, tx: tx, rx: rx, entrada: make(chan []byte, 512), fila: make(chan []byte, 512),
		fim: make(chan struct{}), saiu: make(chan struct{})}
}

func (c *canal) encerrar() { c.umaVez.Do(func() { close(c.fim) }) }

// receber entrega um pacote que chegou da rede (não bloqueia).
func (c *canal) receber(b []byte) {
	select {
	case c.entrada <- b:
	default:
		c.encerrar()
	}
}

func quadro(tipo byte, dados []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(dados)+1))
	return append(append(b, tipo), dados...)
}

func (c *canal) escrever(tipo byte, dados []byte) error {
	select {
	case c.fila <- quadro(tipo, dados):
		return nil
	case <-c.fim:
		return errors.New("canal fechado")
	}
}

// fechar avisa o outro lado e encerra depois de esvaziar a fila.
func (c *canal) fechar(codigo websocket.StatusCode, motivo string) {
	if c.escrever(qFechar, append(binary.BigEndian.AppendUint16(nil, uint16(codigo)), motivo...)) == nil {
		select {
		case <-c.saiu:
		case <-time.After(3 * time.Second):
		}
	}
	c.encerrar()
}

func nonceDe(n uint64) []byte { return binary.BigEndian.AppendUint64(make([]byte, 4, 12), n) }

func (c *canal) escritor() {
	defer close(c.saiu)
	ping := time.NewTicker(pingCanal)
	defer ping.Stop()
	var n uint64
	for {
		var b []byte
		select {
		case <-c.fim:
			return
		case <-ping.C:
			b = quadro(qPing, nil)
		case b = <-c.fila:
		}
		ultimo := len(b) > 4 && b[4] == qFechar
		espera := time.After(juntarPor)
	juntar:
		for !ultimo && len(b) < maxPedaco {
			select {
			case m := <-c.fila:
				b, ultimo = append(b, m...), m[4] == qFechar
			case <-espera:
				break juntar
			}
		}
		for len(b) > 0 {
			k := min(len(b), maxPedaco)
			num := binary.BigEndian.AppendUint64(nil, n)
			if err := c.mandar(c.tx.Seal(num, nonceDe(n), b[:k], nil)); err != nil {
				c.encerrar()
				return
			}
			n, b = n+1, b[k:]
		}
		if ultimo {
			return
		}
	}
}

// ler devolve a próxima mensagem; o erro é do tipo fechado se o outro lado fechou.
func (c *canal) ler() ([]byte, error) {
	for {
		if len(c.buf) >= 4 {
			tam := int(binary.BigEndian.Uint32(c.buf))
			if tam < 1 || tam > maxQuadro {
				return nil, errors.New("quadro inválido")
			}
			if len(c.buf) >= 4+tam {
				q := c.buf[4 : 4+tam]
				c.buf = c.buf[4+tam:]
				switch {
				case q[0] == qMensagem:
					return q[1:], nil
				case q[0] == qFechar && len(q) >= 3:
					return nil, fechado{websocket.StatusCode(binary.BigEndian.Uint16(q[1:])), string(q[3:])}
				}
				continue
			}
		}
		var p []byte
		select {
		case p = <-c.entrada:
		case <-c.fim:
			return nil, errors.New("canal fechado")
		case <-time.After(silencioMax):
			return nil, errors.New("o outro lado parou de responder")
		}
		if len(p) < 8 {
			continue
		}
		n := binary.BigEndian.Uint64(p)
		if n < c.nRx {
			continue // repetido
		}
		claro, err := c.rx.Open(nil, nonceDe(n), p[8:], nil)
		if err != nil {
			continue // lixo de outra pessoa no tópico
		}
		if n > c.nRx {
			return nil, errors.New("uma mensagem se perdeu no caminho")
		}
		c.nRx++
		c.buf = append(c.buf[:len(c.buf):len(c.buf)], claro...)
	}
}

// ligar repassa as mensagens entre o WebSocket local e o canal até um fechar.
func (c *canal) ligar(ws *websocket.Conn) {
	ctx, cancelar := context.WithCancel(context.Background())
	defer cancelar()
	ws.SetReadLimit(maxQuadro)
	pronto := make(chan struct{})
	go func() { // WebSocket -> canal
		defer close(pronto)
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				codigo, motivo := websocket.StatusGoingAway, ""
				var ce websocket.CloseError
				if errors.As(err, &ce) {
					codigo, motivo = ce.Code, ce.Reason
				}
				c.fechar(codigo, motivo)
				return
			}
			if c.escrever(qMensagem, b) != nil {
				return
			}
		}
	}()
	for {
		b, err := c.ler()
		if err == nil {
			err = ws.Write(ctx, websocket.MessageText, b)
		}
		if err != nil {
			var f fechado
			if !errors.As(err, &f) || f.codigo < 1000 || f.codigo == websocket.StatusNoStatusRcvd || f.codigo == websocket.StatusAbnormalClosure {
				f = fechado{websocket.StatusTryAgainLater, ""} // a página tenta de novo
			}
			ws.Close(f.codigo, f.motivo)
			c.encerrar()
			<-pronto
			return
		}
	}
}

// ---------------- aperto de mão ----------------

func topicoAnfitriao(id string) string { return "gonate/" + topicoDe(id) + "/h" }
func topicoCanal(id string, sid []byte) string {
	return "gonate/" + topicoDe(id) + "/" + hex.EncodeToString(sid)
}

func cifrarOla(id string, sid, claro []byte) []byte {
	g := cifraDe(id)
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	return g.Seal(nonce, nonce, claro, sid)
}

func abrirOla(id string, sid, b []byte) ([]byte, error) {
	g := cifraDe(id)
	if len(b) < g.NonceSize() {
		return nil, errors.New("curto")
	}
	return g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], sid)
}

func textoAssinado(sid, pubV, pubA []byte) []byte {
	return append(append(append([]byte("go-nate canal "), sid...), pubV...), pubA...)
}

func chaveCanal(direcao string, segredo, sid, pubV, pubA []byte) cipher.AEAD {
	h := sha256.New()
	for _, b := range [][]byte{[]byte("go-nate " + direcao), segredo, sid, pubV, pubA} {
		h.Write(b)
	}
	bl, _ := aes.NewCipher(h.Sum(nil))
	g, _ := cipher.NewGCM(bl)
	return g
}

// ---------------- quem hospeda ----------------

type anfitriao struct {
	rede   transporte
	enc    *encontro
	sinal  string // endereço do servidor de sinalização local
	mu     sync.Mutex
	canais map[string]*canalAnfitriao
	ativo  bool
	espera sync.WaitGroup
}

type canalAnfitriao struct {
	*canal
	resposta []byte
	comecou  bool
}

func novoAnfitriao(rede transporte, enc *encontro, sinal string) *anfitriao {
	return &anfitriao{rede: rede, enc: enc, sinal: sinal, canais: map[string]*canalAnfitriao{}}
}

func (a *anfitriao) iniciar() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ativo {
		return
	}
	a.ativo = true
	for i := range a.rede.quantos() {
		go func() {
			if err := a.rede.assinar(i, topicoAnfitriao(a.enc.id), func(b []byte) { a.chegou(i, b) }); err != nil {
				log.Printf("mqtt: não consegui escutar (%v)", err)
			}
		}()
	}
}

// parar deixa de atender e espera os canais avisarem quem estava dentro.
func (a *anfitriao) parar() {
	a.mu.Lock()
	ativo := a.ativo
	a.ativo = false
	a.mu.Unlock()
	if !ativo {
		return
	}
	for i := range a.rede.quantos() {
		a.rede.cancelar(i, topicoAnfitriao(a.enc.id))
	}
	fim := make(chan struct{})
	go func() { a.espera.Wait(); close(fim) }()
	select {
	case <-fim:
	case <-time.After(4 * time.Second):
	}
}

func (a *anfitriao) chegou(i int, b []byte) {
	if len(b) < tamSID+1 {
		return
	}
	sid, tipo, corpo := b[:tamSID], b[tamSID], b[tamSID+1:]
	nome := string(sid)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ativo {
		return
	}
	c := a.canais[nome]
	topico := topicoCanal(a.enc.id, sid)
	switch tipo {
	case pctDados:
		if c == nil {
			return
		}
		c.receber(corpo)
		if !c.comecou {
			c.comecou = true
			a.espera.Add(1)
			go a.atender(nome, c)
		}
	case pctOla:
		if c != nil {
			go a.rede.publicar(i, topico, c.resposta)
			return
		}
		claro, err := abrirOla(a.enc.id, sid, corpo)
		if err != nil || len(claro) != 32 || len(a.canais) >= maxCanais {
			return
		}
		pubV, err := ecdh.X25519().NewPublicKey(claro)
		if err != nil {
			return
		}
		minha, _ := ecdh.X25519().GenerateKey(rand.Reader)
		segredo, err := minha.ECDH(pubV)
		if err != nil {
			return
		}
		pubA := minha.PublicKey().Bytes()
		ola := append(append([]byte{}, pubA...), a.enc.chave.Public().(ed25519.PublicKey)...)
		ola = append(ola, ed25519.Sign(a.enc.chave, textoAssinado(sid, claro, pubA))...)
		c = &canalAnfitriao{resposta: append([]byte{pctOla}, cifrarOla(a.enc.id, sid, ola)...)}
		c.canal = novoCanal(func(p []byte) error { return a.rede.publicar(i, topico, append([]byte{pctDados}, p...)) },
			chaveCanal("anfitriao", segredo, sid, claro, pubA), chaveCanal("visitante", segredo, sid, claro, pubA))
		a.canais[nome] = c
		time.AfterFunc(30*time.Second, func() { // aperto de mão que não virou conexão
			a.mu.Lock()
			defer a.mu.Unlock()
			if !c.comecou {
				delete(a.canais, nome)
			}
		})
		go a.rede.publicar(i, topico, c.resposta)
	}
}

// atender liga o canal ao servidor de sinalização deste PC. A primeira mensagem
// do visitante é o código da sala.
func (a *anfitriao) atender(nome string, c *canalAnfitriao) {
	defer a.espera.Done()
	defer func() {
		a.mu.Lock()
		delete(a.canais, nome)
		a.mu.Unlock()
	}()
	go c.escritor()
	defer c.encerrar()
	sala, err := c.ler()
	if err != nil {
		return
	}
	ctx, cancelar := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelar()
	ws, resp, err := websocket.Dial(ctx, "ws://"+a.sinal+"/ws?sala="+url.QueryEscape(string(sala)),
		&websocket.DialOptions{HTTPHeader: http.Header{cabecalhoPonte: {"1"}}})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusForbidden {
			c.fechar(codSalaFechada, "essa sala não existe mais")
		} else {
			c.fechar(websocket.StatusTryAgainLater, "")
		}
		return
	}
	c.ligar(ws)
}

// marca as conexões que vêm de outros PCs pela ponte MQTT
const cabecalhoPonte = "X-Go-Nate-Ponte"

// código de fechamento do WebSocket: não adianta tentar de novo agora
const codSalaFechada websocket.StatusCode = 4404

// ---------------- quem entra ----------------

var errSemServidor = errors.New("nenhum servidor de encontro respondeu (sem internet?)")

type visita struct {
	*canal
	largar func()
}

// visitar abre um canal até o anfitrião. Chama em todos os servidores, com uma
// pequena vantagem para os primeiros da lista; fica com o primeiro que responder.
func visitar(ctx context.Context, rede transporte, id string) (*visita, error) {
	type resposta struct {
		i   int
		sid []byte
		b   []byte
	}
	minha, _ := ecdh.X25519().GenerateKey(rand.Reader)
	pubV := minha.PublicKey().Bytes()
	respostas := make(chan resposta, 32)
	var mu sync.Mutex
	destino := map[int]*canal{} // depois do aperto de mão os dados vão para cá
	chamados := map[int][]byte{}
	largar := func(menos int) {
		for i, sid := range chamados {
			if i != menos {
				go rede.cancelar(i, topicoCanal(id, sid))
			}
		}
	}
	inicio := time.Now()
	var primeira time.Time
	tique := time.NewTicker(100 * time.Millisecond)
	defer tique.Stop()
	for {
		for i := range rede.quantos() {
			if chamados[i] != nil || !rede.pronto(i) || time.Since(inicio) < time.Duration(i)*700*time.Millisecond {
				continue
			}
			sid := make([]byte, tamSID)
			rand.Read(sid)
			chamados[i] = sid
			if primeira.IsZero() {
				primeira = time.Now()
			}
			go func() {
				err := rede.assinar(i, topicoCanal(id, sid), func(b []byte) {
					if len(b) < 1 {
						return
					}
					if b[0] == pctOla {
						select {
						case respostas <- resposta{i, sid, b[1:]}:
						default:
						}
						return
					}
					mu.Lock()
					c := destino[i]
					mu.Unlock()
					if c != nil {
						c.receber(b[1:])
					}
				})
				if err == nil {
					rede.publicar(i, topicoAnfitriao(id), append(append(append([]byte{}, sid...), pctOla), cifrarOla(id, sid, pubV)...))
				}
			}()
		}
		select {
		case <-ctx.Done():
			largar(-1)
			return nil, ctx.Err()
		case r := <-respostas:
			claro, err := abrirOla(id, r.sid, r.b)
			if err != nil || len(claro) != 32+ed25519.PublicKeySize+ed25519.SignatureSize {
				continue
			}
			pubA, dono, ass := claro[:32], ed25519.PublicKey(claro[32:64]), claro[64:]
			if identidadeDe(dono) != id || !ed25519.Verify(dono, textoAssinado(r.sid, pubV, pubA), ass) {
				continue // alguém tentando se passar pelo anfitrião
			}
			pub, err := ecdh.X25519().NewPublicKey(pubA)
			if err != nil {
				continue
			}
			segredo, err := minha.ECDH(pub)
			if err != nil {
				continue
			}
			c := novoCanal(func(p []byte) error {
				return rede.publicar(r.i, topicoAnfitriao(id), append(append(append([]byte{}, r.sid...), pctDados), p...))
			}, chaveCanal("visitante", segredo, r.sid, pubV, pubA), chaveCanal("anfitriao", segredo, r.sid, pubV, pubA))
			mu.Lock()
			destino[r.i] = c
			mu.Unlock()
			largar(r.i)
			go c.escritor()
			return &visita{c, func() { c.encerrar(); rede.cancelar(r.i, topicoCanal(id, r.sid)) }}, nil
		case <-tique.C:
			if primeira.IsZero() && time.Since(inicio) > 10*time.Second {
				return nil, errSemServidor
			}
			if !primeira.IsZero() && time.Since(primeira) > 7*time.Second {
				largar(-1)
				return nil, errFechada
			}
		}
	}
}

// salaRemota liga a janela (WebSocket local) à sala de um amigo:
//
//	/sala-remota?id=<identidade>&sala=CODIGO     código gn-… (MQTT; túnel de reserva)
//	/sala-remota?tunel=<palavras>&sala=CODIGO    código de um anfitrião com versão antiga
func (a *app) salaRemota(w http.ResponseWriter, r *http.Request, hostUI string) {
	q := r.URL.Query()
	id, sub, sala := q.Get("id"), q.Get("tunel"), q.Get("sala")
	if r.Host != hostUI || subtle.ConstantTimeCompare([]byte(q.Get("t")), []byte(a.token)) != 1 ||
		!reCodigoSala.MatchString(sala) || (sub != "" && !reSubTunel.MatchString(sub)) || (sub == "" && !reIdentidade.MatchString(id)) {
		http.Error(w, "proibido", http.StatusForbidden)
		return
	}
	if sub != "" {
		pontePeloTunel(w, r, sub, sala)
		return
	}
	a.rede.conectar()
	v, err := visitar(r.Context(), a.rede, id)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		// reserva: o anfitrião pode estar atendendo pelo túnel da Cloudflare
		if end, err2 := resolver(r.Context(), servidorEncontro(), id); err2 == nil && reSubTunel.MatchString(end) {
			pontePeloTunel(w, r, end, sala)
			return
		}
	}
	ws, errWS := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{hostUI}})
	if errWS != nil {
		if v != nil {
			v.largar()
		}
		return
	}
	if err != nil {
		log.Printf("sala remota: %v", err)
		ws.Close(codSalaFechada, err.Error())
		return
	}
	defer v.largar()
	if v.escrever(qMensagem, []byte(sala)) != nil {
		ws.Close(websocket.StatusTryAgainLater, "")
		return
	}
	v.ligar(ws)
}
