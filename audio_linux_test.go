package main

// Testa a captura de áudio de um app só: toca um tom (440 Hz) com o pw-play
// fingindo ser o app "TesteTomGT" e um silêncio como outro app; a captura do
// "TesteTomGT" precisa receber som. Rode com: go test -run Captura -v
import (
	"encoding/binary"
	"io"
	"math"
	"os"
	"os/exec"
	"testing"
	"time"
)

func tocarTom(t *testing.T, app string, amp float64) *exec.Cmd {
	t.Helper()
	f, _ := os.CreateTemp("", "gt-tom-*.raw")
	buf := make([]byte, 48000*2*2*20) // 20 s
	for i := 0; i < 48000*20; i++ {
		v := int16(amp * 32767 * math.Sin(2*math.Pi*440*float64(i)/48000))
		binary.LittleEndian.PutUint16(buf[i*4:], uint16(v))
		binary.LittleEndian.PutUint16(buf[i*4+2:], uint16(v))
	}
	f.Write(buf)
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })
	cmd := exec.Command("pw-play", "--raw", "--rate", "48000", "--channels", "2", "--format", "s16", "--target", "0",
		"-P", `{ application.name = "`+app+`" node.name = "`+app+`" }`, f.Name())
	if err := cmd.Start(); err != nil {
		t.Skip("sem pw-play:", err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return cmd
}

func TestCapturaDeUmAppSo(t *testing.T) {
	if !audioPorAppDisponivel() {
		t.Skip("sem PipeWire")
	}
	tocarTom(t, "TesteTomGT", 0.5)
	tocarTom(t, "TesteSilencioGT", 0)
	time.Sleep(800 * time.Millisecond)

	apps, err := listarAppsAudio(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	achou := false
	for _, a := range apps {
		t.Logf("app: %+v", a)
		if a.ID == "app:TesteTomGT" {
			achou = true
		}
	}
	if !achou {
		t.Fatal("o app de teste não apareceu na lista")
	}

	pico := func(id string) float64 {
		f, err := abrirCapturaApp(id)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		buf := make([]byte, bytesBlocoAudio)
		max := 0.0
		fim := time.Now().Add(2500 * time.Millisecond)
		for time.Now().Before(fim) {
			if _, err := io.ReadFull(f, buf); err != nil {
				break
			}
			for i := 0; i+1 < len(buf); i += 2 {
				v := math.Abs(float64(int16(binary.LittleEndian.Uint16(buf[i:]))) / 32768)
				if v > max {
					max = v
				}
			}
		}
		return max
	}
	if p := pico("app:TesteTomGT"); p < 0.1 {
		t.Fatalf("captura do app com som veio quase muda (pico %.3f)", p)
	} else {
		t.Logf("pico do app com tom: %.3f", p)
	}
	if p := pico("app:TesteSilencioGT"); p > 0.01 {
		t.Fatalf("captura do app mudo pegou som de outro app (pico %.3f)", p)
	} else {
		t.Logf("pico do app mudo: %.3f (não vazou som de outros apps)", p)
	}
}
