// Go Nate — programa de compartilhar a tela com os amigos (Windows e Linux).
//
// O programa abre uma janela própria (WebView2 no Windows, Qt WebEngine no
// Linux) com a interface embutida, servida só para este PC em 127.0.0.1.
// Quem cria a sala roda também o servidor de sinalização e o liga aos amigos
// por servidores MQTT públicos (mqtt.go; túnel da Cloudflare de reserva). O vídeo vai
// direto de um PC para o outro via WebRTC (P2P).
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed web
var arquivosWeb embed.FS

const alfabeto = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func aleatorio(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = alfabeto[int(b[i])%len(alfabeto)]
	}
	return string(b)
}

type app struct {
	token      string
	sinal      *sinalizacao
	enderecoSn string // 127.0.0.1:porta do servidor de sinalização
	tunel      tunel
	portaLAN   int
	iceJSON    []byte
	atual      *atualizador
	enc        *encontro // nil = sem código permanente (chave ilegível)
	rede       *redeMQTT
	anf        *anfitriao    // nil = só pelo túnel
	plano      *segundoPlano // nil = sem janela

	expMu sync.Mutex // um abrir/fechar de cada vez (senão sobem dois túneis)

	mu       sync.Mutex
	via      string    // no modo internet: "mqtt" ou "tunel" (reserva da Cloudflare)
	semRede  time.Time // desde quando nenhum servidor MQTT responde
	modo     string    // "", "internet", "lan" (como os amigos chegam até este PC)
	endereco string    // parte do código antes da sala: "palavras-do-tunel" ou "192.168.1.8:8790"
	lan      *http.Server
	cancelar context.CancelFunc // interrompe uma abertura em andamento
	anunciou bool               // o ponto de encontro tem o endereço atual
	anuncio  time.Time          // última tentativa de anunciar
	reabrir  string             // modo que não abriu ao iniciar: continua tentando
	falhas   int                // tentativas seguidas sem conseguir abrir o túnel
	proxima  time.Time          // não tenta de novo antes disso
}

func ipsLocais() []string {
	var ips []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil && ipn.IP.IsPrivate() {
			ips = append(ips, ipn.IP.String())
		}
	}
	return ips
}

func responderJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (a *app) estadoHospedagem() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.modo == "" {
		return nil
	}
	h := map[string]any{"modo": a.modo, "endereco": a.endereco}
	if a.enc != nil && a.modo == "internet" && (a.via == "mqtt" || a.anunciou) {
		h["fixo"] = prefixoCodigo + a.enc.id
	}
	return h
}

// expor deixa as salas deste PC acessíveis aos amigos: pela internet (túnel
// rápido da Cloudflare) ou pela rede local (porta fixa). Vale para todas as salas.
func (a *app) expor(ctx context.Context, modo string, podeBaixar bool) (map[string]any, int, error) {
	a.expMu.Lock()
	defer a.expMu.Unlock()
	return a.exporTravado(ctx, modo, podeBaixar)
}

