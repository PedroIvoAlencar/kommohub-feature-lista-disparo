package protocolo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo/contrato"
)

var segredo = []byte("segredo-de-teste-com-bastante-entropia")

func TestAssinaturaConfereEUmaRequisicaoEUmaRotaSo(t *testing.T) {
	agora := time.Unix(1760620000, 0)
	corpo := []byte(`{"id":"pergunta:1"}`)
	assin := protocolo.Assinar(segredo, "POST", "/webhooks/integracoes/mercadolivre", agora.Unix(), corpo)
	ts := strconv.FormatInt(agora.Unix(), 10)

	if err := protocolo.Conferir(segredo, "post", "/webhooks/integracoes/mercadolivre", ts, assin, corpo, agora); err != nil {
		t.Fatalf("assinatura válida recusada: %v", err)
	}
	// Pelo proxy público, com o prefixo /api: é a mesma rota.
	if err := protocolo.Conferir(segredo, "POST", "/api/webhooks/integracoes/mercadolivre?x=1", ts, assin, corpo, agora); err != nil {
		t.Fatalf("o prefixo /api mudou a assinatura: %v", err)
	}

	casos := map[string]func() error{
		"corpo adulterado": func() error {
			return protocolo.Conferir(segredo, "POST", "/webhooks/integracoes/mercadolivre", ts, assin, []byte(`{"id":"pergunta:2"}`), agora)
		},
		"outra rota": func() error {
			return protocolo.Conferir(segredo, "POST", "/interno/contas/x/conexoes/1", ts, assin, corpo, agora)
		},
		"outro método": func() error {
			return protocolo.Conferir(segredo, "DELETE", "/webhooks/integracoes/mercadolivre", ts, assin, corpo, agora)
		},
		"reenvio velho": func() error {
			return protocolo.Conferir(segredo, "POST", "/webhooks/integracoes/mercadolivre", ts, assin, corpo, agora.Add(6*time.Minute))
		},
		"outro segredo": func() error {
			return protocolo.Conferir([]byte("outro"), "POST", "/webhooks/integracoes/mercadolivre", ts, assin, corpo, agora)
		},
		"sem segredo deste lado": func() error {
			return protocolo.Conferir(nil, "POST", "/webhooks/integracoes/mercadolivre", ts, assin, corpo, agora)
		},
		"sem timestamp": func() error {
			return protocolo.Conferir(segredo, "POST", "/webhooks/integracoes/mercadolivre", "", assin, corpo, agora)
		},
	}
	for nome, f := range casos {
		if err := f(); !errors.Is(err, protocolo.ErrAssinatura) {
			t.Errorf("%s: erro = %v, queria ErrAssinatura", nome, err)
		}
	}
}

// As fixtures são o contrato: decodificam sem campo sobrando, passam na
// validação e voltam ao mesmo JSON.
func TestFixturesDoContrato(t *testing.T) {
	casos := []struct {
		nome string
		alvo any
	}{
		{"manifesto", &protocolo.Manifesto{}},
		{"evento_conexao", &protocolo.Evento{}},
		{"evento_pergunta", &protocolo.Evento{}},
		{"evento_pedido", &protocolo.Evento{}},
		{"pedido_de_envio", &protocolo.PedidoDeEnvio{}},
	}
	for _, c := range casos {
		bruto := contrato.Fixture(c.nome)
		dec := json.NewDecoder(bytes.NewReader(bruto))
		dec.DisallowUnknownFields()
		if err := dec.Decode(c.alvo); err != nil {
			t.Fatalf("%s: campo que o tipo não conhece: %v", c.nome, err)
		}
		if ev, ok := c.alvo.(*protocolo.Evento); ok {
			if err := ev.Validar(); err != nil {
				t.Errorf("%s: fixture não passa na validação: %v", c.nome, err)
			}
		}
		devolta, _ := json.Marshal(c.alvo)
		var a, b any
		_ = json.Unmarshal(bruto, &a)
		_ = json.Unmarshal(devolta, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: o tipo não preserva a fixture\nfixture: %s\nvolta:   %s", c.nome, bruto, devolta)
		}
	}

	var m protocolo.Manifesto
	_ = json.Unmarshal(contrato.Fixture("manifesto"), &m)
	if pv, ok := m.Capacidades.Canal.Thread("pos_venda"); !ok || pv.MaxCaracteres != 350 || !pv.SoLatin1 || !pv.Automacoes {
		t.Errorf("regras do pós-venda = %+v", pv)
	}
	if pg, ok := m.Capacidades.Canal.Thread("pergunta"); !ok || !pg.RespostaUnica || pg.Automacoes {
		t.Errorf("regras da pergunta = %+v", pg)
	}
}

func TestEventoInvalidoERecusado(t *testing.T) {
	var ev protocolo.Evento
	_ = json.Unmarshal(contrato.Fixture("evento_pergunta"), &ev)
	ev.Mensagem.Thread.ID = ""
	if ev.Validar() == nil {
		t.Error("mensagem sem thread passou")
	}
	ev.Tipo = "outra-coisa"
	if ev.Validar() == nil {
		t.Error("tipo desconhecido passou")
	}
}

func TestClienteEServidorAssinados(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /interno/contas/{conta}/enviar", func(w http.ResponseWriter, r *http.Request) {
		var p protocolo.PedidoDeEnvio
		if err := protocolo.LerJSON(r, &p); err != nil {
			protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, err.Error())
			return
		}
		switch p.Texto {
		case "já foi":
			protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroJaRespondida, "Essa pergunta já foi respondida no Mercado Livre.")
		case "cai":
			w.WriteHeader(http.StatusBadGateway)
		default:
			protocolo.EscreverJSON(w, http.StatusOK, protocolo.RespostaDeEnvio{IDExterno: "resp-1"})
		}
	})
	srv := httptest.NewServer(protocolo.ExigirAssinatura(segredo, mux))
	defer srv.Close()

	cli := protocolo.NovoCliente(srv.URL, segredo, nil)
	ctx := context.Background()
	rota := protocolo.Rota(protocolo.RotaEnviar, "conta-1")

	var r protocolo.RespostaDeEnvio
	if err := cli.Fazer(ctx, http.MethodPost, rota, protocolo.PedidoDeEnvio{Texto: "oi"}, &r); err != nil || r.IDExterno != "resp-1" {
		t.Fatalf("envio = %+v, %v", r, err)
	}
	err := cli.Fazer(ctx, http.MethodPost, rota, protocolo.PedidoDeEnvio{Texto: "já foi"}, nil)
	if protocolo.CodigoDe(err) != protocolo.ErroJaRespondida || err.Error() != "Essa pergunta já foi respondida no Mercado Livre." {
		t.Errorf("erro do protocolo = %v (código %q)", err, protocolo.CodigoDe(err))
	}
	if err := cli.Fazer(ctx, http.MethodPost, rota, protocolo.PedidoDeEnvio{Texto: "cai"}, nil); !errors.Is(err, protocolo.ErrIndisponivel) {
		t.Errorf("5xx = %v, queria ErrIndisponivel", err)
	}

	// Sem a assinatura, o handler nem roda.
	intruso := protocolo.NovoCliente(srv.URL, []byte("chute"), nil)
	if err := intruso.Fazer(ctx, http.MethodPost, rota, protocolo.PedidoDeEnvio{Texto: "oi"}, nil); protocolo.CodigoDe(err) != protocolo.ErroInvalido {
		t.Errorf("assinatura errada = %v, queria recusa", err)
	}
}
