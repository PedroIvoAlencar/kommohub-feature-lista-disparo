package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo/contrato"
)

// As perguntas dos anúncios do Mercado Livre pela pilha de produção: o evento
// que o serviço entrega vira conversa e fio; a resposta (da IA ou da equipe)
// sai pelo serviço, uma só, no fio certo.

// mercadoLivreConectado liga a integração e conecta o vendedor da fixture.
func (s *suite) mercadoLivreConectado() {
	s.T.Helper()
	s.ligarMercadoLivre()
	if st, corpo := s.entregarEvento(s.eventoDeConexao("conexao:123456789:conectada:1", protocolo.ConexaoConectada)); st != http.StatusOK {
		s.T.Fatalf("conectar = %d %s", st, corpo)
	}
}

// pergunta é o evento da fixture com a pergunta e o comprador dados.
func (s *suite) pergunta(id, texto, comprador string) protocolo.Evento {
	s.T.Helper()
	var ev protocolo.Evento
	if err := json.Unmarshal(contrato.Fixture("evento_pergunta"), &ev); err != nil {
		s.T.Fatal(err)
	}
	ev.ID = "pergunta:" + id
	ev.ContaID = s.ContaID
	ev.Em = time.Now()
	ev.Mensagem.ID = ev.ID
	ev.Mensagem.Thread.ID = id
	ev.Mensagem.Texto = texto
	ev.Mensagem.De.ID = comprador
	return ev
}

func (s *suite) entregar(ev protocolo.Evento) {
	s.T.Helper()
	if st, corpo := s.entregarEvento(ev); st != http.StatusOK {
		s.T.Fatalf("evento %s = %d %s", ev.ID, st, corpo)
	}
}

func (s *suite) conversaDoComprador(comprador string) uuid.UUID {
	s.T.Helper()
	var id uuid.UUID
	if err := s.DB.QueryRow(context.Background(), `SELECT id FROM conversations
		WHERE account_id=$1 AND canal='mercadolivre' AND integracao_usuario_id=$2`, s.ContaID, comprador).Scan(&id); err != nil {
		s.T.Fatalf("conversa do comprador %s: %v", comprador, err)
	}
	return id
}

func (s *suite) fios(conv uuid.UUID) gen.ConversationThreadList {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/threads", nil)
	if st != http.StatusOK {
		s.T.Fatalf("fios = %d %s", st, corpo)
	}
	var out gen.ConversationThreadList
	_ = json.Unmarshal(corpo, &out)
	return out
}

// enviados são os pedidos de envio que chegaram ao serviço.
func (s *suite) enviados() []protocolo.PedidoDeEnvio {
	s.T.Helper()
	var out []protocolo.PedidoDeEnvio
	for _, r := range s.Integracao.gravador.Em("/interno/contas/" + s.ContaID.String() + "/enviar") {
		var p protocolo.PedidoDeEnvio
		_ = json.Unmarshal(r.Corpo, &p)
		out = append(out, p)
	}
	return out
}

