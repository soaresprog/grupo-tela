package main

// Atualização automática pelo GitHub Releases (sem servidor próprio, sem conta
// e sem assinatura de código).
//
// Quem publica roda scripts/publicar.sh: ele gera os binários, o SHA256 de
// cada um e um latest.json, e cria a release com o gh. O programa lê
//   https://github.com/soaresprog/grupo-tela/releases/latest/download/latest.json
// em segundo plano ao abrir. Se a versão de lá for maior que Versao, a
// interface mostra o aviso "Atualizar agora". A atualização baixa o binário
// da plataforma para um arquivo temporário (na mesma pasta do programa),
// confere o SHA256 contra o latest.json e só então troca o arquivo:
//   - Linux: renomeia por cima e reinicia (exec).
//   - Windows: o .exe em uso não pode ser apagado, mas pode ser renomeado:
//     GoNate.exe -> GoNate.exe.old, o novo vai para GoNate.exe, o programa
//     reinicia e apaga o .old na inicialização seguinte.
// Se qualquer troca falhar, os arquivos antigos voltam para o lugar.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Versao do programa. Ao publicar, suba este número (versão semântica X.Y.Z):
// o scripts/publicar.sh lê daqui.
const Versao = "3.2.1"

// endereço fixo do latest.json da release mais recente (o GitHub redireciona
// para o arquivo anexado à última release publicada).
const urlLatestPadrao = "https://github.com/soaresprog/grupo-tela/releases/latest/download/latest.json"

func urlLatest() string {
	if u := os.Getenv("GN_ATUALIZACAO_URL"); u != "" { // para testes
		return u
	}
	return urlLatestPadrao
}

// plataforma no formato usado no latest.json: "linux-amd64", "windows-amd64".
func plataforma() string { return runtime.GOOS + "-" + runtime.GOARCH }

// arquivoRelease: um arquivo baixável de uma release.
type arquivoRelease struct {
	Nome   string `json:"nome"`   // nome do arquivo ao lado do programa (extras) ou do anexo
	URL    string `json:"url"`    // link de download (anexo da release)
	SHA256 string `json:"sha256"` // hash em hexadecimal
}

// binariosPlataforma: o executável principal da plataforma e, opcionalmente,
// arquivos extras que ficam na mesma pasta (no Linux, a janela Qt).
type binariosPlataforma struct {
	arquivoRelease
	Extras []arquivoRelease `json:"extras,omitempty"`
}

// infoRelease é o conteúdo do latest.json.
type infoRelease struct {
	Versao   string                        `json:"versao"`
	Notas    string                        `json:"notas"`
	Data     string                        `json:"data"`
	Arquivos map[string]binariosPlataforma `json:"arquivos"`
}

// ---------------- versões semânticas ----------------

type versaoSem struct {
	partes [3]int
	pre    string // "beta.1" em 1.2.0-beta.1 (vazio = versão final)
}

func lerVersao(s string) (versaoSem, error) {
	var v versaoSem
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexByte(s, '+'); i >= 0 { // metadados de build não contam
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre = s[i+1:]
		s = s[:i]
		if v.pre == "" {
			return v, fmt.Errorf("versão inválida")
		}
	}
	nums := strings.Split(s, ".")
	if len(nums) == 0 || len(nums) > 3 {
		return v, fmt.Errorf("versão inválida: %q", s)
	}
	for i, n := range nums {
		x, err := strconv.Atoi(n)
		if err != nil || x < 0 || n == "" {
			return v, fmt.Errorf("versão inválida: %q", s)
		}
		v.partes[i] = x
	}
	return v, nil
}

