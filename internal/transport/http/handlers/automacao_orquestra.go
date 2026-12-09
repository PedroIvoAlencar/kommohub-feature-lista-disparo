package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// contextoEvento é o que o evento (webhook/worker) traz sobre o que aconteceu.
// As entidades chegam por id EXTERNO do Kommo — o motor reverte para id local
// (as condições comparam por id local, a fonte da verdade nossa).
type contextoEvento struct {
	Mensagem          string  `json:"message,omitempty"`
	HorasSemResposta  float64 `json:"hours_no_reply,omitempty"`
	FunilExternoID    *int64  `json:"pipeline_external_id,omitempty"`
	EtapaExternaID    *int64  `json:"stage_external_id,omitempty"`
	EtapaAntExternaID *int64  `json:"prev_stage_external_id,omitempty"`
	TagsExternas      []int64 `json:"tag_external_ids,omitempty"`
}

// RodarAutomacoesDoEvento é a porta de entrada do worker: carrega a conversa,
// monta o contexto a partir do evento e avalia as regras. gatilho é o
// trigger_type cru (string) que veio na fila.
func (s *Servidor) RodarAutomacoesDoEvento(ctx context.Context, contaID uuid.UUID, gatilho string, conversaID uuid.UUID, contextoRaw json.RawMessage) (int, error) {
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conversaID, AccountID: contaID})
	if err != nil {
		return 0, fmt.Errorf("conversa %s do evento não encontrada: %w", conversaID, err)
	}

	var ev contextoEvento
	if len(contextoRaw) > 0 {
		_ = json.Unmarshal(contextoRaw, &ev)
	}
	return s.AvaliarAutomacoes(ctx, contaID, gen.TriggerType(gatilho), conv, s.montarContextoAutomacao(ctx, contaID, conv, ev))
}

// montarContextoAutomacao traduz o evento no contexto que o avaliador entende,
// revertendo os ids externos do Kommo para os ids locais. Entidade que não casa
// com nada local fica de fora — a condição sobre ela simplesmente não bate.
func (s *Servidor) montarContextoAutomacao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev contextoEvento) contextoAutomacao {
	c := contextoAutomacao{
		Mensagem:         ev.Mensagem,
		NomeLead:         conv.Name,
		HorasSemResposta: ev.HorasSemResposta,
		TagsAtuais:       map[uuid.UUID]bool{},
		Campos:           map[uuid.UUID]string{},
	}

	if ev.FunilExternoID != nil {
		if f, err := s.q().BuscarFunilPorExternoV1(ctx, dbv1.BuscarFunilPorExternoV1Params{AccountID: contaID, ExternalID: ev.FunilExternoID}); err == nil {
			c.FunilID = f.ID
		}
	}
	if ev.EtapaExternaID != nil {
		// Com o funil no evento, casa pelo PAR: 142/143 (ganha/perdida) são os
		// mesmos ids em todo funil da conta, e sozinhos apontariam para o funil
		// errado — a condição de etapa da regra casaria com outro funil.
		if ev.FunilExternoID != nil {
			if e, err := s.q().BuscarEtapaDoCardV1(ctx, dbv1.BuscarEtapaDoCardV1Params{
				AccountID: contaID, FunilExterno: ev.FunilExternoID, EtapaExterna: ev.EtapaExternaID,
			}); err == nil {
				c.EtapaID = e.ID
			}
		}
		if c.EtapaID == uuid.Nil {
			if e, err := s.q().BuscarEtapaPorExternoV1(ctx, dbv1.BuscarEtapaPorExternoV1Params{AccountID: contaID, ExternalID: ev.EtapaExternaID}); err == nil {
				c.EtapaID = e.ID
			}
		}
	}
	if ev.EtapaAntExternaID != nil {
		if e, err := s.q().BuscarEtapaPorExternoV1(ctx, dbv1.BuscarEtapaPorExternoV1Params{AccountID: contaID, ExternalID: ev.EtapaAntExternaID}); err == nil {
			c.EtapaAnteriorID = e.ID
		}
	}
	// Sem etapa vinda do evento (é o caso do tick periódico), a etapa vem do
	// ESTADO da conversa — o funil/etapa que o sync gravou por nome. Sem isto,
	// uma condição de etapa numa regra periódica nunca casaria (EtapaID ficaria
	// nulo), e "revalidar só os leads na etapa X" seria impossível de escrever.
	if c.EtapaID == uuid.Nil && conv.Stage != "" {
		if e, err := s.q().BuscarEtapaPorNomeV1(ctx, dbv1.BuscarEtapaPorNomeV1Params{
			AccountID: contaID, Funil: conv.Funnel, Etapa: conv.Stage,
		}); err == nil {
			c.EtapaID = e.ID
		}
	}
	// Rede de segurança: conversa sem funil/etapa gravados (toda a base criada
	// pela ingestão da v2 antes de passarmos a gravá-los) ficava invisível para
	// qualquer regra com condição de etapa — a Revalidar diária pulava o lead sem
	// dizer nada. Aqui vamos perguntar ao CRM onde o card está e, de quebra,
	// gravamos na conversa para as próximas rodadas não pagarem essa chamada.
	if c.EtapaID == uuid.Nil && conv.ExternalLeadID != nil {
		if kc, err := s.clienteKommo(ctx, contaID); err == nil {
			if funil, etapa, ok := s.EtapaDoCard(ctx, contaID, kc, *conv.ExternalLeadID); ok {
				if e, err := s.q().BuscarEtapaPorNomeV1(ctx, dbv1.BuscarEtapaPorNomeV1Params{
					AccountID: contaID, Funil: funil, Etapa: etapa,
				}); err == nil {
					c.EtapaID = e.ID
				}
				if err := s.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
					ID: conv.ID, AccountID: contaID, Funnel: funil, Stage: etapa,
				}); err != nil {
					s.log.WarnContext(ctx, "não consegui gravar a etapa da conversa", "conversa", conv.ID, "err", err)
				}
			}
		}
	}
	for _, tx := range ev.TagsExternas {
		externo := tx
		if t, err := s.q().BuscarTagPorExternoV1(ctx, dbv1.BuscarTagPorExternoV1Params{AccountID: contaID, ExternalID: &externo}); err == nil {
			c.TagsAtuais[t.ID] = true
		}
	}
	return c
}

