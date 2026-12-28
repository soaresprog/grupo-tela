package main

import (
	_ "embed"
	"errors"
	"os/exec"
)

//go:embed icones/bandeja.png
var iconeBandeja []byte

// janelaChegouAAbrir: ela abriu e caiu (as salas continuam) ou nem existe?
func janelaChegouAAbrir(err error) bool {
	var e *exec.ExitError
	return errors.As(err, &e)
}

func avisar(titulo, texto string) {
	exec.Command("notify-send", "-a", "Go Nate", "-i", "go-nate", "--", titulo, texto).Run()
}

func liberarFoco() {}

func focarJanela() { avisar("O Go Nate já está aberto", "Procure a janela na barra de tarefas.") }

func abrirJanelaDireta(url, captura string) error { return abrirJanela(url, captura) }
