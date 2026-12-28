package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// metodosCaptura no Windows: o WebView2 (Chromium) captura pela Windows
// Graphics Capture (WGC, a moderna) ou pelos métodos antigos (DXGI para a
// tela inteira, GDI para janelas). Escolha feita por flags do Chromium
// passadas na variável WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS.
func metodosCaptura() []metodoCaptura {
	return []metodoCaptura{
		{"auto", "Automático", "Deixa o WebView2 (Edge) escolher. Normalmente usa a Windows Graphics Capture."},
		{"wgc", "Windows Graphics Capture", "Força a captura moderna do Windows 10/11 para telas e janelas. Boa com jogos e vídeo; pode desenhar uma borda amarela."},
		{"classico", "Clássico (DXGI / GDI)", "Desliga a Windows Graphics Capture: tela inteira pela duplicação do DXGI e janelas pelo GDI. " +
			"Use se a tela chegar preta, travar ou o seletor falhar. Janelas de jogos podem sair pretas neste modo."},
	}
}

func flagsCaptura(captura string) string {
	switch captura {
	case "wgc":
		return "--enable-features=AllowWgcScreenCapturer,AllowWgcWindowCapturer"
	case "classico":
		return "--disable-features=AllowWgcScreenCapturer,AllowWgcWindowCapturer"
	}
	return ""
}

var (
	janelaMu    sync.Mutex
	janelaAtual webview2.WebView
)

// abrirJanelaDireta abre a interface numa janela própria usando o WebView2
// (o motor do Edge que já vem no Windows 10/11). Bloqueia até fechar.
func abrirJanelaDireta(url, captura string) error {
	dados := filepath.Join(os.Getenv("LOCALAPPDATA"), "GoNate", "WebView2")
	if os.Getenv("LOCALAPPDATA") == "" {
		dados = filepath.Join(pastaDados(), "WebView2")
	}
	if f := flagsCaptura(captura); f != "" {
		extra := strings.TrimSpace(os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") + " " + f)
		os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", extra)
		log.Printf("captura %s: %s", captura, extra)
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  dados,
		WindowOptions: webview2.WindowOptions{
			Title: "Go Nate", Width: 1280, Height: 800, IconId: 1, Center: true,
		},
	})
	if w == nil {
		return errors.New("Não consegui abrir a janela. Instale o \"Microsoft Edge WebView2 Runtime\" " +
			"(grátis, site da Microsoft: go.microsoft.com/fwlink/p/?LinkId=2124703) e abra o Go Nate de novo.")
	}
	defer w.Destroy()
	w.SetSize(960, 600, webview2.HintMin)

	// Tela cheia: o WebView2 só põe o elemento do tamanho do próprio WebView;
	// quem tem de cobrir o monitor é a janela. A página avisa aqui (evento
	// fullscreenchange) e a janela entra/sai do modo sem bordas.
	tc := &telaCheiaWin{hwnd: uintptr(w.Window())}
	w.Bind("goNateTelaCheia", func(ligar bool) {
		w.Dispatch(func() { tc.mudar(ligar) })
	})
	janelaMu.Lock()
	janelaAtual = w
	janelaMu.Unlock()
	w.Navigate(url)
	w.Run()
	janelaMu.Lock()
	janelaAtual = nil
	janelaMu.Unlock()
	return nil
}

// fecharJanela fecha a janela (para reabrir o programa).
func fecharJanela() {
	janelaMu.Lock()
	w, filha := janelaAtual, janelaFilha
	janelaMu.Unlock()
	if filha != nil {
		filha.Process.Kill()
	}
	if w != nil {
		w.Dispatch(func() { w.Terminate() })
	}
}

// ---------------- tela cheia da janela Win32 ----------------

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtr   = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr   = user32.NewProc("SetWindowLongPtrW")
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement = user32.NewProc("SetWindowPlacement")
	procMonitorFromWindow  = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo     = user32.NewProc("GetMonitorInfoW")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procMessageBox         = user32.NewProc("MessageBoxW")
)

