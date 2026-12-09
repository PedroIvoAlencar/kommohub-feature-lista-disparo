package mercadolivre

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// As perguntas: notificação → pergunta lida no Mercado Livre → eventos para o
// núcleo; e o caminho de volta, a resposta.

// conectada é a cena com o app cadastrado, o vendedor conectado e o evento
// da conexão já entregue.
func conectada(t *testing.T) *cena {
	t.Helper()
	c := novaCena(t)
	// O cache do anúncio e do comprador é do serviço, não da conta: sem
	// limpar, a rodada anterior responderia por este teste.
	for _, sql := range []string{
		`DELETE FROM integracao_mercadolivre.anuncios WHERE item_id = 'MLB4012345678'`,
		`DELETE FROM integracao_mercadolivre.compradores WHERE user_id IN (987654321, 555)`,
	} {
		if _, err := c.pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	c.cadastrarApp()
	c.autorizar()
	if evs := c.nucleo.recebidos(); len(evs) != 1 {
		t.Fatalf("eventos depois de conectar = %d", len(evs))
	}
	return c
}

// notificar faz o caminho do Mercado Livre: a notificação entra pela rota
// pública, o laço da caixa a processa e o da entrega fala com o núcleo.
func (c *cena) notificar(recurso, recebida string) {
	c.t.Helper()
	corpo := fmt.Sprintf(`{"resource":%q,"user_id":123456789,"topic":"questions","application_id":5821930476153,"attempts":1,"received":%q}`, recurso, recebida)
	resp, err := http.Post(c.publico.URL+"/integracao-mercadolivre/notificacoes/"+c.conta.String(), "application/json", strings.NewReader(corpo))
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	c.processar()
}

func (c *cena) processar() {
	c.t.Helper()
	ctx := context.Background()
	for c.svc.processarNotificacoes(ctx) > 0 {
	}
	for c.svc.entregarPendentes(ctx, "") > 0 {
	}
}

// mensagens são os eventos de mensagem que o núcleo recebeu, na ordem.
func (c *cena) mensagens() []protocolo.Evento {
	var out []protocolo.Evento
	for _, ev := range c.nucleo.recebidos() {
		if ev.Tipo == protocolo.EventoMensagem {
			out = append(out, ev)
		}
	}
	return out
}

func (c *cena) responder(pergunta, texto, chave string) (protocolo.RespostaDeEnvio, error) {
	var r protocolo.RespostaDeEnvio
	err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaEnviar), protocolo.PedidoDeEnvio{
		ContaExterna: "123456789", Thread: protocolo.Thread{Tipo: ThreadPergunta, ID: pergunta},
		Texto: texto, Idempotencia: chave, Origem: protocolo.OrigemIA,
	}, &r)
	return r, err
}

func TestPerguntaNovaChegaAoNucleoComOAnuncioEOComprador(t *testing.T) {
	c := conectada(t)
	c.ml.perguntar(111, "Aceita financiamento pela Caixa?", 987654321)

	c.notificar("/questions/111", "2026-10-16T16:41:00.000Z")
	evs := c.mensagens()
	if len(evs) != 1 {
		t.Fatalf("eventos de mensagem = %+v", evs)
	}
	m := evs[0].Mensagem
	if evs[0].ID != "pergunta:111" || m.Direcao != protocolo.DirecaoEntrada || m.Texto != "Aceita financiamento pela Caixa?" ||
		m.Thread != (protocolo.Thread{Tipo: ThreadPergunta, ID: "111"}) || m.De.ID != "987654321" || m.De.Usuario != "COMPRADOR_987654321" {
		t.Errorf("pergunta = %+v", m)
	}
	if m.Contexto.ItemID != "MLB4012345678" || m.Contexto.Titulo != "Chácara 1.850 m² · Serra Azul" ||
		m.Contexto.Preco == nil || *m.Contexto.Preco != 79900 || m.Contexto.Estoque == nil || *m.Contexto.Estoque != 1 ||
		!strings.Contains(m.Contexto.Link, "MLB4012345678") {
		t.Errorf("contexto = %+v", m.Contexto)
	}
	if err := evs[0].Validar(); err != nil {
		t.Errorf("evento inválido para o núcleo: %v", err)
	}

	// O Mercado Livre avisa de novo (outra tentativa, outra pergunta do mesmo
	// comprador no mesmo anúncio): a mesma pergunta não vai duas vezes, e o
	// anúncio e o comprador vêm do que já foi lido.
	c.notificar("/questions/111", "2026-10-16T16:42:00.000Z")
	c.ml.perguntar(112, "Tem escritura?", 987654321)
	c.notificar("/questions/112", "2026-10-16T16:43:00.000Z")
	if evs := c.mensagens(); len(evs) != 2 || evs[1].ID != "pergunta:112" {
		t.Fatalf("eventos depois de repetir = %+v", evs)
	}
	if n := c.ml.vezes("/items/MLB4012345678"); n != 1 {
		t.Errorf("anúncio lido %d vezes, queria 1", n)
	}
	if n := c.ml.vezes("/users/987654321"); n != 1 {
		t.Errorf("comprador lido %d vezes, queria 1", n)
	}
}

