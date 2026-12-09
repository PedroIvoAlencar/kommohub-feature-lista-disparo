package handlers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// horaCheia devolve um instante alinhado ao relógio global do periódico
// (unix_min % intervalo == 0 para todo intervalo que divide 60). Fixo, não
// time.Now(): o tick recebe `agora` de fora justamente para o teste mandar no
// relógio.
func horaCheia() time.Time {
	return time.Date(2026, 9, 19, 14, 0, 0, 0, time.UTC)
}

// TestPeriodicoRespeitaARecencia_SimulacaoComBanco é a classe das 499
// execuções, travada no gatilho que a produziria de novo.
//
// Uma regra periódica de 60min varre TODAS as conversas da conta a cada rodada
// aprovada. Sem o freio de recência (max(2×janela, intervalo)), cada rodada
// re-disparava para os mesmos leads — foi assim que um lead recebeu a mesma
// reativação 499 vezes em 23 dias, por outro gatilho da mesma família.
func TestPeriodicoRespeitaARecencia_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911116666')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'varre de hora em hora','periodico','{"trigger_type":"periodico","intervalo":{"valor":60,"unidade":"minuto"}}',
		'[]','[{"type":"toggle_agente","enabled":true}]')`, s.ContaID)

	// O corte da recência vem do `agora` INJETADO (automacao_tick.go:141), mas o
	// disparo é gravado com o now() do banco. Um instante fabricado no passado
	// deixaria o corte para trás de qualquer linha real — por isso o teste ancora
	// `agora` no relógio de verdade, truncado à hora cheia para preservar o
	// alinhamento do periódico (unix_min %% 60 == 0).
	agora := time.Now().UTC().Truncate(time.Hour)

	n, err := s.Srv.RodarTickAutomacoes(ctx, s.ContaID, agora, 5*time.Minute)
	if err != nil {
		t.Fatalf("primeiro tick: %v", err)
	}
	if n != 1 {
		t.Fatalf("primeiro tick: disparos = %d, queria 1", n)
	}

	// O agendador sobrepõe rodadas: o MESMO instante aprovado roda de novo no
	// tick seguinte. Sem o razão anti-duplicata, cada sobreposição é um
	// re-disparo.
	n, err = s.Srv.RodarTickAutomacoes(ctx, s.ContaID, agora.Add(time.Minute), 5*time.Minute)
	if err != nil {
		t.Fatalf("segundo tick: %v", err)
	}
	if n != 0 {
		t.Fatalf("tick sobreposto re-disparou (%d) — é a classe das 499 execuções", n)
	}

	// Uma hora depois, a recência expirou: a regra volta a valer. O disparo
	// antigo é ANTEDATADO em vez de esperar — o relógio das escritas não é
	// injetável, e o banco aceita created_at no passado (é o que o tick já faz
	// com messages nos próprios testes).
	mustExec(t, s.DB, `UPDATE automation_dispatches SET created_at = created_at - interval '61 minutes' WHERE account_id=$1`, s.ContaID)
	n, err = s.Srv.RodarTickAutomacoes(ctx, s.ContaID, agora.Add(time.Hour), 5*time.Minute)
	if err != nil {
		t.Fatalf("terceiro tick: %v", err)
	}
	if n != 1 {
		t.Fatalf("depois da recência expirar: disparos = %d, queria 1", n)
	}
}

// TestTickIgnoraConversaPausadaOuComHumano_SimulacaoComBanco: gatilho de TEMPO
// não fala por cima de gente. Pausada ou assumida, a conversa fica fora — falar
// por cima de um vendedor em atendimento é o dano mais visível ao cliente
// final, e foi por isso que 417 de 520 conversas de uma conta real estavam
// fora do alcance de qualquer automação de tempo.
func TestTickIgnoraConversaPausadaOuComHumano_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()

	seed := func(nome string, pausada, humana bool) uuid.UUID {
		id := uuid.New()
		mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, paused, human) VALUES ($1,$2,$3,'5583911117777',$4,$5)`,
			id, s.ContaID, nome, pausada, humana)
		return id
	}
	livre := seed("Livre", false, false)
	seed("Pausada", true, false)
	seed("Assumida", false, true)

	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'varredura','periodico','{"trigger_type":"periodico","intervalo":{"valor":60,"unidade":"minuto"}}',
		'[]','[{"type":"toggle_agente","enabled":true}]')`, s.ContaID)

	n, err := s.Srv.RodarTickAutomacoes(ctx, s.ContaID, horaCheia(), 5*time.Minute)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if n != 1 {
		t.Fatalf("disparos = %d, queria 1 (só a Livre)", n)
	}
	var rotulo string
	if err := s.DB.QueryRow(ctx, `SELECT lead_label FROM automation_runs WHERE account_id=$1`, s.ContaID).Scan(&rotulo); err != nil {
		t.Fatalf("lendo o run: %v", err)
	}
	if rotulo != "Livre" {
		t.Errorf("disparou para %q, queria a Livre (%s)", rotulo, livre)
	}
}

// TestExpedienteSeguraOTickForaDoHorario_SimulacaoComBanco: business_hours_only
// segue o expediente e o FUSO da conta. Mensagem automática às 3h da manhã é
// número bloqueado pelo lead — e o fuso errado erra por horas inteiras.
func TestExpedienteSeguraOTickForaDoHorario_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()

	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, business_start, business_end, timezone) VALUES ($1,'08:00','19:00','America/Sao_Paulo')`,
		s.ContaID)
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911118888')`,
		uuid.New(), s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'varre no expediente','periodico','{"trigger_type":"periodico","business_hours_only":true,"intervalo":{"valor":60,"unidade":"minuto"}}',
		'[]','[{"type":"toggle_agente","enabled":true}]')`, s.ContaID)

	// 02:00 UTC = 23:00 em São Paulo: fora do expediente, nada dispara.
	madrugada := time.Date(2026, 9, 19, 2, 0, 0, 0, time.UTC)
	if n, err := s.Srv.RodarTickAutomacoes(ctx, s.ContaID, madrugada, 5*time.Minute); err != nil || n != 0 {
		t.Fatalf("às 23h de SP: disparos = %d (err %v), queria 0", n, err)
	}

	// 14:00 UTC = 11:00 em São Paulo: dentro do expediente, dispara.
	if n, err := s.Srv.RodarTickAutomacoes(ctx, s.ContaID, horaCheia(), 5*time.Minute); err != nil || n != 1 {
		t.Fatalf("às 11h de SP: disparos = %d (err %v), queria 1", n, err)
	}
}

// TestCooldownDeMensagemAutomaticaValeEntreRegras_SimulacaoComBanco: o cooldown
// de fala automática é por CONVERSA, não por regra. Duas regras mal
// configuradas mirando o mesmo lead não podem significar duas mensagens — cada
// mensagem extra é uma resposta extra com chance de virar card duplicado no
// canal do Kommo. E o freio expira: passado o cooldown, a regra volta a falar.
func TestCooldownDeMensagemAutomaticaValeEntreRegras_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911119999')`,
		conv, s.ContaID)
	// O gatilho é "mensagem recebida": a mensagem do lead existe.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','oi')`, s.ContaID, conv)
	for _, nome := range []string{"boas-vindas", "oferta"} {
		mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
			VALUES ($1,$2,'mensagem_recebida','{"trigger_type":"mensagem_recebida"}','[]',
			'[{"type":"enviar_mensagem","text":"Oi {{nome}}!"}]')`, s.ContaID, nome)
	}

	// Primeira avaliação: as duas regras casam, mas só UMA mensagem sai — a
	// segunda esbarra no cooldown global da conversa, e o histórico diz isso.
	n, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida, buscarConv(t, s.DB, conv), contextoAutomacao{})
	if err != nil {
		t.Fatalf("primeira avaliação: %v", err)
	}
	if n != 2 {
		t.Fatalf("primeira avaliação: %d regras dispararam, queria 2 (as duas casam; o freio é na ação)", n)
	}
	// A mensagem ao lead sai pela fila do número.
	esvaziarFila(t, s, quintaDezHoras)
	if envios := s.WhatsApp.Em("/send/text"); len(envios) != 1 {
		t.Fatalf("saíram %d mensagens, queria 1 — o cooldown não valeu entre regras\n%s", len(envios), s.WhatsApp.resumo())
	}
	var comCooldown int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE account_id=$1 AND NOT ok AND result LIKE '%cooldown%'`, s.ContaID).Scan(&comCooldown); err != nil {
		t.Fatalf("lendo os runs: %v", err)
	}
	if comCooldown != 1 {
		t.Errorf("runs explicando o cooldown = %d, queria 1 — o operador precisa LER por que a regra não falou", comCooldown)
	}

	// Rajada logo em seguida (reentrega, eco): nenhuma regra re-dispara.
	n, err = s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida, buscarConv(t, s.DB, conv), contextoAutomacao{})
	if err != nil {
		t.Fatalf("rajada: %v", err)
	}
	esvaziarFila(t, s, quintaDezHoras.Add(30*time.Minute))
	if n != 0 || s.WhatsApp.Total() != 1 {
		t.Fatalf("rajada re-disparou (regras=%d, envios=%d) — cada evento voltaria a ser um envio", n, s.WhatsApp.Total())
	}

	// O freio expira. Os guards deste caminho usam time.Now() (automacao_orquestra.go:284,
	// automacao_acoes.go:513), então basta antedatar as próprias linhas.
	mustExec(t, s.DB, `UPDATE automation_dispatches SET created_at = created_at - interval '16 minutes' WHERE account_id=$1`, s.ContaID)
	if n, err = s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida, buscarConv(t, s.DB, conv), contextoAutomacao{}); err != nil {
		t.Fatalf("depois do cooldown: %v", err)
	}
	esvaziarFila(t, s, quintaDezHoras.Add(time.Hour))
	if n != 2 || len(s.WhatsApp.Em("/send/text")) != 2 {
		t.Fatalf("depois do cooldown: regras=%d, envios=%d — queria 2 e 2 (o freio não pode ser eterno)", n, s.WhatsApp.Total())
	}
}

