package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompararVersoes(t *testing.T) {
	casos := []struct {
		a, b string
		quer int
	}{
		{"3.1.0", "3.0.0", 1},
		{"3.0.0", "3.1.0", -1},
		{"3.1.0", "3.1.0", 0},
		{"v3.1.0", "3.1.0", 0},
		{"3.10.0", "3.9.9", 1}, // número, não texto
		{"3.0.10", "3.0.9", 1},
		{"4.0.0", "3.99.99", 1},
		{"3.1", "3.1.0", 0},
		{"3", "2.9.9", 1},
		{"3.1.0-beta.1", "3.1.0", -1}, // pré-versão perde para a final
		{"3.1.0", "3.1.0-rc.2", 1},
		{"3.1.0-beta.2", "3.1.0-beta.10", -1},
		{"3.1.0-alpha", "3.1.0-beta", -1},
		{"3.1.0-alpha", "3.1.0-alpha.1", -1},
		{"3.1.0-1", "3.1.0-alpha", -1}, // numérico vem antes de texto
		{"3.1.0+build5", "3.1.0", 0},   // metadados não contam
		{" 3.2.0 ", "3.1.9", 1},
	}
	for _, c := range casos {
		got, err := compararVersoes(c.a, c.b)
		if err != nil {
			t.Fatalf("compararVersoes(%q, %q): erro %v", c.a, c.b, err)
		}
		if got != c.quer {
			t.Errorf("compararVersoes(%q, %q) = %d, queria %d", c.a, c.b, got, c.quer)
		}
	}
	for _, ruim := range []string{"", "abc", "1.2.3.4", "1..2", "1.-2.3", "1.2.x", "3.1.0-"} {
		if _, err := compararVersoes(ruim, "1.0.0"); err == nil {
			t.Errorf("compararVersoes(%q) devia dar erro", ruim)
		}
	}
	if c, _ := compararVersoes(Versao, Versao); c != 0 {
		t.Errorf("Versao %q não compara com ela mesma", Versao)
	}
}

func TestConferirSHA256(t *testing.T) {
	dados := []byte("go nate versão nova")
	h := sha256.Sum256(dados)
	hx := hex.EncodeToString(h[:])
	if err := conferirSHA256(h[:], hx); err != nil {
		t.Fatalf("hash certo recusado: %v", err)
	}
	if err := conferirSHA256(h[:], strings.ToUpper(hx)); err != nil {
		t.Errorf("hash em maiúsculas recusado: %v", err)
	}
	if err := conferirSHA256(h[:], hx+"  GoNate.exe\n"); err != nil {
		t.Errorf("formato do sha256sum recusado: %v", err)
	}
	outro := sha256.Sum256([]byte("outra coisa"))
	if err := conferirSHA256(h[:], hex.EncodeToString(outro[:])); err != errHash {
		t.Errorf("hash errado aceito (err=%v)", err)
	}
	for _, ruim := range []string{"", "abc", strings.Repeat("z", 64), hx[:63]} {
		if err := conferirSHA256(h[:], ruim); err == nil {
			t.Errorf("hash inválido %q aceito", ruim)
		}
	}

	arq := filepath.Join(t.TempDir(), "bin")
	os.WriteFile(arq, dados, 0o644)
	if err := conferirArquivoSHA256(arq, hx); err != nil {
		t.Errorf("arquivo certo recusado: %v", err)
	}
	os.WriteFile(arq, append(dados, '!'), 0o644)
	if err := conferirArquivoSHA256(arq, hx); err != errHash {
		t.Errorf("arquivo alterado aceito (err=%v)", err)
	}
}

func TestTrocarArquivosDesfazNaFalha(t *testing.T) {
	d := t.TempDir()
	exe := filepath.Join(d, "go-nate")
	janela := filepath.Join(d, "go-nate-janela")
	os.WriteFile(exe, []byte("velho"), 0o755)
	os.WriteFile(janela, []byte("janela velha"), 0o755)
	novoExe := filepath.Join(d, "novo1")
	os.WriteFile(novoExe, []byte("novo"), 0o755)
	// o segundo arquivo novo não existe: a troca dele falha
	_, err := trocarArquivos([]troca{{novoExe, exe}, {filepath.Join(d, "nao-existe"), janela}})
	if err == nil {
		t.Fatal("devia falhar")
	}
	if b, _ := os.ReadFile(exe); string(b) != "velho" {
		t.Errorf("exe não foi restaurado: %q", b)
	}
	if b, _ := os.ReadFile(janela); string(b) != "janela velha" {
		t.Errorf("janela não foi restaurada: %q", b)
	}

	os.WriteFile(novoExe, []byte("novo"), 0o755)
	velhos, err := trocarArquivos([]troca{{novoExe, exe}})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "novo" {
		t.Errorf("exe não trocado: %q", b)
	}
	if len(velhos) != 1 || velhos[0] != exe+".old" {
		t.Errorf("velhos = %v", velhos)
	}
}

// Fluxo completo: latest.json num servidor de teste, baixa, confere e troca.
func TestAtualizarFluxo(t *testing.T) {
	novo := []byte("binario da versao 99")
	h := sha256.Sum256(novo)
	hashCerto := hex.EncodeToString(h[:])
	hashDaRelease := hashCerto

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			json.NewEncoder(w).Encode(infoRelease{Versao: "99.0.0", Notas: "teste", Arquivos: map[string]binariosPlataforma{
				plataforma(): {arquivoRelease: arquivoRelease{Nome: "bin", URL: srv.URL + "/bin", SHA256: hashDaRelease}},
			}})
		case "/bin":
			w.Write(novo)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("GN_ATUALIZACAO_URL", srv.URL+"/latest.json")

	d := t.TempDir()
	exe := filepath.Join(d, "go-nate")
	os.WriteFile(exe, []byte("versao atual"), 0o755)

	// hash errado: não troca nada
	hashDaRelease = strings.Repeat("0", 64)
	u := novoAtualizador(exe)
	u.verificar(context.Background())
	if u.resumo()["estado"] != "disponivel" {
		t.Fatalf("estado = %v", u.resumo())
	}
	if err := u.atualizar(context.Background(), nil); err != errHash {
		t.Fatalf("hash errado: err = %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "versao atual" {
		t.Fatalf("trocou mesmo com hash errado: %q", b)
	}
	if sobras, _ := filepath.Glob(filepath.Join(d, ".go-nate-atualizacao-*")); len(sobras) != 0 {
		t.Errorf("temporários sobrando: %v", sobras)
	}

	// hash certo: troca
	hashDaRelease = hashCerto
	u = novoAtualizador(exe)
	u.verificar(context.Background())
	if err := u.atualizar(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(novo) {
		t.Fatalf("binário não foi trocado: %q", b)
	}
	if u.resumo()["estado"] != "pronta" {
		t.Errorf("estado = %v", u.resumo())
	}
}

func TestVerificarSemInternetFicaQuieto(t *testing.T) {
	t.Setenv("GN_ATUALIZACAO_URL", "http://127.0.0.1:1/latest.json")
	u := novoAtualizador("")
	u.verificar(context.Background())
	r := u.resumo()
	if r["estado"] != "nenhuma" || r["erro"] != nil || r["nova"] != nil {
		t.Errorf("sem internet devia ficar quieto: %v", r)
	}
}
