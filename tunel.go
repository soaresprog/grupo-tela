// Túnel rápido da Cloudflare (trycloudflare.com): grátis, sem conta e sem
// domínio. O cloudflared abre uma conexão de SAÍDA até a Cloudflare e recebe
// um endereço aleatório https://palavras.trycloudflare.com que repassa para o
// servidor de sinalização local (só o /ws). Nenhuma porta é aberta no PC.
package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var reURLTunel = regexp.MustCompile(`https://([a-z0-9-]+)\.trycloudflare\.com`)

type tunel struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	sub  string // "palavra-palavra-palavra-palavra"
	fim  chan struct{}
	erro string
}

func nomeCloudflared() string {
	if runtime.GOOS == "windows" {
		return "cloudflared.exe"
	}
	return "cloudflared"
}

func pastaDados() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	d = filepath.Join(d, "go-nate")
	os.MkdirAll(d, 0o755)
	return d
}

// acharCloudflared procura ao lado do programa, no PATH e na pasta de dados.
func acharCloudflared() string {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), nomeCloudflared())
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("cloudflared"); err == nil {
		return p
	}
	for _, p := range []string{
		filepath.Join(pastaDados(), nomeCloudflared()),
		"/home/linuxbrew/.linuxbrew/bin/cloudflared",
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// baixarCloudflared baixa o binário oficial do GitHub da Cloudflare.
func baixarCloudflared(ctx context.Context) (string, error) {
	arq := map[string]string{
		"linux/amd64":   "cloudflared-linux-amd64",
		"linux/arm64":   "cloudflared-linux-arm64",
		"windows/amd64": "cloudflared-windows-amd64.exe",
		"windows/386":   "cloudflared-windows-386.exe",
	}[runtime.GOOS+"/"+runtime.GOARCH]
	if arq == "" {
		return "", fmt.Errorf("baixe o cloudflared manualmente para %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := "https://github.com/cloudflare/cloudflared/releases/latest/download/" + arq
	log.Printf("baixando %s", url)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("não consegui baixar o cloudflared: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("não consegui baixar o cloudflared (HTTP %d)", resp.StatusCode)
	}
	destino := filepath.Join(pastaDados(), nomeCloudflared())
	tmp := destino + ".baixando"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, resp.Body)
	f.Close()
	if err != nil || n < 5<<20 {
		os.Remove(tmp)
		return "", fmt.Errorf("download do cloudflared incompleto")
	}
	if err := os.Rename(tmp, destino); err != nil {
		return "", err
	}
	return destino, nil
}

// iniciar sobe o túnel apontando para destino (ex.: http://127.0.0.1:41234)
// e espera o endereço ficar pronto. Devolve o subdomínio.
func (t *tunel) iniciar(ctx context.Context, destino string) (string, error) {
	t.mu.Lock()
	if t.cmd != nil && t.sub != "" {
		sub := t.sub
		t.mu.Unlock()
		return sub, nil
	}
	t.mu.Unlock()

	bin := acharCloudflared()
	if bin == "" {
		var err error
		if bin, err = baixarCloudflared(ctx); err != nil {
			return "", err
		}
	}
	cmd := exec.Command(bin, "tunnel", "--no-autoupdate", "--url", destino)
	esconderJanela(cmd)
	saida, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	cmd.Stdout = cmd.Stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("não consegui iniciar o cloudflared: %w", err)
	}

	achou := make(chan string, 1)
	var limitado atomic.Bool
	lido := make(chan struct{})
	pronto := make(chan struct{}, 1)
	fim := make(chan struct{})
	go func() {
		defer close(lido)
		sc := bufio.NewScanner(saida)
		enviado := false
		for sc.Scan() {
			linha := sc.Text()
			if m := reURLTunel.FindStringSubmatch(linha); m != nil && !enviado && m[1] != "api" {
				enviado = true
				achou <- m[1]
			}
			if strings.Contains(linha, "status 429") || strings.Contains(linha, "429 Too Many") {
				limitado.Store(true)
			}
			if strings.Contains(linha, "Registered tunnel connection") {
				select {
				case pronto <- struct{}{}:
				default:
				}
			}
		}
	}()
	go func() { <-lido; cmd.Wait(); close(fim) }()

	var sub string
	limite := time.After(60 * time.Second)
	select {
	case sub = <-achou:
	case <-fim:
		if limitado.Load() {
			return "", errors.New("a Cloudflare limitou a abertura de túneis por enquanto; espere alguns minutos")
		}
		return "", errors.New("o cloudflared fechou antes de criar o túnel (sem internet?)")
	case <-limite:
		cmd.Process.Kill()
		return "", errors.New("o túnel demorou demais para abrir")
	case <-ctx.Done():
		cmd.Process.Kill()
		return "", ctx.Err()
	}
	select { // espera a primeira conexão registrada (o endereço passa a responder)
	case <-pronto:
	case <-fim:
		return "", errors.New("o cloudflared fechou logo depois de abrir o túnel")
	case <-ctx.Done():
		cmd.Process.Kill()
		return "", ctx.Err()
	case <-time.After(30 * time.Second):
	}

	if err := esperarDNS(ctx, sub+".trycloudflare.com"); err != nil {
		cmd.Process.Kill()
		return "", err
	}

	t.mu.Lock()
	t.cmd, t.sub, t.fim = cmd, sub, fim
	t.mu.Unlock()
	go func() {
		<-fim
		t.mu.Lock()
		if t.cmd == cmd {
			t.cmd, t.sub = nil, ""
			t.erro = "o túnel caiu"
		}
		t.mu.Unlock()
	}()
	log.Printf("túnel pronto: %s.trycloudflare.com", sub)
	return sub, nil
}

// esperarDNS espera o nome novo existir antes de alguém usar o endereço: quem
// consulta cedo demais recebe "não existe", e o DNS da pessoa guarda essa
// resposta por vários minutos. Pergunta direto ao servidor oficial do domínio,
// que não tem cache (um resolvedor comum, até o 1.1.1.1, guardaria o "não
// existe"). Se não der para conferir (porta 53 bloqueada), espera um tempo fixo.
func esperarDNS(ctx context.Context, nome string) error {
	folga := 10 * time.Second
	ctx2, cancelar := context.WithTimeout(ctx, 20*time.Second)
	defer cancelar()
	for falhas := 0; ctx2.Err() == nil && falhas < 2; {
		_, err := ipOficial(ctx2, nome)
		if err == nil {
			folga = 3 * time.Second // para os outros servidores da Cloudflare
			break
		}
		var de *net.DNSError
		if !errors.As(err, &de) || !de.IsNotFound {
			falhas++
		}
		select {
		case <-ctx2.Done():
		case <-time.After(time.Second):
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(folga):
	}
	return nil
}

// ipOficial pergunta o endereço do túnel ao servidor oficial do domínio, sem o
// cache do DNS do PC ou da operadora.
func ipOficial(ctx context.Context, nome string) (net.IP, error) {
	oficiais, err := net.DefaultResolver.LookupNS(ctx, "trycloudflare.com")
	if err != nil || len(oficiais) == 0 {
		return nil, errors.New("sem servidor de nomes")
	}
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, rede, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 3 * time.Second}
		return d.DialContext(ctx, rede, net.JoinHostPort(oficiais[0].Host, "53"))
	}}
	ips, err := r.LookupIP(ctx, "ip4", nome+".")
	if err != nil {
		return nil, err
	}
	return ips[0], nil
}

