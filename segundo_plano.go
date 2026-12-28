// Fechar a janela não fecha as salas permanentes: o núcleo continua ligado, com um
// ícone perto do relógio, até a pessoa escolher Encerrar. Abrir o programa de novo
// chama o que já está ligado (instancia.json) em vez de subir um segundo.
package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/systray"
)

type segundoPlano struct {
	aberta  atomic.Bool   // a janela está aberta
	abrir   chan struct{} // pediram a janela de novo
	sair    chan struct{} // pediram para encerrar tudo
	umaVez  sync.Once
	bandeja sync.Once
}

func novoSegundoPlano() *segundoPlano {
	return &segundoPlano{abrir: make(chan struct{}, 1), sair: make(chan struct{})}
}

func (s *segundoPlano) mostrar() {
	select {
	case s.abrir <- struct{}{}:
	default:
	}
}

// encerrar fecha a janela (se houver) e termina o programa.
func (s *segundoPlano) encerrar() {
	s.umaVez.Do(func() { close(s.sair) })
	fecharJanela()
}

func (s *segundoPlano) saindo() bool {
	select {
	case <-s.sair:
		return true
	default:
		return false
	}
}

// ficar: há sala permanente aberta para os amigos e a pessoa não desligou a opção.
func (a *app) ficar() bool {
	c := carregarConfig()
	return c.AbrirSalas != "" && !c.FecharTudo && a.sinal.temPermanente()
}

// rodarJanelas abre a janela e, depois de fechada, espera abrirem de novo.
func (a *app) rodarJanelas(url string) {
	s := a.plano
	for {
		s.aberta.Store(true)
		err := abrirJanela(url, capturaUsada)
		s.aberta.Store(false)
		if s.saindo() || pedidoReinicio.Load() {
			return
		}
		if err != nil {
			log.Printf("janela: %v", err)
			avisarErro(err.Error())
			if !janelaChegouAAbrir(err) {
				return
			}
		}
		a.sinal.apagarTemporarias() // como antes: fechou a janela, a temporária acaba
		if !a.ficar() {
			return
		}
		log.Printf("janela fechada; as salas permanentes continuam abertas")
		s.bandeja.Do(func() { go a.mostrarBandeja() })
		select {
		case <-s.abrir:
			go a.verificarVersao()
		case <-s.sair:
			return
		}
	}
}

func (a *app) mostrarBandeja() {
	runtime.LockOSThread() // no Windows as mensagens do ícone são desta thread
	s := a.plano
	systray.SetOnTapped(s.mostrar)
	systray.Run(func() {
		systray.SetIcon(iconeBandeja)
		systray.SetTitle("Go Nate")
		systray.SetTooltip("Go Nate: salas permanentes abertas")
		abrir := systray.AddMenuItem("Abrir o Go Nate", "")
		sair := systray.AddMenuItem("Encerrar (fecha as salas)", "")
		go func() { // o menu só responde depois que esta função termina
			go avisar("As salas permanentes continuam abertas", "Para fechar de vez, use o ícone do Go Nate perto do relógio.")
			for {
				select {
				case <-abrir.ClickedCh:
					s.mostrar()
				case <-sair.ClickedCh:
					s.encerrar()
					return
				case <-s.sair:
					return
				}
			}
		}()
	}, nil)
}

// pediuEntrada avisa no sistema quando não há janela para mostrar o pedido.
func (a *app) pediuEntrada(nome, sala string) {
	if a.plano != nil && !a.plano.aberta.Load() {
		go avisar(nome+" quer entrar em “"+sala+"”", "Abra o Go Nate para aceitar ou recusar.")
	}
}

// ---------------- uma instância só ----------------

type instancia struct {
	URL   string `json:"url"` // http://127.0.0.1:porta
	Token string `json:"token"`
}

func arquivoInstancia() string { return filepath.Join(pastaConfig(), "instancia.json") }

func gravarInstancia(i instancia) {
	b, _ := json.Marshal(i)
	os.Remove(arquivoInstancia()) // garante a permissão mesmo se o arquivo já existia
	if err := os.WriteFile(arquivoInstancia(), b, 0o600); err != nil {
		log.Printf("instancia.json: %v", err)
	}
}

// chamarAberta pede a janela ao Go Nate que já está ligado; false = não há nenhum.
func chamarAberta() bool {
	b, err := os.ReadFile(arquivoInstancia())
	var i instancia
	if err != nil || json.Unmarshal(b, &i) != nil || !strings.HasPrefix(i.URL, "http://127.0.0.1:") {
		return false
	}
	liberarFoco()
	req, err := http.NewRequest("POST", i.URL+"/api/mostrar", nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-GT-Token", i.Token)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return false // o arquivo sobrou de um programa que caiu
	}
	defer resp.Body.Close()
	var r struct {
		GoNate bool `json:"goNate"`
		Aberta bool `json:"aberta"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&r) != nil || !r.GoNate {
		return false
	}
	if r.Aberta {
		focarJanela()
	}
	return true
}
