package main

// Configurações locais do programa (não dependem da página): ficam em
// config.json na pasta de configuração (Linux: ~/.config/go-nate,
// Windows: %AppData%\go-nate). Por enquanto: o método de captura de tela.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// metodoCaptura é uma forma de a janela capturar a tela. Cada sistema tem a
// sua lista (janela_linux.go / janela_windows.go); "auto" existe em todos.
type metodoCaptura struct {
	ID        string `json:"id"`
	Nome      string `json:"nome"`
	Descricao string `json:"descricao"`
}

type configLocal struct {
	Captura string `json:"captura,omitempty"`
	// como as salas deste PC foram abertas para os amigos ("internet" ou "lan");
	// com sala permanente, abrem de novo sozinhas ao iniciar. "Parar" limpa.
	AbrirSalas string `json:"abrirSalas,omitempty"`
	// fechar a janela encerra também as salas permanentes (segundo_plano.go)
	FecharTudo bool `json:"fecharTudo,omitempty"`
}

var (
	cfgMu        sync.Mutex
	cfgArquivo   = filepath.Join(pastaConfig(), "config.json")
	capturaUsada string // método com que a janela abriu (mudar exige reabrir)
)

func carregarConfig() configLocal {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	var c configLocal
	if b, err := os.ReadFile(cfgArquivo); err == nil {
		json.Unmarshal(b, &c)
	}
	if !metodoValido(c.Captura) {
		c.Captura = "auto"
	}
	return c
}

func salvarConfig(c configLocal) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := cfgArquivo + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, cfgArquivo)
}

func metodoValido(id string) bool {
	for _, m := range metodosCaptura() {
		if m.ID == id {
			return true
		}
	}
	return false
}

// ---------------- reabrir o programa ----------------
// Usado depois de atualizar e ao trocar o método de captura: fecha a janela,
// o main() vê o pedido e abre o programa de novo (reiniciarPrograma).

var pedidoReinicio atomic.Bool

func pedirReinicio() {
	pedidoReinicio.Store(true)
	go func() {
		time.Sleep(400 * time.Millisecond) // deixa a resposta chegar à página
		fecharJanela()
	}()
}
