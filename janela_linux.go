package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
)

// metodosCaptura no Linux: a janela Qt WebEngine (Chromium) captura a tela
// pelo portal do sistema (xdg-desktop-portal + PipeWire, o seletor do KDE) ou
// direto pelo X11 (XWayland), com uma lista própria de telas e janelas.
func metodosCaptura() []metodoCaptura {
	return []metodoCaptura{
		{"auto", "Automático", "No Wayland usa o portal do sistema (seletor do KDE); numa sessão X11 usa o X11."},
		{"portal", "Portal do sistema (PipeWire)", "Abre o seletor de tela do KDE/GNOME. É o padrão no Wayland."},
		{"x11", "X11 direto (XWayland)", "A janela roda pelo XWayland e o Go Nate mostra a própria lista de telas e janelas. " +
			"Use se o seletor do sistema não abrir ou a tela chegar preta. No Wayland só enxerga janelas X11 " +
			"(jogos pelo Wine/Proton costumam ser) e as telas inteiras."},
	}
}

var (
	janelaMu  sync.Mutex
	janelaCmd *exec.Cmd
)

// abrirJanela no Linux usa o "go-nate-janela": um programinha Qt WebEngine
// (o motor web que o próprio KDE usa, com WebRTC e captura de tela pelo
// portal xdg-desktop-portal). Sem ele, cai para um navegador Chromium em modo
// aplicativo (janela sem barra de endereço) — só plano B.
func abrirJanela(url, captura string) error {
	if shell := acharJanelaQt(); shell != "" {
		cmd := exec.Command(shell, url)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		cmd.Env = append(os.Environ(), "GT_CAPTURA="+captura)
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		return rodarJanela(cmd)
	}
	log.Printf("go-nate-janela não encontrado; usando navegador em modo app (plano B)")
	perfil := filepath.Join(pastaDados(), "perfil-navegador")
	for _, c := range [][]string{
		{"flatpak", "run", "com.brave.Browser"},
		{"flatpak", "run", "org.chromium.Chromium"},
		{"flatpak", "run", "com.google.Chrome"},
		{"chromium-browser"}, {"chromium"}, {"google-chrome"}, {"brave-browser"},
	} {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		if c[0] == "flatpak" && exec.Command("flatpak", "info", c[2]).Run() != nil {
			continue
		}
		args := append(c[1:], "--app="+url, "--user-data-dir="+perfil, "--no-first-run", "--class=go-nate")
		if captura == "x11" {
			args = append(args, "--ozone-platform=x11")
		}
		return rodarJanela(exec.Command(c[0], args...))
	}
	return errors.New("não achei o go-nate-janela nem um navegador Chromium. Rode ./build.sh")
}

func rodarJanela(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	janelaMu.Lock()
	janelaCmd = cmd
	janelaMu.Unlock()
	err := cmd.Wait()
	janelaMu.Lock()
	janelaCmd = nil
	janelaMu.Unlock()
	if pedidoReinicio.Load() {
		return nil // fechada por nós para reabrir
	}
	return err
}

// fecharJanela fecha a janela (para reabrir o programa).
func fecharJanela() {
	janelaMu.Lock()
	cmd := janelaCmd
	janelaMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Signal(syscall.SIGTERM)
	}
}

// reiniciarPrograma troca este processo pela versão (nova) do programa, com
// os mesmos argumentos. O túnel e a rede local já foram fechados antes.
func reiniciarPrograma(exe string) error {
	if exe == "" {
		return errors.New("caminho do programa desconhecido")
	}
	return syscall.Exec(exe, append([]string{exe}, os.Args[1:]...), os.Environ())
}

func aguardarProcessoAnterior(pid int) {}

// destinoExtra: onde fica cada arquivo extra da release (a janela Qt fica
// onde o programa a encontra hoje, mesmo se for fora da pasta do núcleo).
func destinoExtra(nome string) string {
	if nome == "go-nate-janela" {
		return acharJanelaQt()
	}
	return ""
}

func acharJanelaQt() string {
	nomes := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			nomes = append(nomes, filepath.Join(filepath.Dir(r), "go-nate-janela"))
		}
		nomes = append(nomes, filepath.Join(dir, "go-nate-janela"))
	}
	if p, err := exec.LookPath("go-nate-janela"); err == nil {
		nomes = append(nomes, p)
	}
	for _, n := range nomes {
		if st, err := os.Stat(n); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return n
		}
	}
	return ""
}

func avisarErro(msg string) {
	if _, err := exec.LookPath("kdialog"); err == nil {
		exec.Command("kdialog", "--title", "Go Nate", "--error", msg).Run()
	}
}