// TestAtribuirResponsavelFuncionaEmContaSolo_SimulacaoComBanco: a atribuição
// nativa (assignee_user_id) vive na CONVERSA e não precisa de Kommo. Foi um dos
// cinco defeitos da semana: a ação só conhecia o caminho do CRM e morria em
// conta solo — exatamente a configuração dos clientes menores.
func TestAtribuirResponsavelFuncionaEmContaSolo_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t) // solo de verdade: sem credencial de Kommo, kc chega nil na regra
	ctx := context.Background()

	karol := uuid.New()
	mustExec(t, s.DB, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Karol','x')`,
		karol, "karol-"+karol.String()[:8]+"@suite.teste")
	t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, karol) })
	mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'operator')`, s.ContaID, karol)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911110000')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'campanha da Karol','mensagem_recebida','{"trigger_type":"mensagem_recebida"}','[]',$2)`,
		s.ContaID, `[{"type":"atribuir_responsavel","assignee_user_id":"`+karol.String()+`","somente_se_vago":true}]`)

	if n, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida, buscarConv(t, s.DB, conv), contextoAutomacao{}); err != nil || n != 1 {
		t.Fatalf("avaliação: disparos = %d (err %v), queria 1", n, err)
	}
	var dono uuid.UUID
	if err := s.DB.QueryRow(ctx, `SELECT assignee_user_id FROM conversations WHERE id=$1`, conv).Scan(&dono); err != nil {
		t.Fatalf("lendo o dono: %v", err)
	}
	if dono != karol {
		t.Fatalf("dono = %s, queria a Karol (%s)", dono, karol)
	}
	var resultado string
	var ok bool
	if err := s.DB.QueryRow(ctx, `SELECT result, ok FROM automation_runs WHERE account_id=$1`, s.ContaID).Scan(&resultado, &ok); err != nil {
		t.Fatalf("lendo o run: %v", err)
	}
	if !ok || !strings.Contains(resultado, "Karol") {
		t.Errorf("run = %q (ok=%v) — queria sucesso citando a Karol pelo nome", resultado, ok)
	}

	// somente_se_vago protege quem já assumiu: regra de atribuição re-avalia a
	// CADA evento (o dedup do razão só vale para regra de mensagem), então sem o
	// "vago" cada rodada roubaria o lead de quem o pegou.
	if n, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida, buscarConv(t, s.DB, conv), contextoAutomacao{}); err != nil || n != 1 {
		t.Fatalf("segunda avaliação: disparos = %d (err %v), queria 1", n, err)
	}
	if err := s.DB.QueryRow(ctx, `SELECT assignee_user_id FROM conversations WHERE id=$1`, conv).Scan(&dono); err != nil {
		t.Fatalf("relendo o dono: %v", err)
	}
	if dono != karol {
		t.Errorf("a rodada seguinte trocou o dono para %s — somente_se_vago existe para não roubar lead", dono)
	}
}