func TestIntegracoes_PerguntaViraConversaSemCardEComOAnuncio(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()

	ev := s.pergunta("111", "Aceita financiamento pela Caixa?", "987654321")
	s.entregar(ev)
	s.entregar(ev) // reentrega: nada duplica
	conv := s.conversaDoComprador("987654321")

	var usuario, nome string
	var lead *int64
	_ = s.DB.QueryRow(ctx, `SELECT integracao_usuario, name, external_lead_id FROM conversations WHERE id=$1`, conv).Scan(&usuario, &nome, &lead)
	if usuario != "joao.compras88" || nome != "joao.compras88" || lead != nil {
		t.Errorf("conversa = apelido %q, nome %q, card %v; queria o apelido e sem card", usuario, nome, lead)
	}

	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/messages", nil)
	var pagina gen.MessagePage
	_ = json.Unmarshal(corpo, &pagina)
	if st != http.StatusOK || len(pagina.Items) != 1 {
		t.Fatalf("mensagens = %d %s", st, corpo)
	}
	m := pagina.Items[0]
	if m.Type != gen.MessageTypeQuestion || m.Thread == nil || m.Thread.Type != "pergunta" || m.Thread.ID != "111" ||
		m.Context == nil || m.Context.Title == nil || !strings.Contains(*m.Context.Title, "Chácara") || m.Context.Price == nil || *m.Context.Price != 79900 {
		t.Errorf("pergunta na thread = %s", corpo)
	}

	fios := s.fios(conv)
	if len(fios.Items) != 1 || fios.Items[0].Status != gen.ConversationThreadStatusOpen || !fios.Items[0].Public ||
		!fios.Items[0].SingleReply || fios.Items[0].MaxChars != 2000 || fios.Next == nil || fios.Next.ID != "111" {
		t.Errorf("fios = %+v", fios)
	}

	// Outra pergunta do mesmo comprador: a mesma conversa, outro fio.
	s.entregar(s.pergunta("112", "Tem escritura?", "987654321"))
	if fios := s.fios(conv); len(fios.Items) != 2 || fios.Next.ID != "111" {
		t.Errorf("com duas perguntas, a próxima a responder = %+v", fios.Next)
	}

	// O inbox filtra por canal no servidor, e a conversa diz o canal e a origem.
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/conversations?channel=mercadolivre", nil)
	var lista gen.ConversationPage
	_ = json.Unmarshal(corpo, &lista)
	if st != http.StatusOK || len(lista.Items) != 1 {
		t.Fatalf("lista do Mercado Livre = %d %s", st, corpo)
	}
	c := lista.Items[0]
	if c.Channel == nil || *c.Channel != gen.ConversationChannelMercadolivre || c.IntegrationUsername == nil ||
		*c.IntegrationUsername != "joao.compras88" || c.Origin == nil || *c.Origin != gen.LeadOriginMercadolivre {
		t.Errorf("conversa na lista = %s", corpo)
	}
	_, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/conversations?channel=whatsapp", nil)
	_ = json.Unmarshal(corpo, &lista)
	if len(lista.Items) != 0 {
		t.Errorf("filtro de WhatsApp trouxe a conversa do Mercado Livre: %s", corpo)
	}
}

func TestIntegracoes_IARespondeAPerguntaSoComOInterruptorDoPublico(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP(), comIA(
		"Aceitamos, sim!\n\nA chácara tem *escritura* registrada.",
		"Tem escritura, sim.",
	))
	ctx := context.Background()
	s.mercadoLivreConectado()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','')`, s.ContaID)
	s.entregar(s.pergunta("111", "Aceita financiamento pela Caixa?", "987654321"))
	s.entregar(s.pergunta("112", "Tem escritura?", "987654321"))
	conv := s.conversaDoComprador("987654321")

	// Os interruptores nascem desligados: a IA não responde no anúncio.
	_, _ = s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv)
	if n := len(s.enviados()); n != 0 {
		t.Fatalf("com a IA desligada, saíram %d respostas", n)
	}
	// Ligar a IA do privado não liga a do público.
	mustExec(t, s.DB, `UPDATE integracao_contas SET ia_ativa=true WHERE account_id=$1`, s.ContaID)
	_, _ = s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv)
	if n := len(s.enviados()); n != 0 {
		t.Fatalf("com só a IA do pós-venda ligada, saíram %d respostas na pergunta", n)
	}

	mustExec(t, s.DB, `UPDATE integracao_contas SET ia_em_publico=true WHERE account_id=$1`, s.ContaID)
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatal(err)
	}
	env := s.enviados()
	if len(env) != 1 {
		t.Fatalf("respostas = %d; queria UMA (a pergunta aceita uma resposta só)", len(env))
	}
	// A mais antiga primeiro, inteira numa mensagem, sem a formatação.
	if env[0].Thread != (protocolo.Thread{Tipo: "pergunta", ID: "111"}) || env[0].Origem != protocolo.OrigemIA ||
		env[0].Texto != "Aceitamos, sim!\n\nA chácara tem escritura registrada." || env[0].ContaExterna != "123456789" {
		t.Errorf("envio = %+v", env[0])
	}
	var status string
	_ = s.DB.QueryRow(ctx, `SELECT status FROM integracao_threads WHERE conversation_id=$1 AND externo='111'`, conv).Scan(&status)
	if status != "respondida" {
		t.Errorf("fio respondido = %q", status)
	}
	var fio, externo string
	_ = s.DB.QueryRow(ctx, `SELECT thread_externo, coalesce(external_id,'') FROM messages WHERE conversation_id=$1 AND author='ai'`, conv).Scan(&fio, &externo)
	if fio != "pergunta:111" || externo != "mercadolivre:resposta-111" {
		t.Errorf("resposta na thread = fio %q, id %q", fio, externo)
	}

	// O modelo soube que é público e o que respondia.
	pedidos := s.OpenAI.Todas()
	ultimo := string(pedidos[len(pedidos)-1].Corpo)
	for _, trecho := range []string{"Canal: Mercado Livre", "PÚBLICA", "Aceita financiamento pela Caixa?", "No máximo 2000 caracteres", "Chácara"} {
		if !strings.Contains(ultimo, trecho) {
			t.Errorf("o prompt não disse %q: %.400s…", trecho, ultimo)
		}
	}
	if strings.Contains(ultimo, `"enviar_produto"`) || strings.Contains(ultimo, `"agendar_followup"`) {
		t.Errorf("a pergunta pública não aceita foto nem cadência, e a ferramenta foi oferecida")
	}

	// O próximo turno responde a próxima pergunta.
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatal(err)
	}
	if env := s.enviados(); len(env) != 2 || env[1].Thread.ID != "112" {
		t.Fatalf("segunda resposta = %+v", env)
	}
	// Sem pergunta esperando, o turno não fala.
	_, _ = s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv)
	if n := len(s.enviados()); n != 2 {
		t.Errorf("sem pergunta aberta, saíram %d respostas", n)
	}
}