// dispararMensagemEnviada roda as automações de "mensagem enviada" — cada
// mensagem que NÓS mandamos ao lead: pelo painel, pela IA ou pelo celular.
// Mensagem enviada POR automação ou por cadência não dispara, de propósito:
// regra de mensagem enviada com ação de enviar mensagem seria o laço infinito.
func (s *Servidor) dispararMensagemEnviada(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, texto string) {
	if _, err := s.AvaliarAutomacoes(ctx, contaID, gen.TriggerTypeMensagemEnviada, conv,
		s.montarContextoAutomacao(ctx, contaID, conv, contextoEvento{Mensagem: texto})); err != nil {
		s.log.WarnContext(ctx, "automações de mensagem enviada falharam", "conversa", conv.ID, "err", err)
	}
}

// AvaliarAutomacoes é o coração do motor: dado um gatilho e o estado da conversa,
// varre as regras ativas da conta, dispara as que casam (gatilho + condições) e
// executa suas ações — cada ação de card mira o alvo mais antigo.
//
// O contexto (contextoAutomacao) chega pronto de quem conhece o evento — o
// consumidor do webhook/worker o monta a partir do que aconteceu. Assim o motor
// não precisa saber de onde veio a mensagem ou a mudança de etapa.
//
// Devolve quantas regras dispararam. Erros de uma regra não abortam as outras: o
// resultado (bom ou ruim) vai para automation_runs, que é o histórico que o
// painel mostra.
func (s *Servidor) AvaliarAutomacoes(ctx context.Context, contaID uuid.UUID, gatilho gen.TriggerType, conv dbv1.Conversation, ctxAuto contextoAutomacao) (int, error) {
	regras, err := s.q().ListarAutomacoesV1(ctx, contaID)
	if err != nil {
		return 0, err
	}

	// O instante do gatilho é UM só para toda a avaliação: se cada condição
	// chamasse time.Now(), duas regras na mesma passada poderiam discordar sobre
	// uma tarefa que vence agora.
	if ctxAuto.Agora.IsZero() {
		ctxAuto.Agora = time.Now()
	}

	var leituras leiturasSobDemanda
	disparadas := 0
	for _, r := range regras {
		if !r.Active || r.TriggerType != string(gatilho) {
			continue
		}

		conds := condicoesDaRegra(r.Conditions)
		s.completarContexto(ctx, contaID, conv, conds, &ctxAuto, &leituras)
		if !avaliarCondicoes(conds, ctxAuto) {
			continue
		}

		// Anti-duplicata estrutural do caminho de EVENTO: regra cujo efeito
		// alguém VÊ não re-dispara na mesma conversa dentro do cooldown, não
		// importa quantos eventos cheguem (rajada de mensagens do lead, eco,
		// reentrega). Sem isto, cada evento era um envio — e cada envio, uma
		// resposta com chance de virar card duplicado no canal do Kommo.
		// (No caminho de TEMPO o tick já freia toda regra, seja qual for a ação.)
		if regraNaoPodeRepetir(acoesDaRegra(r.Actions)) && s.regraDisparouHaPouco(ctx, contaID, r.ID, conv.ID) {
			continue
		}

		s.dispararRegra(ctx, contaID, conv, s.kommoParaAcoes(ctx, contaID, &leituras), r)
		disparadas++
	}

	return disparadas, nil
}

