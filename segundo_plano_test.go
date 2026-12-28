package main

import (
	"os"
	"runtime"
	"testing"
	"time"
)

// O arquivo de uma instância que caiu não pode impedir o programa de abrir.
func TestInstanciaQueCaiu(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Setenv("AppData", t.TempDir())
	} else {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	}
	if chamarAberta() {
		t.Fatal("sem arquivo, não há nada aberto")
	}
	gravarInstancia(instancia{"http://127.0.0.1:1", "x"})
	if chamarAberta() {
		t.Fatal("ninguém atende nessa porta")
	}
}

// Ícone de verdade: só com GN_TESTAR_BANDEJA=1 (aparece na sessão).
func TestBandeja(t *testing.T) {
	if os.Getenv("GN_TESTAR_BANDEJA") == "" {
		t.Skip("GN_TESTAR_BANDEJA=1 para rodar")
	}
	a := &app{plano: novoSegundoPlano()}
	go a.mostrarBandeja()
	time.Sleep(3 * time.Second)
	focarJanela()
	a.plano.encerrar()
	if !a.plano.saindo() {
		t.Fatal("não encerrou")
	}
}