func TestIntegracoes_EquipeRespondeAPerguntaEscolhidaUmaVez(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	s.entregar(s.pergunta("111", "Aceita troca?", "987654321"))
	s.entregar(s.pergunta("112", "Tem escritura?", "987654321"))
	conv := s.conversaDoComprador("987654321")
	caminho := "/accounts/" + s.ContaID.String() + "/conversations/" + conv.String() + "/messages"

	nao := false
	pedido := gen.SendMessageRequest{
		Body: "Tem escritura, sim.", IdempotencyKey: ptr("tela-1"), Takeover: &nao,
		Thread: &gen.MessageThread{Type: "pergunta", ID: "112"},
	}
	st, corpo := s.fazerJSON(http.MethodPost, caminho, pedido)
	if st != http.StatusCreated {
		t.Fatalf("responder = %d %s", st, corpo)
	}
	var m gen.Message
	_ = json.Unmarshal(corpo, &m)
	if m.Thread == nil || m.Thread.ID != "112" {
		t.Errorf("mensagem = %s", corpo)
	}
	// A tela repete com a mesma chave: não sai de novo.
	if st, _ := s.fazerJSON(http.MethodPost, caminho, pedido); st != http.StatusCreated {
		t.Errorf("repetição = %d", st)
	}
	env := s.enviados()
	if len(env) != 1 || env[0].Thread.ID != "112" || env[0].Origem != protocolo.OrigemHumano || env[0].Idempotencia != "idem:tela-1" {
		t.Fatalf("envios = %+v", env)
	}
	var human bool
	_ = s.DB.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conv).Scan(&human)
	if human {
		t.Errorf("takeover=false assumiu a conversa")
	}

	// Responder de novo a mesma pergunta: ela não espera mais.
	pedido.IdempotencyKey = ptr("tela-2")
	if st, corpo := s.fazerJSON(http.MethodPost, caminho, pedido); st != http.StatusConflict || !strings.Contains(string(corpo), "já foi respondida") {
		t.Errorf("responder pergunta respondida = %d %s", st, corpo)
	}

	// A plataforma recusa (alguém respondeu pelo site antes): a recusa vai
	// para a tela como veio, e o fio deixa de esperar.
	s.Integracao.mu.Lock()
	s.Integracao.enviarResp = func(protocolo.PedidoDeEnvio) (int, any) {
		return http.StatusConflict, protocolo.Erro{Codigo: protocolo.ErroJaRespondida,
			Mensagem: "Esta pergunta já foi respondida no Mercado Livre — a resposta aparece na conversa."}
	}
	s.Integracao.mu.Unlock()
	st, corpo = s.fazerJSON(http.MethodPost, caminho, gen.SendMessageRequest{Body: "Aceitamos.", IdempotencyKey: ptr("tela-3"), Takeover: &nao})
	if st != http.StatusConflict || !strings.Contains(string(corpo), "já foi respondida no Mercado Livre") {
		t.Errorf("recusa da plataforma = %d %s", st, corpo)
	}
	if fios := s.fios(conv); fios.Next != nil {
		t.Errorf("depois da recusa, ainda há pergunta a responder: %+v", fios.Next)
	}
}