func TestRespostaDoKommoHubSaiUmaVezENaoVoltaComoRespondidaFora(t *testing.T) {
	c := conectada(t)
	c.ml.perguntar(111, "Aceita financiamento pela Caixa?", 987654321)
	c.notificar("/questions/111", "1")

	r, err := c.responder("111", "  Aceitamos, sim! A chácara tem escritura.  ", "mensagem:abc")
	if err != nil || r.IDExterno != "resposta:111" {
		t.Fatalf("responder = %+v, %v", r, err)
	}
	// A fila do núcleo reenvia com a mesma chave: não responde de novo.
	if r, err := c.responder("111", "Aceitamos, sim! A chácara tem escritura.", "mensagem:abc"); err != nil || r.IDExterno != "resposta:111" {
		t.Fatalf("reenvio = %+v, %v", r, err)
	}
	if len(c.ml.respostas) != 1 || c.ml.respostas[0]["text"] != "Aceitamos, sim! A chácara tem escritura." {
		t.Fatalf("respostas no Mercado Livre = %+v", c.ml.respostas)
	}

	// A resposta provoca a notificação dela: não é "respondida fora".
	c.notificar("/questions/111", "2")
	if evs := c.mensagens(); len(evs) != 1 {
		t.Errorf("a própria resposta voltou ao núcleo: %+v", evs)
	}
}

func TestRespostaDadaNoSiteChegaComoSaidaDoVendedor(t *testing.T) {
	c := conectada(t)
	c.ml.perguntar(111, "Aceita troca?", 987654321)
	c.ml.mudar(111, map[string]any{"status": "ANSWERED",
		"answer": map[string]any{"text": "Não aceitamos troca.", "status": "ACTIVE", "date_created": "2026-10-16T14:00:00.000-03:00"}})

	c.notificar("/questions/111", "1")
	evs := c.mensagens()
	if len(evs) != 2 || evs[0].ID != "pergunta:111" || evs[1].ID != "resposta:111" {
		t.Fatalf("eventos = %+v", evs)
	}
	m := evs[1].Mensagem
	if m.Direcao != protocolo.DirecaoSaida || m.Texto != "Não aceitamos troca." || m.De.ID != "123456789" ||
		m.De.Usuario != "TERRANOBRE_IMOVEIS" || m.Thread.ID != "111" {
		t.Errorf("resposta = %+v", m)
	}
}