const (
	gwlStyle              = ^uintptr(15) // -16
	wsOverlappedWindow    = 0x00CF0000
	monitorDefaultNearest = 2
	swpNoSize             = 0x0001
	swpNoMove             = 0x0002
	swpNoZOrder           = 0x0004
	swpNoOwnerZOrder      = 0x0200
	swpFrameChanged       = 0x0020
)

type rect struct{ Left, Top, Right, Bottom int32 }

type windowPlacement struct {
	Length         uint32
	Flags          uint32
	ShowCmd        uint32
	MinPosition    [2]int32
	MaxPosition    [2]int32
	NormalPosition rect
}

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

type telaCheiaWin struct {
	hwnd    uintptr
	ligada  bool
	estilo  uintptr
	posicao windowPlacement
}

// mudar segue o jeito recomendado pela Microsoft (Raymond Chen, "How do I
// switch a window between normal and fullscreen?"): tira a borda, cobre o
// monitor inteiro e, ao sair, devolve a borda e a posição/maximizado de antes.
func (t *telaCheiaWin) mudar(ligar bool) {
	if t.hwnd == 0 || ligar == t.ligada {
		return
	}
	if ligar {
		t.estilo, _, _ = procGetWindowLongPtr.Call(t.hwnd, gwlStyle)
		t.posicao = windowPlacement{Length: uint32(unsafe.Sizeof(windowPlacement{}))}
		if r, _, _ := procGetWindowPlacement.Call(t.hwnd, uintptr(unsafe.Pointer(&t.posicao))); r == 0 {
			return
		}
		mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
		mon, _, _ := procMonitorFromWindow.Call(t.hwnd, monitorDefaultNearest)
		if r, _, _ := procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi))); r == 0 {
			return
		}
		procSetWindowLongPtr.Call(t.hwnd, gwlStyle, t.estilo&^wsOverlappedWindow)
		procSetWindowPos.Call(t.hwnd, 0, uintptr(mi.Monitor.Left), uintptr(mi.Monitor.Top),
			uintptr(mi.Monitor.Right-mi.Monitor.Left), uintptr(mi.Monitor.Bottom-mi.Monitor.Top),
			swpNoOwnerZOrder|swpFrameChanged)
		t.ligada = true
		return
	}
	procSetWindowLongPtr.Call(t.hwnd, gwlStyle, t.estilo|wsOverlappedWindow)
	procSetWindowPlacement.Call(t.hwnd, uintptr(unsafe.Pointer(&t.posicao)))
	procSetWindowPos.Call(t.hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged)
	t.ligada = false
}

// ---------------- reabrir o programa ----------------

// reiniciarPrograma abre a versão (nova) do .exe e este processo termina em
// seguida (o main() sai depois). O novo espera este fechar antes de abrir a
// janela, para não brigar pela pasta de dados do WebView2.
func reiniciarPrograma(exe string) error {
	if exe == "" {
		return errors.New("caminho do programa desconhecido")
	}
	args := []string{}
	for i := 1; i < len(os.Args); i++ { // não repete um -reiniciado-de antigo
		if a := os.Args[i]; a == "-reiniciado-de" || a == "--reiniciado-de" {
			i++
			continue
		} else if strings.HasPrefix(a, "-reiniciado-de=") || strings.HasPrefix(a, "--reiniciado-de=") {
			continue
		} else {
			args = append(args, a)
		}
	}
	args = append(args, "-reiniciado-de", strconv.Itoa(os.Getpid()))
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	// sai do "job object" que mata os filhos quando este processo fecha
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := cmd.Start(); err == nil {
		return nil
	}
	soltarFilhos()
	cmd = exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	return cmd.Start()
}

// aguardarProcessoAnterior: depois de reiniciar, espera o processo antigo
// terminar (até 15 s).
func aguardarProcessoAnterior(pid int) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	windows.WaitForSingleObject(h, 15000)
}

func destinoExtra(nome string) string { return "" }

func avisarErro(msg string) {
	t, _ := syscall.UTF16PtrFromString("Go Nate")
	m, _ := syscall.UTF16PtrFromString(msg)
	procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}
