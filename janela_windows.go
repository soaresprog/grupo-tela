package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

// abrirJanela abre a interface numa janela própria usando o WebView2
// (o motor do Edge que já vem no Windows 10/11). Bloqueia até fechar.
func abrirJanela(url string) error {
	dados := filepath.Join(os.Getenv("LOCALAPPDATA"), "GoNate", "WebView2")
	if os.Getenv("LOCALAPPDATA") == "" {
		dados = filepath.Join(pastaDados(), "WebView2")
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
	w.Navigate(url)
	w.Run()
	return nil
}

func avisarErro(msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	t, _ := syscall.UTF16PtrFromString("Go Nate")
	m, _ := syscall.UTF16PtrFromString(msg)
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}