func TestPerguntaApagadaEncerraAThreadDepoisDaFala(t *testing.T) {
	c := conectada(t)
	c.ml.perguntar(111, "Qual o menor preço?", 987654321)
	c.ml.mudar(111, map[string]any{"status": "DELETED"})

	c.notificar("/questions/111", "1")
	evs := c.mensagens()
	if len(evs) != 2 || evs[0].ID != "pergunta:111" || evs[1].ID != "pergunta-encerrada:111" {
		t.Fatalf("eventos (na ordem) = %+v", evs)
	}
	th := evs[1].Mensagem.Thread
	if !th.Encerrada || th.Bloqueada || !strings.Contains(th.Motivo, "apagada") {
		t.Errorf("encerramento = %+v", th)
	}

	// Banida chega sem texto: só o encerramento, bloqueado.
	c.ml.perguntar(112, "", 987654321)
	c.ml.mudar(112, map[string]any{"status": "BANNED"})
	c.notificar("/questions/112", "1")
	evs = c.mensagens()
	if len(evs) != 3 || evs[2].ID != "pergunta-encerrada:112" || !evs[2].Mensagem.Thread.Bloqueada {
		t.Fatalf("banida = %+v", evs)
	}
}

func TestRespostaRecusadaDizOMotivo(t *testing.T) {
	c := conectada(t)
	c.ml.perguntar(111, "Aceita troca?", 987654321)

	// Longa demais: nem vai ao Mercado Livre.
	_, err := c.responder("111", strings.Repeat("a", 2001), "mensagem:longa")
	if protocolo.CodigoDe(err) != protocolo.ErroTextoInvalido || !strings.Contains(err.Error(), "2.000") {
		t.Errorf("resposta longa = %v", err)
	}
	if n := c.ml.vezes("/answers"); n != 0 {
		t.Errorf("/answers chamado %d vezes", n)
	}

	// Alguém respondeu pelo site antes.
	c.ml.mudar(111, map[string]any{"status": "ANSWERED",
		"answer": map[string]any{"text": "Não.", "status": "ACTIVE", "date_created": "2026-10-16T14:00:00.000-03:00"}})
	_, err = c.responder("111", "Aceitamos troca.", "mensagem:tarde")
	if protocolo.CodigoDe(err) != protocolo.ErroJaRespondida {
		t.Errorf("pergunta já respondida = %v", err)
	}

	// Pergunta que saiu do ar.
	c.ml.perguntar(112, "Ainda tem?", 987654321)
	c.ml.mudar(112, map[string]any{"status": "CLOSED_UNANSWERED"})
	_, err = c.responder("112", "Tem sim.", "mensagem:fechada")
	if protocolo.CodigoDe(err) != protocolo.ErroBloqueada || !strings.Contains(err.Error(), "anúncio foi encerrado") {
		t.Errorf("pergunta encerrada = %v", err)
	}

	// Resposta que caiu no meio: o Mercado Livre publicou, a chamada não voltou.
	// A nova tentativa acha a resposta igual e confirma, sem publicar de novo.
	c.ml.perguntar(113, "Faz entrega?", 987654321)
	c.ml.mudar(113, map[string]any{"status": "ANSWERED",
		"answer": map[string]any{"text": "Fazemos, sim.", "status": "ACTIVE", "date_created": "2026-10-16T14:00:00.000-03:00"}})
	if r, err := c.responder("113", "Fazemos, sim.", "mensagem:caiu"); err != nil || r.IDExterno != "resposta:113" {
		t.Errorf("tentativa que caiu no meio = %+v, %v", r, err)
	}
}

func TestConferenciaTrazAsPerguntasQueFicaramSemNotificacao(t *testing.T) {
	c := conectada(t)
	c.ml.perguntar(111, "Aceita financiamento?", 987654321)
	c.ml.perguntar(112, "Tem escritura?", 555)
	c.ml.mudar(112, map[string]any{"status": "ANSWERED",
		"answer": map[string]any{"text": "Tem.", "status": "ACTIVE", "date_created": "2026-10-16T14:00:00.000-03:00"}})

	ctx := context.Background()
	c.svc.reconciliar(ctx)
	c.svc.reconciliar(ctx) // conferir de novo não duplica
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.notificacoes WHERE account_id=$1 AND origem='reconciliacao'`, c.conta); n != 1 {
		t.Fatalf("notificações da conferência = %d, queria 1 (só a sem resposta)", n)
	}
	c.processar()
	if evs := c.mensagens(); len(evs) != 1 || evs[0].ID != "pergunta:111" {
		t.Fatalf("eventos = %+v", evs)
	}
}
