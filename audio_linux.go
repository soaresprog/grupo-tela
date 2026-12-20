package main

// Áudio de um app só no Linux, pelo PipeWire:
//   - pw-dump lista os fluxos de som que estão tocando (Stream/Output/Audio);
//   - pw-record cria uma entrada de gravação NÃO ligada a nada (--target 0);
//   - pw-link liga só as saídas do app escolhido nessa entrada. O app continua
//     tocando normal nas caixas de som; a gente só "escuta junto".
// Um laço refaz as ligações a cada segundo (players criam fluxos novos ao
// trocar de música/aba). Quando o pw-record morre, as ligações somem sozinhas.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type pwObjeto struct {
	ID   int    `json:"id"`
	Tipo string `json:"type"`
	Info struct {
		Estado string            `json:"state"`
		Props  map[string]any    `json:"props"`
	} `json:"info"`
}

func (o pwObjeto) prop(k string) string {
	switch v := o.Info.Props[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

func pwDump() ([]pwObjeto, error) {
	out, err := exec.Command("pw-dump", "--no-colors").Output()
	if err != nil {
		return nil, fmt.Errorf("não consegui ler o PipeWire (pw-dump): %v", err)
	}
	var objs []pwObjeto
	if err := json.Unmarshal(out, &objs); err != nil {
		return nil, err
	}
	return objs, nil
}

// paiDe lê o processo pai em /proc/PID/stat.
func paiDe(pid int) int {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	campos := strings.Fields(s[i+1:])
	if len(campos) < 2 {
		return 0
	}
	p, _ := strconv.Atoi(campos[1])
	return p
}

func descendenteDe(pid, raiz int) bool {
	for i := 0; i < 32 && pid > 1; i++ {
		if pid == raiz {
			return true
		}
		pid = paiDe(pid)
	}
	return false
}

// nomeApp: nome amigável do app que é dono do fluxo de som.
func nomeApp(o pwObjeto) string {
	n := o.prop("application.name")
	bin := strings.ToLower(o.prop("application.process.binary"))
	conhecidos := map[string]string{"spotify": "Spotify", "firefox": "Firefox", "brave": "Brave", "chrome": "Google Chrome",
		"chromium": "Chromium", "vlc": "VLC", "mpv": "mpv", "discord": "Discord", "elisa": "Elisa", "strawberry": "Strawberry"}
	for k, v := range conhecidos {
		if strings.Contains(bin, k) {
			return v
		}
	}
	if n == "" || strings.EqualFold(n, "WEBRTC VoiceEngine") {
		if bin != "" {
			return o.prop("application.process.binary")
		}
		return "Aplicativo " + strconv.Itoa(o.ID)
	}
	return n
}

// fluxosDeSaida devolve os fluxos de som tocando, menos os do próprio Go Nate.
func fluxosDeSaida(objs []pwObjeto, meuPID int) []pwObjeto {
	var r []pwObjeto
	for _, o := range objs {
		if o.Tipo != "PipeWire:Interface:Node" || o.prop("media.class") != "Stream/Output/Audio" {
			continue
		}
		pid, _ := strconv.Atoi(o.prop("application.process.id"))
		bin := strings.ToLower(o.prop("application.process.binary"))
		if (pid > 0 && descendenteDe(pid, meuPID)) || strings.Contains(bin, "go-nate") || strings.Contains(bin, "qtwebengine") {
			continue
		}
		if strings.HasPrefix(o.prop("node.name"), "go-nate") {
			continue
		}
		r = append(r, o)
	}
	return r
}

func audioPorAppDisponivel() bool {
	for _, p := range []string{"pw-dump", "pw-record", "pw-link"} {
		if _, err := exec.LookPath(p); err != nil {
			return false
		}
	}
	return true
}

func listarAppsAudio(meuPID int) ([]appAudio, error) {
	objs, err := pwDump()
	if err != nil {
		return nil, err
	}
	por := map[string]*appAudio{}
	for _, o := range fluxosDeSaida(objs, meuPID) {
		nome := nomeApp(o)
		a := por[nome]
		if a == nil {
			a = &appAudio{ID: "app:" + nome, Nome: nome}
			por[nome] = a
		}
		if o.Info.Estado == "running" {
			a.Tocando = true
		}
		if d := o.prop("media.name"); d != "" && a.Detalhe == "" && !strings.EqualFold(d, nome) &&
			!strings.EqualFold(d, "playback") && !strings.EqualFold(d, "playStream") && !strings.HasPrefix(d, "audio stream") {
			a.Detalhe = d
		}
	}
	lista := make([]appAudio, 0, len(por))
	for _, a := range por {
		lista = append(lista, *a)
	}
	sort.Slice(lista, func(i, j int) bool {
		if lista[i].Tocando != lista[j].Tocando {
			return lista[i].Tocando
		}
		return strings.ToLower(lista[i].Nome) < strings.ToLower(lista[j].Nome)
	})
	return lista, nil
}

func appDaJanela(hwnd uintptr) (string, error) {
	return "", errors.New("no Linux o sistema não diz qual programa é dono da janela escolhida")
}

var numCaptura atomic.Int64

type capturaLinux struct {
	cmd    *exec.Cmd
	saida  io.ReadCloser
	nome   string
	alvo   string // nome amigável do app
	fim    chan struct{}
	fechar sync.Once
}

func abrirCapturaApp(id string) (fonteAudio, error) {
	alvo, ok := strings.CutPrefix(id, "app:")
	if !ok || alvo == "" {
		return nil, errors.New("aplicativo inválido")
	}
	if !audioPorAppDisponivel() {
		return nil, errors.New("faltam as ferramentas do PipeWire (pw-record, pw-link)")
	}
	nome := fmt.Sprintf("go-nate-captura-%d-%d", os.Getpid(), numCaptura.Add(1))
	props := fmt.Sprintf(`{ node.name = "%s" node.description = "Go Nate: %s" node.autoconnect = false `+
		`media.role = "Music" stream.dont-remix = true }`, nome, strings.ReplaceAll(alvo, `"`, ""))
	cmd := exec.Command("pw-record", "--target", "0", "--raw", "--rate", "48000", "--channels", "2",
		"--format", "s16", "--latency", "20ms", "-P", props, "-")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	saida, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("não consegui iniciar o pw-record: %v", err)
	}
	c := &capturaLinux{cmd: cmd, saida: saida, nome: nome, alvo: alvo, fim: make(chan struct{})}
	go func() { cmd.Wait(); c.Close() }()
	go c.ligar()
	return c, nil
}

func (c *capturaLinux) Read(p []byte) (int, error) { return c.saida.Read(p) }

func (c *capturaLinux) Close() error {
	c.fechar.Do(func() {
		close(c.fim)
		if c.cmd.Process != nil {
			c.cmd.Process.Kill()
		}
	})
	return nil
}

// ligar mantém as saídas do app ligadas na entrada do pw-record.
func (c *capturaLinux) ligar() {
	feitas := map[[2]int]bool{}
	for {
		c.ligarUmaVez(feitas)
		select {
		case <-c.fim:
			return
		case <-time.After(time.Second):
		}
	}
}

func (c *capturaLinux) ligarUmaVez(feitas map[[2]int]bool) {
	objs, err := pwDump()
	if err != nil {
		return
	}
	meuNo := -1
	alvos := map[int]bool{}
	for _, o := range fluxosDeSaida(objs, os.Getpid()) {
		if nomeApp(o) == c.alvo {
			alvos[o.ID] = true
		}
	}
	for _, o := range objs {
		if o.Tipo == "PipeWire:Interface:Node" && o.prop("node.name") == c.nome {
			meuNo = o.ID
		}
	}
	if meuNo < 0 {
		return
	}
	entradas := map[string]int{} // canal -> porta
	type porta struct {
		id    int
		canal string
	}
	var saidas []porta
	existentes := map[[2]int]bool{}
	for _, o := range objs {
		switch o.Tipo {
		case "PipeWire:Interface:Port":
			no, _ := strconv.Atoi(o.prop("node.id"))
			dir, canal := o.prop("port.direction"), o.prop("audio.channel")
			if no == meuNo && dir == "in" {
				entradas[canal] = o.ID
			} else if alvos[no] && dir == "out" && o.prop("port.monitor") != "true" {
				saidas = append(saidas, porta{o.ID, canal})
			}
		case "PipeWire:Interface:Link":
			de, _ := strconv.Atoi(o.prop("link.output.port"))
			para, _ := strconv.Atoi(o.prop("link.input.port"))
			existentes[[2]int{de, para}] = true
		}
	}
	for _, s := range saidas {
		var destinos []int
		switch s.canal {
		case "FL", "FR":
			if p, ok := entradas[s.canal]; ok {
				destinos = append(destinos, p)
			}
		case "FC", "MONO", "":
			for _, k := range []string{"FL", "FR"} {
				if p, ok := entradas[k]; ok {
					destinos = append(destinos, p)
				}
			}
		case "RL", "SL":
			if p, ok := entradas["FL"]; ok {
				destinos = append(destinos, p)
			}
		case "RR", "SR":
			if p, ok := entradas["FR"]; ok {
				destinos = append(destinos, p)
			}
		}
		for _, d := range destinos {
			k := [2]int{s.id, d}
			if existentes[k] {
				continue
			}
			if err := exec.Command("pw-link", strconv.Itoa(s.id), strconv.Itoa(d)).Run(); err == nil {
				feitas[k] = true
			}
		}
	}
}