// exporTravado: chame com a.expMu travado.
func (a *app) exporTravado(ctx context.Context, modo string, podeBaixar bool) (map[string]any, int, error) {
	if h := a.estadoHospedagem(); h != nil {
		if h["modo"] == modo {
			return h, 200, nil
		}
		a.fecharTravado()
	}
	ctx, cancelar := context.WithCancel(ctx)
	defer cancelar()
	a.mu.Lock()
	a.cancelar = cancelar
	a.mu.Unlock()
	var endereco, via string
	switch modo {
	case "internet":
		if a.abrirMQTT(ctx) {
			endereco, via = prefixoCodigo+a.enc.id, "mqtt"
			break
		}
		log.Printf("nenhum servidor MQTT respondeu; usando o túnel da Cloudflare")
		via = "tunel"
		if acharCloudflared() == "" && !podeBaixar {
			return map[string]any{"precisaBaixar": true}, 409, nil
		}
		sub, err := a.tunel.iniciar(ctx, "http://"+a.enderecoSn)
		if err != nil {
			return nil, 502, err
		}
		endereco = sub
	case "lan":
		ips := ipsLocais()
		if len(ips) == 0 {
			return nil, 500, fmt.Errorf("este PC não está em nenhuma rede local")
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", a.portaLAN))
		if err != nil {
			return nil, 500, fmt.Errorf("não consegui abrir a porta %d: %v", a.portaLAN, err)
		}
		srv := &http.Server{Handler: a.sinal.handler(true), ReadHeaderTimeout: 10 * time.Second}
		go srv.Serve(ln)
		a.mu.Lock()
		a.lan = srv
		a.mu.Unlock()
		endereco = fmt.Sprintf("%s:%d", ips[0], a.portaLAN)
	default:
		return nil, 400, fmt.Errorf("modo inválido")
	}
	a.mu.Lock()
	a.modo, a.endereco, a.via = modo, endereco, via
	a.reabrir, a.falhas, a.proxima = "", 0, time.Time{}
	a.mu.Unlock()
	log.Printf("hospedando (%s %s): %s", modo, via, endereco)
	if via == "tunel" {
		a.anunciar(ctx, endereco)
	}
	return a.estadoHospedagem(), 200, nil
}

// abrirMQTT começa a atender pelos servidores públicos; false = nenhum respondeu.
func (a *app) abrirMQTT(ctx context.Context) bool {
	if a.anf == nil {
		return false
	}
	a.rede.conectar()
	a.anf.iniciar() // continua valendo com o túnel aberto, se a rede voltar
	return esperarAlgum(ctx, a.rede, 10*time.Second)
}

// anunciar conta ao ponto de encontro onde as salas estão agora ("" = fecharam).
func (a *app) anunciar(ctx context.Context, endereco string) {
	if a.enc == nil {
		return
	}
	err := a.enc.anunciar(ctx, endereco)
	if err != nil {
		log.Printf("código permanente: não consegui anunciar o endereço (%v)", err)
	}
	a.mu.Lock()
	a.anunciou, a.anuncio = err == nil && endereco != "", time.Now()
	a.mu.Unlock()
}

// adiar espaça as tentativas (30 s, 1, 2, 4… até 15 min): a Cloudflare limita
// quantos túneis um mesmo endereço abre em pouco tempo.
func (a *app) adiar() {
	a.mu.Lock()
	defer a.mu.Unlock()
	espera := min(30*time.Second<<min(a.falhas, 5), 15*time.Minute)
	a.falhas++
	a.proxima = time.Now().Add(espera)
}

// manterHospedagem reabre o túnel se ele cair e renova o anúncio.
func (a *app) manterHospedagem() {
	for {
		a.manterUmaVez()
		time.Sleep(15 * time.Second)
	}
}

func (a *app) manterUmaVez() {
	a.expMu.Lock()
	defer a.expMu.Unlock()
	ctx, cancelar := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancelar()
	a.mu.Lock()
	modo, endereco, anunciou, ultimo := a.modo, a.endereco, a.anunciou, a.anuncio
	reabrir, cedo := a.reabrir, time.Now().Before(a.proxima)
	if modo == "internet" && a.via == "mqtt" {
		if algumPronto(a.rede) {
			a.semRede = time.Time{}
		} else if a.semRede.IsZero() {
			a.semRede = time.Now()
		}
		if a.semRede.IsZero() || time.Since(a.semRede) < time.Minute || acharCloudflared() == "" {
			a.mu.Unlock()
			return
		}
	}
	a.cancelar = cancelar
	a.mu.Unlock()
	if modo == "" {
		if reabrir != "" && !cedo {
			if _, _, err := a.exporTravado(ctx, reabrir, false); err != nil {
				log.Printf("reabrindo as salas permanentes: %v (tento de novo)", err)
				a.adiar()
			}
		}
		return
	}
	if modo == "internet" && !a.tunel.ativo() {
		if cedo {
			return
		}
		log.Printf("sem caminho para os amigos; abrindo o túnel da Cloudflare")
		sub, err := a.tunel.iniciar(ctx, "http://"+a.enderecoSn)
		if err != nil {
			log.Printf("túnel: %v (tento de novo)", err)
			a.adiar()
			return
		}
		a.mu.Lock()
		a.endereco, a.via, a.falhas, a.proxima = sub, "tunel", 0, time.Time{}
		a.mu.Unlock()
		a.anunciar(ctx, sub)
		return
	}
	if desde := time.Since(ultimo); modo == "internet" && desde > intervaloAnuncio || (!anunciou && desde > time.Minute) {
		a.anunciar(ctx, endereco)
	}
}

func (a *app) pararHospedagem() {
	a.mu.Lock()
	a.reabrir = ""
	if a.cancelar != nil {
		a.cancelar() // não espera um túnel que ainda está abrindo
	}
	a.mu.Unlock()
	a.expMu.Lock()
	defer a.expMu.Unlock()
	a.fecharTravado()
}

// fecharTravado: chame com a.expMu travado.
func (a *app) fecharTravado() {
	a.tunel.parar()
	a.mu.Lock()
	lan, noTunel := a.lan, a.via == "tunel"
	a.via, a.semRede = "", time.Time{}
	a.lan, a.modo, a.endereco = nil, "", ""
	a.mu.Unlock()
	if noTunel {
		ctx, cancelar := context.WithTimeout(context.Background(), 3*time.Second)
		a.anunciar(ctx, "")
		cancelar()
	}
	if lan != nil {
		lan.Close()
	}
	a.sinal.derrubarExternos()
	if a.anf != nil {
		a.anf.parar()
	}
}

func lerJSON(r *http.Request, v any) {
	json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(v)
}

func lembrarAbertura(modo string) {
	c := carregarConfig()
	if c.AbrirSalas == modo {
		return
	}
	c.AbrirSalas = modo
	if err := salvarConfig(c); err != nil {
		log.Printf("não consegui salvar a configuração: %v", err)
	}
}

// api: só aceita pedidos da própria janela (token + Host 127.0.0.1),
// para que nenhum site aberto em outro navegador consiga mexer nas salas.
func (a *app) api(w http.ResponseWriter, r *http.Request, hostUI string) {
	if r.Host != hostUI || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-GT-Token")), []byte(a.token)) != 1 {
		http.Error(w, "proibido", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/audio/") {
		a.apiAudio(w, r)
		return
	}
	somenteLeitura := r.URL.Path == "/api/estado" || r.URL.Path == "/api/atualizacao" || r.URL.Path == "/api/config" || r.URL.Path == "/api/acesso"
	if !somenteLeitura && r.Method != "POST" {
		http.Error(w, "use POST", 405)
		return
	}
	switch r.URL.Path {
	case "/api/estado":
		responderJSON(w, 200, map[string]any{"versao": Versao, "sistema": runtime.GOOS,
			"hospedagem": a.estadoHospedagem(), "salas": a.sinal.listar(),
			"local":          "ws://" + a.enderecoSn + "/ws",
			"temCloudflared": acharCloudflared() != "", "pessoas": a.sinal.quantos(),
			"atualizacao": a.atual.resumo(), "ficaAberto": a.plano != nil && a.ficar()})
	case "/api/atualizacao":
		responderJSON(w, 200, a.atual.resumo())
	case "/api/verificar":
		ctx, cancelar := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancelar()
		a.atual.verificar(ctx)
		responderJSON(w, 200, a.atual.resumo())
	case "/api/atualizar":
		// baixa, confere o SHA256 e troca o binário; depois reabre o programa
		ctx, cancelar := context.WithTimeout(r.Context(), 15*time.Minute)
		defer cancelar()
		if err := a.atual.atualizar(ctx, destinoExtra); err != nil {
			responderJSON(w, 500, map[string]any{"erro": err.Error()})
			return
		}
		responderJSON(w, 200, map[string]any{"ok": true, "reiniciando": true})
		pedirReinicio()
	case "/api/config":
		if r.Method == "POST" {
			var pedido struct {
				Captura    string `json:"captura"`
				FecharTudo *bool  `json:"fecharTudo"`
			}
			lerJSON(r, &pedido)
			if pedido.FecharTudo == nil && !metodoValido(pedido.Captura) {
				responderJSON(w, 400, map[string]any{"erro": "método de captura desconhecido"})
				return
			}
			c := carregarConfig()
			if pedido.FecharTudo != nil {
				c.FecharTudo = *pedido.FecharTudo
			} else {
				c.Captura = pedido.Captura
			}
			if err := salvarConfig(c); err != nil {
				responderJSON(w, 500, map[string]any{"erro": "não consegui salvar: " + err.Error()})
				return
			}
		}
		c := carregarConfig()
		responderJSON(w, 200, map[string]any{"captura": c.Captura, "capturaEmUso": capturaUsada, "fecharTudo": c.FecharTudo,
			"metodos": metodosCaptura(), "precisaReabrir": c.Captura != capturaUsada})
	case "/api/mostrar": // o programa foi aberto de novo
		aberta := a.plano == nil || a.plano.aberta.Load()
		if !aberta {
			a.plano.mostrar()
		}
		responderJSON(w, 200, map[string]any{"goNate": true, "aberta": aberta})
	case "/api/encerrar":
		responderJSON(w, 200, map[string]any{"ok": true})
		if a.plano != nil {
			time.AfterFunc(300*time.Millisecond, a.plano.encerrar) // deixa a resposta chegar
		}
	case "/api/reiniciar":
		responderJSON(w, 200, map[string]any{"ok": true})
		pedirReinicio()
	case "/api/hospedar":
		var pedido struct {
			Modo   string `json:"modo"`
			Baixar bool   `json:"baixar"`
		}
		lerJSON(r, &pedido)
		ctx, cancelar := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancelar()
		res, st, err := a.expor(ctx, pedido.Modo, pedido.Baixar)
		if err != nil {
			responderJSON(w, st, map[string]any{"erro": err.Error()})
			return
		}
		if st == 200 {
			lembrarAbertura(pedido.Modo)
		}
		responderJSON(w, st, res)
	case "/api/acesso":
		a.apiAcesso(w, r)
	case "/api/provar":
		a.apiProvar(w, r)
	case "/api/parar":
		lembrarAbertura("")
		a.pararHospedagem()
		responderJSON(w, 200, map[string]any{"ok": true})
	case "/api/sala":
		var pedido struct {
			Nome       string `json:"nome"`
			Codigo     string `json:"codigo"`
			Permanente bool   `json:"permanente"`
		}
		lerJSON(r, &pedido)
		sl, err := a.sinal.criarSala(pedido.Nome, pedido.Codigo, pedido.Permanente)
		if err != nil {
			responderJSON(w, 400, map[string]any{"erro": err.Error()})
			return
		}
		responderJSON(w, 200, map[string]any{"codigo": sl.Codigo, "nome": sl.Nome, "permanente": sl.Permanente})
	case "/api/apagar":
		var pedido struct {
			Codigo string `json:"codigo"`
		}
		lerJSON(r, &pedido)
		if err := a.sinal.apagarSala(pedido.Codigo); err != nil {
			responderJSON(w, 404, map[string]any{"erro": err.Error()})
			return
		}
		responderJSON(w, 200, map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

func (a *app) verificarVersao() {
	if os.Getenv("GN_SEM_ATUALIZACAO") == "1" {
		return
	}
	ctx, cancelar := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelar()
	a.atual.verificar(ctx)
}

func configurarLog() {
	f, err := os.OpenFile(filepath.Join(pastaDados(), "go-nate.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}
}

func main() {
	semJanela := flag.Bool("sem-janela", false, "não abre a janela; só mostra o endereço (para testes)")
	portaUI := flag.Int("porta-ui", 0, "porta local da interface (0 = qualquer livre)")
	portaLAN := flag.Int("porta-lan", 8790, "porta usada no modo rede local")
	stun := flag.String("stun", "stun:stun.l.google.com:19302,stun:stun.cloudflare.com:3478", "servidores STUN, separados por vírgula")
	turn := flag.String("turn", os.Getenv("GT_TURN_URL"), "servidor TURN opcional (ex.: turn:meu.servidor:3478)")
	turnUser := flag.String("turn-usuario", os.Getenv("GT_TURN_USUARIO"), "usuário do TURN")
	turnSenha := flag.String("turn-senha", os.Getenv("GT_TURN_SENHA"), "senha do TURN")
	mostrarVersao := flag.Bool("versao", false, "mostra a versão")
	servidor := flag.Bool("servidor", false, "modo servidor, sem janela: deixa as salas fixas sempre disponíveis na rede local (porta -porta-lan)")
	comTunel := flag.Bool("tunel", false, "com -servidor: abre também o túnel da Cloudflare (internet)")
	arqSalas := flag.String("salas", filepath.Join(pastaConfig(), "salas.json"), "arquivo onde ficam as salas fixas")
	reiniciadoDe := flag.Int("reiniciado-de", 0, "uso interno: PID do processo anterior (ao reabrir depois de atualizar)")
	janelaDe := flag.String("janela-de", "", "uso interno: só abre a janela neste endereço")
	flag.Parse()
	if *mostrarVersao {
		fmt.Println("Go Nate", Versao)
		return
	}
	if *janelaDe != "" {
		if err := abrirJanelaDireta(*janelaDe, carregarConfig().Captura); err != nil {
			avisarErro(err.Error())
			os.Exit(1)
		}
		return
	}
	aguardarProcessoAnterior(*reiniciadoDe)
	comJanela := !*semJanela && !*servidor
	if comJanela && chamarAberta() {
		return
	}
	configurarLog()
	prepararProcesso()
	exe := caminhoExecutavel()
	limparVelhos(exe) // .old de uma atualização anterior
	capturaUsada = carregarConfig().Captura

	ice := []map[string]any{}
	for _, u := range strings.Split(*stun, ",") {
		if u = strings.TrimSpace(u); u != "" {
			ice = append(ice, map[string]any{"urls": u})
		}
	}
	if *turn != "" {
		ice = append(ice, map[string]any{"urls": strings.Split(*turn, ","), "username": *turnUser, "credential": *turnSenha})
	}
	iceJSON, _ := json.Marshal(map[string]any{"iceServers": ice})

	tk := make([]byte, 16)
	rand.Read(tk)
	var err error
	a := &app{token: hex.EncodeToString(tk), sinal: novaSinalizacao(*arqSalas), portaLAN: *portaLAN, iceJSON: iceJSON,
		atual: novoAtualizador(exe), rede: novaRedeMQTT()}
	if a.enc, err = novoEncontro(filepath.Join(pastaConfig(), "chave-salas.json"), servidorEncontro()); err != nil {
		log.Printf("código permanente desligado: %v", err)
		a.enc = nil
	} else {
		a.sinal.fixo, a.sinal.dono = prefixoCodigo+a.enc.id, a.enc.id
		a.anf = novoAnfitriao(a.rede, a.enc, "")
	}
	if comJanela {
		a.plano = novoSegundoPlano()
		a.sinal.aoPedir = a.pediuEntrada
	}
	if *servidor || os.Getenv("GN_SEM_ATUALIZACAO") == "1" {
		a.atual.mudar("desligada", "")
	} else {
		go a.verificarVersao() // sem internet fica quieto
	}

	// servidor de sinalização (só 127.0.0.1; o túnel repassa para cá)
	lnSn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	a.enderecoSn = lnSn.Addr().String()
	if a.anf != nil {
		a.anf.sinal = a.enderecoSn
	}
	go (&http.Server{Handler: a.sinal.handler(false), ReadHeaderTimeout: 10 * time.Second}).Serve(lnSn)
	if modo := carregarConfig().AbrirSalas; modo != "" && !*servidor && a.sinal.temPermanente() {
		a.reabrir = modo // as salas permanentes voltam a ficar acessíveis sem clicar em nada
	}
	go a.manterHospedagem()

	// interface (só 127.0.0.1). Tenta sempre a mesma porta: o perfil e as
	// escolhas guardadas pela página (localStorage) são por endereço, então
	// com porta sorteada a cada abertura eles se perderiam.
	var lnUI net.Listener
	if *portaUI == 0 {
		lnUI, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", portaUIPreferida))
	}
	if lnUI == nil {
		if lnUI, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *portaUI)); err != nil {
			log.Fatal(err)
		}
	}
	hostUI := lnUI.Addr().String()
	web, _ := fs.Sub(arquivosWeb, "web")
	estaticos := http.FileServer(http.FS(web))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { a.api(w, r, hostUI) })
	mux.HandleFunc("/pcm", func(w http.ResponseWriter, r *http.Request) { a.pcm(w, r, hostUI) })
	mux.HandleFunc("/sala-remota", func(w http.ResponseWriter, r *http.Request) { a.salaRemota(w, r, hostUI) })
	mux.HandleFunc("/config.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(a.iceJSON)
	})
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != hostUI {
			http.Error(w, "proibido", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		estaticos.ServeHTTP(w, r)
	}))
	go (&http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}).Serve(lnUI)

	url := fmt.Sprintf("http://%s/?t=%s", hostUI, a.token)
	log.Printf("Go Nate %s — interface em %s (sinalização em %s)", Versao, url, a.enderecoSn)
	if *servidor {
		rodarServidor(a, *comTunel)
		return
	}
	if *semJanela {
		fmt.Println(url)
		select {}
	}
	gravarInstancia(instancia{"http://" + hostUI, a.token})
	a.rodarJanelas(url)
	os.Remove(arquivoInstancia())
	a.pararHospedagem()
	if pedidoReinicio.Load() {
		log.Printf("reabrindo o programa")
		if err := reiniciarPrograma(exe); err != nil {
			log.Printf("não consegui reabrir: %v", err)
			avisarErro("O Go Nate foi atualizado, mas não consegui abrir de novo sozinho. Abra o programa outra vez. (" + err.Error() + ")")
		}
	}
}