// leiturasSobDemanda guarda o que uma avaliação buscou além do evento — o
// cliente do Kommo, as tarefas e o dono do card, o resumo —, para cada leitura
// acontecer no máximo uma vez e só se alguma regra pedir.
type leiturasSobDemanda struct {
	kc        account.KommoClient
	errKC     error
	kcTentado bool

	tarefasLidas    bool
	responsavelLido bool
	resumoLido      bool
}

// kommoDaAvaliacao monta o cliente do Kommo na primeira vez que alguém precisa
// dele: a maioria dos ticks não dispara nada, e montar o cliente custa uma
// leitura de credenciais.
func (s *Servidor) kommoDaAvaliacao(ctx context.Context, contaID uuid.UUID, l *leiturasSobDemanda) account.KommoClient {
	if !l.kcTentado {
		l.kcTentado = true
		l.kc, l.errKC = s.clienteKommo(ctx, contaID)
	}
	return l.kc
}

// kommoParaAcoes é o cliente que vai para as ações da regra que disparou. O
// aviso sai só quando é a execução que descobre que a conta não tem cliente —
// se uma condição já tentou, o problema não é novidade desta regra.
func (s *Servidor) kommoParaAcoes(ctx context.Context, contaID uuid.UUID, l *leiturasSobDemanda) account.KommoClient {
	tentaAgora := !l.kcTentado
	kc := s.kommoDaAvaliacao(ctx, contaID, l)
	if tentaAgora && kc == nil {
		s.log.WarnContext(ctx, "sem cliente Kommo; ações de card não vão executar", "conta", contaID, "err", l.errKC)
	}
	return kc
}

