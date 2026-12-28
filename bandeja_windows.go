package main

import (
	_ "embed"
	"log"
	"os/exec"
	"syscall"
	"unsafe"
)

//go:embed icones/bandeja.ico
var iconeBandeja []byte

var (
	procFindWindow      = user32.NewProc("FindWindowW")
	procIsIconic        = user32.NewProc("IsIconic")
	procShowWindow      = user32.NewProc("ShowWindow")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
	procAllowForeground = user32.NewProc("AllowSetForegroundWindow")
	jaAbriu             bool
	janelaFilha         *exec.Cmd // da segunda vez em diante (janelaMu)
)

// abrirJanela: a primeira vez é neste processo. As seguintes são num processo
// próprio (-janela-de): o WebView2 não foi feito para abrir e fechar várias vezes no mesmo.
func abrirJanela(url, captura string) error {
	if !jaAbriu {
		jaAbriu = true
		return abrirJanelaDireta(url, captura)
	}
	cmd := exec.Command(caminhoExecutavel(), "-janela-de", url)
	if err := cmd.Start(); err != nil {
		return err
	}
	janelaMu.Lock()
	janelaFilha = cmd
	janelaMu.Unlock()
	err := cmd.Wait()
	janelaMu.Lock()
	janelaFilha = nil
	janelaMu.Unlock()
	if err != nil {
		log.Printf("janela: %v", err) // ela mesma já mostrou o motivo
	}
	return nil
}

func janelaChegouAAbrir(error) bool { return false }

func avisar(titulo, texto string) {} // o Windows pede um instalador para mostrar avisos

// liberarFoco deixa o programa que já está ligado pôr a janela na frente.
func liberarFoco() { procAllowForeground.Call(^uintptr(0)) }

func focarJanela() {
	t, _ := syscall.UTF16PtrFromString("Go Nate")
	h, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(t)))
	if h == 0 {
		return
	}
	if min, _, _ := procIsIconic.Call(h); min != 0 {
		procShowWindow.Call(h, 9) // SW_RESTORE
	}
	procSetForeground.Call(h)
}