// porta fixa da interface local (127.0.0.1); se estiver ocupada (outra
// instância aberta), usa uma livre qualquer.
const portaUIPreferida = 47890

// rodarServidor: sem janela, mantém as salas fixas abertas para os amigos
// (rede local e, com -tunel, internet). Bom para um PC que fica ligado.
func rodarServidor(a *app, comTunel bool) {
	if _, _, err := a.expor(context.Background(), "lan", false); err != nil {
		log.Fatalf("rede local: %v", err)
	}
	enderecos := []string{a.estadoHospedagem()["endereco"].(string)}
	if comTunel {
		a.mu.Lock() // a rede local continua aberta; o túnel é somado a ela
		lan := a.lan
		a.lan, a.modo = nil, ""
		a.mu.Unlock()
		if _, _, err := a.expor(context.Background(), "internet", true); err != nil {
			log.Printf("túnel: %v (seguindo só na rede local)", err)
		} else {
			enderecos = append(enderecos, a.estadoHospedagem()["endereco"].(string))
		}
		a.mu.Lock()
		a.lan = lan
		a.mu.Unlock()
	}
	salas := a.sinal.listar()
	if len(salas) == 0 {
		log.Printf("nenhuma sala fixa ainda: crie pelo programa (Salas fixas → Nova)")
	}
	if h := a.estadoHospedagem(); h["fixo"] != nil {
		enderecos = append(enderecos, h["fixo"].(string))
	}
	for _, sl := range salas {
		for _, e := range enderecos {
			log.Printf("sala fixa %q: código %s-%s", sl.Nome, e, sl.Codigo)
		}
	}
	select {}
}
