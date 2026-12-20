package main

import (
	"os/exec"
	"syscall"
)

// esconderJanela no Linux: garante que o cloudflared morre junto com o programa.
func esconderJanela(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

func prepararProcesso() {}
