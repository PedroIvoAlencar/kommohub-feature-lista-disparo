package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O pós-venda do Mercado Livre no núcleo: o chat da venda é outro fio da
// mesma conversa do comprador, aceita várias respostas — uma mensagem por
// vez, até 350 caracteres, só Latin-1 — e libera automação.

const pacoteDeTeste = "2000000089077943"

// posVenda é a mensagem do comprador (ou, com saida, do vendedor pelo site)
// no chat da venda.
func (s *suite) posVenda(id, texto, comprador string, em time.Time, saida bool) protocolo.Evento {
	s.T.Helper()
	ev := s.pergunta(id, texto, comprador)
	ev.ID, ev.Em = "pos-venda:"+id, em
	ev.Mensagem.ID = ev.ID
	ev.Mensagem.Thread = protocolo.Thread{Tipo: "pos_venda", ID: pacoteDeTeste}
	preco := 159.8
	ev.Mensagem.Contexto = protocolo.Contexto{PedidoID: pacoteDeTeste, ItemID: "MLB4012345678", Titulo: "Colchão Casal Molas", Preco: &preco, Moeda: "BRL"}
	if saida {
		ev.Mensagem.Direcao = protocolo.DirecaoSaida
		ev.Mensagem.De = protocolo.Interlocutor{ID: "123456789", Usuario: "TERRANOBRE_IMOVEIS"}
	}
	return ev
}

func (s *suite) estadoDoFio(conv uuid.UUID, externo string) (status string, espera bool) {
	s.T.Helper()
	for _, f := range s.fios(conv).Items {
		if f.ID == externo {
			return string(f.Status), f.AwaitingReply
		}
	}
	s.T.Fatalf("fio %s não encontrado", externo)
	return "", false
}

func TestIntegracoes_PosVendaNaMesmaConversaEAIARespondeUmaMensagemLatin1(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP(), comIA(
		"Oi! Seu pedido “chega” amanhã 🚚.\n\nQualquer dúvida — é só chamar!",
		"O código de rastreio é AB123BR.",
	))
	ctx := context.Background()
	s.mercadoLivreConectado()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','')`, s.ContaID)
	agora := time.Now()
	s.entregar(s.pergunta("111", "Tem em outra cor?", "987654321"))
	s.entregar(s.posVenda("msg-1", "Quando chega o meu colchão?", "987654321", agora, false))
	conv := s.conversaDoComprador("987654321")
	if fios := s.fios(conv); len(fios.Items) != 2 {
		t.Fatalf("a venda e a pergunta do mesmo comprador = %d fios na conversa", len(fios.Items))
	}

	// Só a IA do pós-venda ligada: a pergunta pública espera a equipe, e a IA
	// responde o chat da venda.
	mustExec(t, s.DB, `UPDATE integracao_contas SET ia_ativa=true WHERE account_id=$1`, s.ContaID)
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatal(err)
	}
	env := s.enviados()
	if len(env) != 1 {
		t.Fatalf("envios = %d; queria UMA mensagem (o agente do Mercado Livre aceita uma por vez)", len(env))
	}
	texto := env[0].Texto
	if env[0].Thread != (protocolo.Thread{Tipo: "pos_venda", ID: pacoteDeTeste}) || env[0].Origem != protocolo.OrigemIA {
		t.Errorf("envio = %+v", env[0])
	}
	for _, r := range texto {
		if r > 0xFF {
			t.Fatalf("o texto saiu com %q, fora do Latin-1: %q", r, texto)
		}
	}
	if utf8.RuneCountInString(texto) > 350 || !strings.Contains(texto, `"chega" amanhã.`) || !strings.Contains(texto, "Qualquer dúvida - é só chamar!") {
		t.Errorf("texto = %q", texto)
	}
	if _, espera := s.estadoDoFio(conv, pacoteDeTeste); espera {
		t.Errorf("respondido, o chat da venda ainda espera resposta")
	}
	pedidos := s.OpenAI.Todas()
	ultimo := string(pedidos[len(pedidos)-1].Corpo)
	for _, trecho := range []string{"venda " + pacoteDeTeste, "Colchão Casal Molas", "No máximo 350 caracteres", "uma mensagem por vez", "Sem emojis"} {
		if !strings.Contains(ultimo, trecho) {
			t.Errorf("o prompt não disse %q: %.500s…", trecho, ultimo)
		}
	}

	// Nada novo do comprador: a IA não fala de novo.
	_, _ = s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv)
	if n := len(s.enviados()); n != 1 {
		t.Fatalf("sem mensagem nova, saíram %d", n)
	}
	// O comprador escreve de novo: a IA responde de novo, no mesmo fio.
	s.entregar(s.posVenda("msg-2", "Pode mandar o rastreio?", "987654321", agora.Add(time.Minute), false))
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatal(err)
	}
	if env := s.enviados(); len(env) != 2 || env[1].Texto != "O código de rastreio é AB123BR." {
		t.Fatalf("segunda resposta = %+v", env)
	}
}

