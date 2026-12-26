// Ponto de encontro: faz o código das salas permanentes não mudar nunca.
//
// O endereço do túnel rápido da Cloudflare é sorteado a cada abertura. Por isso
// cada PC tem uma identidade própria (chave Ed25519 em chave-salas.json) e o
// código permanente é "fixo-<identidade>-<SALA>". Quem hospeda publica o
// endereço do momento num tópico do ntfy (grátis, sem conta); quem entra lê o
// tópico e descobre o endereço atual.
//
// O serviço só vê um texto cifrado num tópico de nome aleatório: a chave que
// cifra e o nome do tópico saem da identidade, que só quem tem o código sabe.
// O anúncio é assinado, então ter o código não permite se passar pelo anfitrião.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	encontroPadrao    = "https://ntfy.sh"
	intervaloAnuncio  = 30 * time.Minute
	validadeAnuncio   = "100m" // anúncio mais velho que isso = anfitrião sumiu
	prefixoPermanente = "fixo-"
)

var (
	reIdentidade = regexp.MustCompile(`^[a-z2-7]{16}$`)
	base32Min    = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
	errFechada   = errors.New("a sala está fechada agora: quem hospeda precisa estar com o Go Nate aberto")
)

type encontro struct {
	servidor string
	chave    ed25519.PrivateKey
	id       string
	http     *http.Client
}

type anuncio struct {
	Endereco string `json:"endereco"` // vazio = fechou
	Pub      []byte `json:"pub"`
	Ass      []byte `json:"ass"`
}

func identidadeDe(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return base32Min.EncodeToString(h[:10])
}

func servidorEncontro() string {
	if u := os.Getenv("GN_ENCONTRO_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return encontroPadrao
}

// novoEncontro lê (ou cria, na primeira vez) a identidade deste PC. Um arquivo
// ilegível não é substituído: trocar a chave mudaria todos os códigos.
func novoEncontro(arquivo, servidor string) (*encontro, error) {
	b, err := os.ReadFile(arquivo)
	if os.IsNotExist(err) {
		semente := make([]byte, ed25519.SeedSize)
		rand.Read(semente)
		b, _ = json.Marshal(map[string][]byte{"semente": semente})
		tmp := arquivo + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, arquivo)
		}
	}
	if err != nil {
		return nil, err
	}
	var g struct {
		Semente []byte `json:"semente"`
	}
	if json.Unmarshal(b, &g) != nil || len(g.Semente) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s está ilegível", arquivo)
	}
	chave := ed25519.NewKeyFromSeed(g.Semente)
	return &encontro{servidor: servidor, chave: chave, id: identidadeDe(chave.Public().(ed25519.PublicKey)),
		http: &http.Client{Timeout: 10 * time.Second}}, nil
}

func topicoDe(id string) string {
	h := sha256.Sum256([]byte("go-nate topico " + id))
	return "gn" + hex.EncodeToString(h[:16])
}

func cifraDe(id string) cipher.AEAD {
	h := sha256.Sum256([]byte("go-nate chave " + id))
	bl, _ := aes.NewCipher(h[:])
	g, _ := cipher.NewGCM(bl)
	return g
}

func assinado(endereco string) []byte { return []byte("go-nate anuncio " + endereco) }

// anunciar publica o endereço atual (vazio = as salas fecharam).
func (e *encontro) anunciar(ctx context.Context, endereco string) error {
	claro, _ := json.Marshal(anuncio{endereco, e.chave.Public().(ed25519.PublicKey), ed25519.Sign(e.chave, assinado(endereco))})
	g := cifraDe(e.id)
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	corpo := base64.StdEncoding.EncodeToString(g.Seal(nonce, nonce, claro, nil))
	req, err := http.NewRequestWithContext(ctx, "POST", e.servidor+"/"+topicoDe(e.id), bytes.NewBufferString(corpo))
	if err != nil {
		return err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != 200 {
		return fmt.Errorf("ponto de encontro respondeu HTTP %d", resp.StatusCode)
	}
	return nil
}

func abrirAnuncio(id, texto string) (string, bool) {
	b, err := base64.StdEncoding.DecodeString(texto)
	g := cifraDe(id)
	if err != nil || len(b) < g.NonceSize() {
		return "", false
	}
	claro, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], nil)
	if err != nil {
		return "", false
	}
	var a anuncio
	if json.Unmarshal(claro, &a) != nil || len(a.Pub) != ed25519.PublicKeySize || identidadeDe(a.Pub) != id ||
		!ed25519.Verify(a.Pub, assinado(a.Endereco), a.Ass) {
		return "", false
	}
	return a.Endereco, true
}

// resolver descobre o endereço atual do anfitrião com essa identidade.
func (e *encontro) resolver(ctx context.Context, id string) (string, error) {
	if !reIdentidade.MatchString(id) {
		return "", errors.New("código permanente inválido")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", e.servidor+"/"+topicoDe(id)+"/json?poll=1&since="+validadeAnuncio, nil)
	if err != nil {
		return "", err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return "", errors.New("não consegui procurar a sala (sem internet?)")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("não consegui procurar a sala agora (HTTP %d); tente de novo daqui a pouco", resp.StatusCode)
	}
	endereco := ""
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 4<<20))
	sc.Buffer(nil, 64*1024)
	for sc.Scan() { // do mais antigo para o mais novo: vale o último válido
		var m struct {
			Event   string `json:"event"`
			Message string `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Event != "message" {
			continue
		}
		if end, ok := abrirAnuncio(id, m.Message); ok {
			endereco = end
		}
	}
	if err := sc.Err(); err != nil {
		return "", errors.New("não consegui procurar a sala (a conexão caiu)")
	}
	if endereco == "" {
		return "", errFechada
	}
	return endereco, nil
}