var reSubTunel = regexp.MustCompile(`^[a-z0-9-]{1,63}$`)

// transporteTunel conecta no túnel pelo endereço oficial; se a rede bloquear
// essa consulta, usa o DNS normal. O certificado continua sendo conferido.
var transporteTunel = &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	TLSHandshakeTimeout: 10 * time.Second,
	DialContext: func(ctx context.Context, rede, destino string) (net.Conn, error) {
		d := net.Dialer{Timeout: 10 * time.Second}
		if nome, porta, err := net.SplitHostPort(destino); err == nil && strings.HasSuffix(nome, ".trycloudflare.com") {
			ctx2, cancelar := context.WithTimeout(ctx, 4*time.Second)
			ip, err := ipOficial(ctx2, nome)
			cancelar()
			if err == nil {
				destino = net.JoinHostPort(ip.String(), porta)
			}
		}
		return d.DialContext(ctx, rede, destino)
	},
}

// entrarPeloTunel liga a janela (WebSocket local) à sala de um amigo:
// /sala-remota?tunel=palavras-do-tunel&sala=CODIGO
func (a *app) entrarPeloTunel(w http.ResponseWriter, r *http.Request, hostUI string) {
	q := r.URL.Query()
	sub := q.Get("tunel")
	if r.Host != hostUI || subtle.ConstantTimeCompare([]byte(q.Get("t")), []byte(a.token)) != 1 || !reSubTunel.MatchString(sub) {
		http.Error(w, "proibido", http.StatusForbidden)
		return
	}
	proxy := &httputil.ReverseProxy{Transport: transporteTunel, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL = &url.URL{Scheme: "https", Host: sub + ".trycloudflare.com", Path: "/ws",
			RawQuery: url.Values{"sala": {q.Get("sala")}}.Encode()} // o token local não sai deste PC
		p.Out.Host = p.Out.URL.Host
		p.Out.Header.Del("Cookie")
	}}
	proxy.ServeHTTP(w, r)
}

func (t *tunel) parar() {
	t.mu.Lock()
	cmd, fim := t.cmd, t.fim
	t.cmd, t.sub = nil, ""
	t.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
		select {
		case <-fim:
		case <-time.After(3 * time.Second):
		}
	}
}

func (t *tunel) ativo() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cmd != nil
}