func TestIntegracoes_PosVendaRespondidoPeloSiteAssumeEOBloqueioReabre(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	agora := time.Now()
	s.entregar(s.posVenda("msg-1", "Veio com defeito.", "987654321", agora, false))
	conv := s.conversaDoComprador("987654321")
	if _, espera := s.estadoDoFio(conv, pacoteDeTeste); !espera {
		t.Fatalf("a mensagem do comprador não ficou esperando resposta")
	}

	// O vendedor respondeu pelo site: no chat privado, isso é a equipe assumindo.
	s.entregar(s.posVenda("msg-2", "Sinto muito! Vamos trocar.", "", agora.Add(time.Minute), true))
	var human bool
	_ = s.DB.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conv).Scan(&human)
	if !human {
		t.Errorf("a resposta pelo site não passou a conversa para a equipe")
	}
	if _, espera := s.estadoDoFio(conv, pacoteDeTeste); espera {
		t.Errorf("respondido pelo site, o chat ainda espera resposta")
	}

	// A mediação bloqueia; o comprador escrever de novo reabre.
	bloqueio := s.posVenda("x", "", "987654321", agora.Add(2*time.Minute), false)
	bloqueio.ID, bloqueio.Mensagem.ID = "pos-venda-bloqueada:"+pacoteDeTeste+":blocked_by_mediation:1", "pos-venda-bloqueada:"+pacoteDeTeste+":blocked_by_mediation:1"
	bloqueio.Mensagem.Thread.Bloqueada = true
	bloqueio.Mensagem.Thread.Motivo = "Há uma mediação em andamento nesta venda: as mensagens ficam bloqueadas até ela terminar."
	s.entregar(bloqueio)
	if st, _ := s.estadoDoFio(conv, pacoteDeTeste); st != string(gen.ConversationThreadStatusBlocked) {
		t.Fatalf("depois do bloqueio, o fio = %s", st)
	}
	s.entregar(s.posVenda("msg-3", "A mediação acabou, e agora?", "987654321", agora.Add(3*time.Minute), false))
	if st, espera := s.estadoDoFio(conv, pacoteDeTeste); st != string(gen.ConversationThreadStatusOpen) || !espera {
		t.Errorf("depois de o comprador escrever, o fio = %s (espera %v)", st, espera)
	}
}

func TestIntegracoes_AutomacaoFalaNoPosVendaEOPainelRespeitaOLimite(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	s.entregar(s.posVenda("msg-1", "Quando chega?", "987654321", time.Now(), false))
	id := s.conversaDoComprador("987654321")
	conv, err := s.Srv.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: id, AccountID: s.ContaID})
	if err != nil {
		t.Fatal(err)
	}

	// No pós-venda a automação fala (o comprador já escreveu), pela fila da
	// conta do Mercado Livre — não pela de um número de WhatsApp.
	motivo, ok := s.Srv.mensagemDaRegraNaFila(ctx, s.ContaID, conv, "Obrigado pela compra! Chega em 2 dias.")
	if !ok || !strings.Contains(motivo, "fila de envio") {
		t.Errorf("automação no pós-venda = %q, %v", motivo, ok)
	}
	var numero string
	_ = s.DB.QueryRow(ctx, `SELECT numero FROM envios_automaticos WHERE conversation_id=$1`, id).Scan(&numero)
	if !strings.HasPrefix(numero, prefixoFilaIntegracao) {
		t.Errorf("a mensagem entrou na fila %q", numero)
	}

	// A equipe: passou de 350, a tela recebe o porquê.
	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/conversations/"+id.String()+"/messages",
		gen.SendMessageRequest{Body: strings.Repeat("a", 351), IdempotencyKey: ptr("longa")})
	if st != http.StatusBadRequest || !strings.Contains(string(corpo), "350") {
		t.Errorf("mensagem longa no pós-venda = %d %s", st, corpo)
	}
	if n := len(s.enviados()); n != 0 {
		t.Errorf("a mensagem longa foi ao serviço (%d envios)", n)
	}
}