func TestIntegracoes_RespostaNoSiteEPerguntaEncerrada(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	s.entregar(s.pergunta("111", "Aceita troca?", "987654321"))
	s.entregar(s.pergunta("112", "Qual o menor preço?", "987654321"))
	conv := s.conversaDoComprador("987654321")

	// O vendedor respondeu pelo site.
	resposta := s.pergunta("111", "Não aceitamos troca.", "123456789")
	resposta.ID, resposta.Mensagem.ID = "resposta:111", "resposta:111"
	resposta.Mensagem.Direcao = protocolo.DirecaoSaida
	s.entregar(resposta)
	var autor, fio string
	_ = s.DB.QueryRow(ctx, `SELECT author, thread_externo FROM messages WHERE external_id='mercadolivre:resposta:111'`).Scan(&autor, &fio)
	if autor != "human" || fio != "pergunta:111" {
		t.Errorf("resposta pelo site = autor %q, fio %q", autor, fio)
	}
	var human bool
	_ = s.DB.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conv).Scan(&human)
	if human {
		t.Errorf("responder uma pergunta pelo site tirou a conversa inteira da IA")
	}

	// A outra pergunta foi apagada.
	fechada := s.pergunta("112", "", "987654321")
	fechada.ID, fechada.Mensagem.ID = "pergunta-encerrada:112", "pergunta-encerrada:112"
	fechada.Mensagem.Thread.Encerrada = true
	fechada.Mensagem.Thread.Motivo = "A pergunta foi apagada no Mercado Livre."
	s.entregar(fechada)

	fios := s.fios(conv)
	estados := map[string]gen.ConversationThreadStatus{}
	for _, f := range fios.Items {
		estados[f.ID] = f.Status
	}
	if estados["111"] != gen.ConversationThreadStatusAnswered || estados["112"] != gen.ConversationThreadStatusClosed || fios.Next != nil {
		t.Errorf("fios = %+v (próximo %+v)", estados, fios.Next)
	}
	var evento string
	_ = s.DB.QueryRow(ctx, `SELECT body FROM messages WHERE conversation_id=$1 AND type='event'`, conv).Scan(&evento)
	if evento != "A pergunta foi apagada no Mercado Livre." {
		t.Errorf("evento na thread = %q", evento)
	}

	// Encerramento de pergunta que nunca chegou não abre conversa.
	nunca := s.pergunta("999", "", "555")
	nunca.ID, nunca.Mensagem.ID = "pergunta-encerrada:999", "pergunta-encerrada:999"
	nunca.Mensagem.Thread.Bloqueada = true
	s.entregar(nunca)
	var n int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1 AND integracao_usuario_id='555'`, s.ContaID).Scan(&n)
	if n != 0 {
		t.Errorf("encerramento sem pergunta criou %d conversas", n)
	}
}

func TestIntegracoes_AutomacaoECadenciaNaoRespondemPergunta(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	ctx := context.Background()
	s.mercadoLivreConectado()
	s.entregar(s.pergunta("111", "Aceita troca?", "987654321"))
	conv, err := s.Srv.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: s.conversaDoComprador("987654321"), AccountID: s.ContaID})
	if err != nil {
		t.Fatal(err)
	}

	motivo, ok := s.Srv.mensagemDaRegraNaFila(ctx, s.ContaID, conv, "Oi! Vi sua pergunta.")
	if ok || !strings.Contains(motivo, "automações e cadências não respondem") {
		t.Errorf("automação na pergunta = %q, %v", motivo, ok)
	}
	if n := len(s.enviados()); n != 0 {
		t.Errorf("a automação mandou %d mensagens", n)
	}
	// Áudio e anexo: a pergunta é só texto.
	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.ID.String()+"/messages",
		gen.SendMessageRequest{Body: "x", Type: ptr(gen.MessageTypeImage)})
	if st != http.StatusBadRequest {
		t.Errorf("imagem na pergunta = %d %s", st, corpo)
	}
}

func ptr[T any](v T) *T { return &v }