// completarContexto busca o que as condições desta regra perguntam e o evento
// não trouxe. Cada leitura acontece uma vez por avaliação, guardada em l, e o
// contexto acumula o que já foi lido para as regras seguintes.
func (s *Servidor) completarContexto(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, conds []gen.AutomationCondition, ctxAuto *contextoAutomacao, l *leiturasSobDemanda) {
	// As tarefas do card só são lidas se alguma regra perguntar por elas, e
	// no máximo uma vez por avaliação. É uma ida ao CRM por conversa: com o
	// tick passando por centena e meia delas de hora em hora, cobrar isso de
	// quem não usa estouraria o orçamento de ~7 req/s da conta à toa.
	if usaTarefa(conds) && !l.tarefasLidas {
		l.tarefasLidas = true
		if kc := s.kommoDaAvaliacao(ctx, contaID, l); kc != nil && conv.ExternalLeadID != nil {
			if ts, err := kc.TarefasDoLead(ctx, *conv.ExternalLeadID, true); err == nil {
				ctxAuto.TarefasAbertas = ts
			} else {
				s.log.WarnContext(ctx, "não li as tarefas do card; condições de tarefa não vão casar",
					"conversa", conv.ID, "lead", *conv.ExternalLeadID, "err", err)
			}
		}
	}

	// O dono do card e o último resumo seguem a mesma regra das tarefas: só
	// são lidos se alguma condição perguntar, e uma vez por avaliação.
	if usaResponsavel(conds) && !l.responsavelLido {
		l.responsavelLido = true
		if kc := s.kommoDaAvaliacao(ctx, contaID, l); kc != nil && conv.ExternalLeadID != nil {
			if lead, err := kc.LeadPorID(ctx, *conv.ExternalLeadID); err == nil {
				ctxAuto.ResponsavelID = lead.ResponsavelExternoID
			} else {
				s.log.WarnContext(ctx, "não li o responsável do card; condição de responsável não vai casar",
					"conversa", conv.ID, "lead", *conv.ExternalLeadID, "err", err)
			}
		}
	}
	// A intenção é a única leitura que custa IA, então segue a mesma regra das
	// outras: só quando a regra pergunta. O mapa vive no contexto e é
	// reaproveitado — duas regras pedindo "fechamento de venda" na mesma
	// avaliação classificam uma vez só.
	if pedidas := intencoesPendentes(intencoesPedidas(conds), ctxAuto.Intencoes); len(pedidas) > 0 {
		if vereditos := s.classificarIntencoes(ctx, contaID, ctxAuto.Mensagem, pedidas); len(vereditos) > 0 {
			if ctxAuto.Intencoes == nil {
				ctxAuto.Intencoes = map[string]bool{}
			}
			for k, v := range vereditos {
				ctxAuto.Intencoes[k] = v
			}
		}
	}
	if usaResumo(conds) && !l.resumoLido {
		l.resumoLido = true
		if r, err := s.q().UltimoResumoDaConversaV1(ctx, dbv1.UltimoResumoDaConversaV1Params{
			AccountID: contaID, ConversationID: pgUUID(conv.ID),
		}); err == nil {
			ctxAuto.Resumo = &r
		}
		// Conversa sem resumo não é erro: é o estado normal antes de a IA
		// resumir. O contexto fica nulo e comparaResumo devolve falso.
	}
}

// cooldownDisparo é a recência mínima entre disparos da MESMA regra na MESMA
// conversa (caminho de evento) e entre mensagens automáticas de QUALQUER
// origem na mesma conversa. Quinze minutos: maior que qualquer rajada/eco,
// menor que qualquer cadência legítima.
const cooldownDisparo = 15 * time.Minute

// regraDisparouHaPouco consulta o livro-razão de disparos. Falha ABERTA (a
// tabela pode ainda não existir numa instalação sem o -ddl): sem o razão, vale
// só a guarda antiga por lead_label do tick — o comportamento de antes.
func (s *Servidor) regraDisparouHaPouco(ctx context.Context, contaID, regraID, conversaID uuid.UUID) bool {
	n, err := s.q().ContarDisparosRecentesDaRegraV1(ctx, dbv1.ContarDisparosRecentesDaRegraV1Params{
		AccountID: contaID, RuleID: pgUUID(regraID), ConversationID: conversaID,
		Desde: pgTimestamptz(time.Now().Add(-cooldownDisparo)),
	})
	return err == nil && n > 0
}

// regraNaoPodeRepetir diz se a regra tem ação que não pode sair duas vezes
// para a mesma conversa dentro do cooldown: falar com o lead e avisar a
// equipe. O lead recebe a mesma frase duas vezes; a equipe, o mesmo alerta —
// e alerta repetido é alerta que o time aprende a ignorar.
//
// É uma função SEPARADA de regraTemAcaoDeMensagem de propósito. Aquela
// responde outra pergunta — "esta ação falou com o LEAD?" — e a resposta dela
// vira o message_sent do razão, que cala a conversa por 15 minutos. Avisar a
// equipe entrando lá silenciaria a resposta ao cliente por causa de um alerta
// interno, que é o oposto do que se quer.
func regraNaoPodeRepetir(acoes []gen.AutomationAction) bool {
	for _, ac := range acoes {
		if tipo, err := ac.Discriminator(); err == nil {
			switch gen.ActionType(tipo) {
			case gen.ActionTypeEnviarMensagem, gen.ActionTypeEnviarMensagemIa, gen.ActionTypeNotificarEquipe:
				return true
			}
		}
	}
	return false
}

