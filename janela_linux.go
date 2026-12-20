package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// abrirJanela no Linux usa o "go-nate-janela": um programinha Qt WebEngine
// (o motor web que o próprio KDE usa, com WebRTC e captura de tela pelo
// portal xdg-desktop-portal). Sem ele, cai para um navegador Chromium em modo
// aplicativo (janela sem barra de endereço).
func abrirJanela(url string) error {
	if shell := acharJanelaQt(); shell != "" {
		cmd := exec.Command(shell, url)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		return cmd.Run()
	}
	log.Printf("go-nate-janela não encontrado; usando navegador em modo app")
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
		cmd := exec.Command(c[0], args...)
		return cmd.Run()
	}
	return errors.New("não achei o go-nate-janela nem um navegador Chromium. Rode ./build.sh")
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
