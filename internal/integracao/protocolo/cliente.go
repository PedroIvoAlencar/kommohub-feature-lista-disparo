package protocolo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// TetoDoCorpo é o maior corpo que um lado aceita do outro. Um evento ou um
// pedido de envio tem poucos KB; isto só existe para um erro não virar OOM.
const TetoDoCorpo = 1 << 20

// Cliente faz chamadas assinadas para o outro lado.
type Cliente struct {
	base    string
	segredo []byte
	http    *http.Client
	agora   func() time.Time
}

// NovoCliente: base é a raiz do outro lado ("http://integracao-mercadolivre:8081").
func NovoCliente(base string, segredo []byte, hc *http.Client) *Cliente {
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	return &Cliente{base: strings.TrimRight(base, "/"), segredo: segredo, http: hc, agora: time.Now}
}

// Fazer manda corpo (nil = sem corpo) e decodifica a resposta em resposta
// (nil = ignora). 4xx com corpo Erro volta como *Erro; rede caída e 5xx voltam
// embrulhando ErrIndisponivel — é o único caso em que repetir faz sentido.
func (c *Cliente) Fazer(ctx context.Context, metodo, caminho string, corpo, resposta any) error {
	var bruto []byte
	if corpo != nil {
		var err error
		if bruto, err = json.Marshal(corpo); err != nil {
			return fmt.Errorf("montando o pedido: %w", err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, metodo, c.base+caminho, bytes.NewReader(bruto))
	if err != nil {
		return err
	}
	ts := c.agora().Unix()
	req.Header.Set(CabecalhoTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(CabecalhoAssinatura, Assinar(c.segredo, metodo, caminho, ts, bruto))
	if corpo != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrIndisponivel, err)
	}
	defer func() { _ = resp.Body.Close() }()
	dados, err := io.ReadAll(io.LimitReader(resp.Body, TetoDoCorpo))
	if err != nil {
		return fmt.Errorf("%w: lendo a resposta: %w", ErrIndisponivel, err)
	}

	switch {
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrIndisponivel, resp.StatusCode)
	case resp.StatusCode >= 400:
		var e Erro
		if json.Unmarshal(dados, &e) == nil && e.Codigo != "" {
			e.Status = resp.StatusCode
			return &e
		}
		return &Erro{Codigo: ErroInvalido, Status: resp.StatusCode,
			Mensagem: fmt.Sprintf("o outro lado recusou o pedido (status %d)", resp.StatusCode)}
	}
	if resposta == nil || len(bytes.TrimSpace(dados)) == 0 {
		return nil
	}
	if err := json.Unmarshal(dados, resposta); err != nil {
		return fmt.Errorf("resposta ilegível do serviço: %w", err)
	}
	return nil
}

// ExigirAssinatura protege um handler: lê o corpo (até TetoDoCorpo), confere a
// assinatura e devolve o corpo intacto para o handler ler. Sem assinatura
// válida, 401 — e nada do handler roda.
func ExigirAssinatura(segredo []byte, prox http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, err := io.ReadAll(io.LimitReader(r.Body, TetoDoCorpo+1))
		if err != nil || len(corpo) > TetoDoCorpo {
			EscreverErro(w, http.StatusRequestEntityTooLarge, ErroInvalido, "corpo grande demais")
			return
		}
		if err := Conferir(segredo, r.Method, r.URL.Path, r.Header.Get(CabecalhoTimestamp),
			r.Header.Get(CabecalhoAssinatura), corpo, time.Now()); err != nil {
			EscreverErro(w, http.StatusUnauthorized, ErroInvalido, err.Error())
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(corpo))
		prox.ServeHTTP(w, r)
	})
}

// LerJSON decodifica o corpo de uma requisição já conferida.
func LerJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, TetoDoCorpo))
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("corpo vazio")
		}
		return err
	}
	return nil
}