// TestNotificarEquipeNaoRepeteNaRajada_SimulacaoComBanco: alerta para a equipe
// também tem freio de 15min por conversa.
//
// O caminho de EVENTO só freava regra que fala com o LEAD, então um lead que
// escrevia "quero fechar" e logo "pode ser amanhã?" fazia a IA classificar as
// duas mensagens como a mesma intenção e a equipe recebia o mesmo alerta duas
// vezes. Alerta repetido é alerta que o time aprende a ignorar.
func TestNotificarEquipeNaoRepeteNaRajada_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911121111')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'avisa a equipe','mensagem_recebida','{"trigger_type":"mensagem_recebida"}','[]',
		'[{"type":"notificar_equipe","channel":"whatsapp","phone":"83999423020","message":"Venda identificada"}]')`,
		s.ContaID)

	// A conversa é lida uma vez: nenhuma ação desta regra a altera, e o que
	// muda entre as rodadas é o livro-razão de disparos.
	linha := buscarConv(t, s.DB, conv)
	avaliar := func(ctx context.Context) int {
		t.Helper()
		n, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida,
			linha, contextoAutomacao{})
		if err != nil {
			t.Fatalf("avaliação: %v", err)
		}
		return n
	}

	if n := avaliar(ctx); n != 1 {
		t.Fatalf("primeira mensagem: disparos = %d, queria 1", n)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 1 {
		t.Fatalf("alertas enviados = %d, queria 1\n%s", n, s.WhatsApp.resumo())
	}

	// A rajada: o lead escreve de novo em seguida. A equipe NÃO pode receber
	// o mesmo alerta outra vez.
	if n := avaliar(ctx); n != 0 {
		t.Fatalf("rajada re-disparou (%d) — a equipe recebe o mesmo alerta duas vezes", n)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 1 {
		t.Errorf("alertas enviados = %d depois da rajada, queria continuar 1\n%s", n, s.WhatsApp.resumo())
	}

	// E o freio expira: passado o cooldown, um novo sinal de venda volta a
	// alertar — o freio não pode virar mordaça.
	mustExec(t, s.DB, `UPDATE automation_dispatches SET created_at = created_at - interval '16 minutes' WHERE account_id=$1`, s.ContaID)
	if n := avaliar(ctx); n != 1 {
		t.Fatalf("depois do cooldown: disparos = %d, queria 1", n)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 2 {
		t.Errorf("alertas enviados = %d, queria 2 — o freio não pode ser eterno", n)
	}
}

// TestAlertaDaEquipeNaoCalaARespostaAoLead_SimulacaoComBanco trava o dano que
// a correção do freio poderia introduzir de tabela: o cooldown GLOBAL de
// fala automática é armado por mensagem AO LEAD. Se avisar a equipe passasse a
// armá-lo, um alerta interno silenciaria a conversa do cliente por 15min.
func TestAlertaDaEquipeNaoCalaARespostaAoLead_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911122222')`,
		conv, s.ContaID)
	// O gatilho é "mensagem recebida": a mensagem do lead existe.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','quero comprar')`, s.ContaID, conv)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'avisa a equipe','mensagem_recebida','{"trigger_type":"mensagem_recebida"}','[]',
		'[{"type":"notificar_equipe","channel":"whatsapp","phone":"83999423020","message":"Venda identificada"}]')`,
		s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'responde o lead','mensagem_recebida','{"trigger_type":"mensagem_recebida"}','[]',
		'[{"type":"enviar_mensagem","text":"Já te respondo, {{nome}}!"}]')`, s.ContaID)

	if _, err := s.Srv.AvaliarAutomacoes(ctx, s.ContaID, gen.TriggerTypeMensagemRecebida,
		buscarConv(t, s.DB, conv), contextoAutomacao{}); err != nil {
		t.Fatalf("avaliação: %v", err)
	}

	// Duas saídas: o alerta para a equipe (direto) e a resposta para o lead
	// (pela fila do número). Se o alerta tivesse armado o cooldown global, a
	// resposta ao lead teria sido pulada.
	esvaziarFila(t, s, quintaDezHoras)
	envios := s.WhatsApp.Em("/send/text")
	if len(envios) != 2 {
		t.Fatalf("envios = %d, queria 2 (alerta da equipe + resposta ao lead)\n%s", len(envios), s.WhatsApp.resumo())
	}
	var paraLead bool
	for _, e := range envios {
		if corpo := e.JSON(t); corpo["number"] == "5583911122222" {
			paraLead = true
		}
	}
	if !paraLead {
		t.Error("o lead não recebeu a resposta — o alerta interno calou a conversa dele")
	}
}