// compararPre segue a regra do semver: identificadores numéricos comparam
// como número, os outros como texto, e o mais curto perde no empate.
func compararPre(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" { // versão final é maior que qualquer pré-versão
		return 1
	}
	if b == "" {
		return -1
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		case ea == nil:
			return -1
		case eb == nil:
			return 1
		default:
			if c := strings.Compare(pa[i], pb[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	}
	return 0
}

// compararVersoes devolve -1 se a < b, 0 se iguais e 1 se a > b.
func compararVersoes(a, b string) (int, error) {
	va, err := lerVersao(a)
	if err != nil {
		return 0, err
	}
	vb, err := lerVersao(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 3; i++ {
		if va.partes[i] != vb.partes[i] {
			if va.partes[i] < vb.partes[i] {
				return -1, nil
			}
			return 1, nil
		}
	}
	return compararPre(va.pre, vb.pre), nil
}

// ---------------- conferência de hash ----------------

var errHash = errors.New("o arquivo baixado não confere com o SHA256 da release")

func normalizarHash(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if i := strings.IndexAny(h, " \t"); i >= 0 { // aceita a saída do sha256sum ("hash  nome")
		h = h[:i]
	}
	return h
}

// conferirSHA256 compara o hash (hex) já calculado com o esperado.
func conferirSHA256(calculado []byte, esperado string) error {
	esp := normalizarHash(esperado)
	if len(esp) != 64 {
		return fmt.Errorf("SHA256 da release inválido: %q", esperado)
	}
	if _, err := hex.DecodeString(esp); err != nil {
		return fmt.Errorf("SHA256 da release inválido: %q", esperado)
	}
	if hex.EncodeToString(calculado) != esp {
		return errHash
	}
	return nil
}

// conferirArquivoSHA256 calcula o SHA256 de um arquivo e compara.
func conferirArquivoSHA256(caminho, esperado string) error {
	f, err := os.Open(caminho)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	return conferirSHA256(h.Sum(nil), esperado)
}

// ---------------- estado da atualização (para a interface) ----------------

type atualizador struct {
	mu      sync.Mutex
	estado  string // "verificando", "nenhuma", "disponivel", "baixando", "pronta", "erro", "desligada"
	release *infoRelease
	erro    string
	exe     string // caminho do executável em uso (resolvido no início)
	cliente *http.Client
}

func novoAtualizador(exe string) *atualizador {
	return &atualizador{estado: "verificando", exe: exe, cliente: &http.Client{Timeout: 20 * time.Second}}
}

func (u *atualizador) resumo() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	r := map[string]any{"atual": Versao, "estado": u.estado}
	if u.release != nil && (u.estado == "disponivel" || u.estado == "baixando" || u.estado == "pronta" || u.estado == "erro") {
		r["nova"] = map[string]any{"versao": strings.TrimPrefix(u.release.Versao, "v"), "notas": u.release.Notas, "data": u.release.Data}
	}
	if u.erro != "" {
		r["erro"] = u.erro
	}
	return r
}

func (u *atualizador) mudar(estado, erro string) {
	u.mu.Lock()
	u.estado, u.erro = estado, erro
	u.mu.Unlock()
}

// buscarLatest baixa e valida o latest.json.
func (u *atualizador) buscarLatest(ctx context.Context) (*infoRelease, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", urlLatest(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GoNate/"+Versao)
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := u.cliente.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("latest.json: HTTP %d", resp.StatusCode)
	}
	var info infoRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return nil, fmt.Errorf("latest.json inválido: %v", err)
	}
	if _, err := lerVersao(info.Versao); err != nil {
		return nil, err
	}
	return &info, nil
}

// verificar roda em segundo plano ao abrir. Sem internet (ou sem release
// publicada ainda) só registra no log e fica quieto.
func (u *atualizador) verificar(ctx context.Context) {
	info, err := u.buscarLatest(ctx)
	if err != nil {
		log.Printf("atualização: não deu para verificar (%v)", err)
		u.mudar("nenhuma", "")
		return
	}
	c, _ := compararVersoes(info.Versao, Versao)
	bin, temBinario := info.Arquivos[plataforma()]
	u.mu.Lock()
	defer u.mu.Unlock()
	u.erro = ""
	if c <= 0 {
		u.estado = "nenhuma"
		return
	}
	if !temBinario || bin.URL == "" {
		log.Printf("atualização: versão %s existe, mas sem binário para %s", info.Versao, plataforma())
		u.estado = "nenhuma"
		return
	}
	log.Printf("atualização: versão %s disponível (esta é a %s)", info.Versao, Versao)
	u.release, u.estado = info, "disponivel"
}

// baixarPara baixa url num arquivo temporário dentro de pasta e confere o
// SHA256. Devolve o caminho do temporário (o chamador decide o que fazer).
func (u *atualizador) baixarPara(ctx context.Context, a arquivoRelease, pasta string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "GoNate/"+Versao)
	cli := &http.Client{Timeout: 10 * time.Minute}
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("não consegui baixar: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("não consegui baixar: HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(pasta, ".go-nate-atualizacao-*")
	if err != nil {
		return "", fmt.Errorf("sem permissão para gravar em %s (mova o Go Nate para uma pasta sua, como Documentos): %v", pasta, err)
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 512<<20))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = conferirSHA256(h.Sum(nil), a.SHA256)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	os.Chmod(tmp.Name(), 0o755)
	return tmp.Name(), nil
}

// troca: um arquivo novo (já conferido) que vai para o lugar de destino.
type troca struct{ novo, destino string }

// trocarArquivos põe cada arquivo novo no lugar do antigo, guardando o antigo
// em destino+".old". Se alguma troca falhar, desfaz as que já foram feitas.
// Devolve os .old criados (no Linux dá para apagar na hora; no Windows o .exe
// em uso só pode ser apagado depois de reiniciar).
func trocarArquivos(trocas []troca) ([]string, error) {
	type feita struct{ destino, velho string }
	var feitas []feita
	desfazer := func() {
		for i := len(feitas) - 1; i >= 0; i-- {
			f := feitas[i]
			if f.velho == "" { // não existia antes
				os.Remove(f.destino)
				continue
			}
			os.Remove(f.destino) // no Windows o rename não sobrescreve
			if err := renomear(f.velho, f.destino); err != nil {
				log.Printf("atualização: não consegui restaurar %s: %v", f.destino, err)
			}
		}
	}
	for _, t := range trocas {
		velho := ""
		if _, err := os.Stat(t.destino); err == nil {
			velho = t.destino + ".old"
			if err := os.Remove(velho); err != nil && !os.IsNotExist(err) {
				// um .old antigo ainda preso (Windows): usa outro nome
				velho = fmt.Sprintf("%s.old-%d", t.destino, time.Now().UnixNano())
			}
			if err := renomear(t.destino, velho); err != nil {
				desfazer()
				return nil, fmt.Errorf("não consegui tirar %s do lugar: %v", filepath.Base(t.destino), err)
			}
		}
		feitas = append(feitas, feita{t.destino, velho})
		if err := renomear(t.novo, t.destino); err != nil {
			desfazer()
			return nil, fmt.Errorf("não consegui colocar a versão nova de %s: %v", filepath.Base(t.destino), err)
		}
	}
	var velhos []string
	for _, f := range feitas {
		if f.velho != "" {
			velhos = append(velhos, f.velho)
		}
	}
	return velhos, nil
}

