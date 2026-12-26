package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// ntfyFalso imita o ntfy: POST /topico guarda, GET /topico/json devolve.
func ntfyFalso(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	msgs := map[string][]string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		topico := strings.TrimSuffix(strings.Trim(r.URL.Path, "/"), "/json")
		if r.Method == "POST" {
			b, _ := io.ReadAll(r.Body)
			msgs[topico] = append(msgs[topico], string(b))
			return
		}
		for _, m := range msgs[topico] {
			b, _ := json.Marshal(map[string]string{"event": "message", "message": m})
			fmt.Fprintln(w, string(b))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestEncontroCodigoPermanente(t *testing.T) {
	srv, ctx := ntfyFalso(t), context.Background()
	arq := filepath.Join(t.TempDir(), "chave.json")
	ana, err := novoEncontro(arq, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	beto, _ := novoEncontro(filepath.Join(t.TempDir(), "chave.json"), srv.URL)
	if _, err := resolver(ctx, srv.URL, ana.id); !errors.Is(err, errFechada) {
		t.Fatalf("sem anúncio deveria dizer fechada: %v", err)
	}
	ana.anunciar(ctx, "tunel-um")
	ana2, _ := novoEncontro(arq, srv.URL) // reabriu o programa: mesma identidade
	if ana2.id != ana.id {
		t.Fatal("a identidade mudou ao reabrir")
	}
	ana2.anunciar(ctx, "tunel-dois")
	if e, err := resolver(ctx, srv.URL, ana.id); err != nil || e != "tunel-dois" {
		t.Fatalf("esperava tunel-dois, veio %q %v", e, err)
	}
	// Quem só tem o código não consegue publicar um endereço falso.
	falso := *beto
	falso.id = ana.id
	falso.anunciar(ctx, "endereco-falso")
	if e, _ := resolver(ctx, srv.URL, ana.id); e != "tunel-dois" {
		t.Fatalf("aceitou anúncio falso: %q", e)
	}
	ana2.anunciar(ctx, "")
	if _, err := resolver(ctx, srv.URL, ana.id); !errors.Is(err, errFechada) {
		t.Fatalf("depois de fechar: %v", err)
	}
}