// regraTemAcaoDeMensagem diz se alguma ação da regra fala com o lead.
func regraTemAcaoDeMensagem(acoes []gen.AutomationAction) bool {
	for _, ac := range acoes {
		if tipo, err := ac.Discriminator(); err == nil {
			at := gen.ActionType(tipo)
			if at == gen.ActionTypeEnviarMensagem || at == gen.ActionTypeEnviarMensagemIa {
				return true
			}
		}
	}
	return false
}

// dispararRegra executa as ações de UMA regra sobre a conversa e registra o
// resultado (run no histórico + contador). É o miolo compartilhado entre o
// caminho por evento (AvaliarAutomacoes) e o tick — que casa a regra pela
// própria janela de tempo antes de chegar aqui.
func (s *Servidor) dispararRegra(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, r dbv1.AutomationRule) {
	acoes := acoesDaRegra(r.Actions)

	resultado, ok, enviouMensagem := s.executarRegra(ctx, contaID, conv, kc, acoes)
	_ = s.q().RegistrarRunAutomacaoV1(ctx, dbv1.RegistrarRunAutomacaoV1Params{
		AccountID: contaID, RuleID: r.ID, LeadLabel: conv.Name, Result: resultado, Ok: ok,
	})
	_ = s.q().IncrementarExecAutomacaoV1(ctx, dbv1.IncrementarExecAutomacaoV1Params{ID: r.ID, AccountID: contaID})
	// O livro-razão anti-duplicata: identidade por CONVERSA (o run acima guarda
	// só o nome, que se repete). Melhor-esforço — sem a tabela, valem as
	// guardas antigas.
	if err := s.q().RegistrarDisparoV1(ctx, dbv1.RegistrarDisparoV1Params{
		AccountID: contaID, ConversationID: conv.ID, RuleID: pgUUID(r.ID),
		Kind: "regra", MessageSent: enviouMensagem,
	}); err != nil {
		s.log.WarnContext(ctx, "disparo sem registro no razão anti-duplicata (a migration 006 não rodou neste banco: deploy/economico/migrar.sh aplicar)", "regra", r.ID, "err", err)
	}
}

// executarRegra roda todas as ações da regra, em ordem, e junta os resultados
// num texto só. ok é falso se qualquer ação falhou — uma ação que falha não
// impede as seguintes (o histórico mostra o que deu certo e o que não deu).
// enviouMensagem diz se alguma ação de fala com o lead SAIU — é o que arma o
// cooldown global de mensagem automática.
func (s *Servidor) executarRegra(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, acoes []gen.AutomationAction) (resultado string, todasOk, enviouMensagem bool) {
	if len(acoes) == 0 {
		return "regra sem ações", false, false
	}

	todasOk = true
	partes := make([]string, 0, len(acoes))
	base, temChave := chaveDoDisparoNoContexto(ctx)
	for i, ac := range acoes {
		ctxAcao := ctx
		if temChave {
			// Cada ação ganha a sua: duas mensagens na mesma regra são dois
			// envios, mas a mesma ação reexecutada é o mesmo envio.
			ctxAcao = comChaveDoDisparo(ctx, base+":"+strconv.Itoa(i))
		}
		res, ok := s.executarAcao(ctxAcao, contaID, conv, kc, ac)
		if !ok {
			todasOk = false
		}
		if ok && regraTemAcaoDeMensagem([]gen.AutomationAction{ac}) {
			enviouMensagem = true
		}
		partes = append(partes, res)
	}
	return strings.Join(partes, "; "), todasOk, enviouMensagem
}