// renomear tenta algumas vezes: no Windows o antivírus costuma segurar por um
// instante o arquivo que acabou de ser baixado.
func renomear(de, para string) error {
	var err error
	for i := 0; i < 6; i++ {
		if err = os.Rename(de, para); err == nil {
			return nil
		}
		if _, e := os.Stat(de); os.IsNotExist(e) {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
	return err
}

// limparVelhos apaga os .old deixados por uma atualização anterior (no
// Windows o processo antigo pode demorar uns segundos para soltar o arquivo).
func limparVelhos(exe string) {
	if exe == "" {
		return
	}
	pasta := filepath.Dir(exe)
	padroes := []string{exe + ".old*", filepath.Join(pasta, ".go-nate-atualizacao-*")}
	if runtime.GOOS == "linux" {
		padroes = append(padroes, filepath.Join(pasta, "go-nate-janela.old*"))
	}
	go func() {
		for tentativa := 0; tentativa < 10; tentativa++ {
			sobrou := false
			for _, p := range padroes {
				achados, _ := filepath.Glob(p)
				for _, a := range achados {
					if err := os.Remove(a); err != nil && !os.IsNotExist(err) {
						sobrou = true
					} else if err == nil {
						log.Printf("atualização: apaguei %s", filepath.Base(a))
					}
				}
			}
			if !sobrou {
				return
			}
			time.Sleep(2 * time.Second)
		}
	}()
}

// atualizar baixa, confere e troca os arquivos. Não reinicia: quem chama
// decide (a interface avisa e o programa reabre).
func (u *atualizador) atualizar(ctx context.Context, destinoExtra func(nome string) string) error {
	u.mu.Lock()
	if u.estado == "baixando" {
		u.mu.Unlock()
		return errors.New("a atualização já está em andamento")
	}
	info := u.release
	u.estado, u.erro = "baixando", ""
	u.mu.Unlock()

	falhar := func(err error) error {
		log.Printf("atualização: %v", err)
		u.mudar("erro", err.Error())
		return err
	}
	if info == nil {
		// a interface pediu sem a checagem ter achado nada: tenta de novo
		var err error
		if info, err = u.buscarLatest(ctx); err != nil {
			return falhar(fmt.Errorf("sem acesso às releases: %v", err))
		}
		u.mu.Lock()
		u.release = info
		u.mu.Unlock()
	}
	if c, _ := compararVersoes(info.Versao, Versao); c <= 0 {
		u.mudar("nenhuma", "")
		return errors.New("você já está na versão mais nova")
	}
	bin, ok := info.Arquivos[plataforma()]
	if !ok || bin.URL == "" {
		return falhar(fmt.Errorf("a versão %s não tem arquivo para este sistema (%s)", info.Versao, plataforma()))
	}
	if u.exe == "" {
		return falhar(errors.New("não sei onde o programa está instalado"))
	}
	pasta := filepath.Dir(u.exe)
	var trocas []troca
	limpar := func() {
		for _, t := range trocas {
			os.Remove(t.novo)
		}
	}
	tmp, err := u.baixarPara(ctx, bin.arquivoRelease, pasta)
	if err != nil {
		return falhar(err)
	}
	trocas = append(trocas, troca{tmp, u.exe})
	for _, x := range bin.Extras {
		if x.Nome == "" || x.Nome != filepath.Base(x.Nome) || x.URL == "" {
			continue
		}
		destino := filepath.Join(pasta, x.Nome)
		if destinoExtra != nil {
			if d := destinoExtra(x.Nome); d != "" {
				destino = d
			}
		}
		t, err := u.baixarPara(ctx, x, filepath.Dir(destino))
		if err != nil {
			limpar()
			return falhar(fmt.Errorf("%s: %v", x.Nome, err))
		}
		trocas = append(trocas, troca{t, destino})
	}
	velhos, err := trocarArquivos(trocas)
	if err != nil {
		limpar()
		return falhar(err)
	}
	if runtime.GOOS != "windows" {
		for _, v := range velhos {
			os.Remove(v)
		}
	}
	log.Printf("atualização: versão %s instalada; reiniciando", info.Versao)
	u.mudar("pronta", "")
	return nil
}

// caminhoExecutavel: o arquivo real do programa (seguindo atalhos/symlinks).
func caminhoExecutavel() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe
}
