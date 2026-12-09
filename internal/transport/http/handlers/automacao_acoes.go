package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
)

// Execução das ações de uma automação. Toda ação que escreve no card do Kommo
// (mover, preencher, tag) resolve o alvo por account.CardMaisAntigo ANTES de
// tocar o CRM — é a regra do card mais antigo, que evita duplicar dados numa
// cópia "Autolead".

// clienteKommo monta o cliente do Kommo de uma conta sem passar por autorização
// de usuário — é o caminho da execução (worker), onde não há usuário no contexto.
// O serviço de credenciais é opcional (sem SECRETS_KEY_V1 ele nem sobe): sem
// ele, toda conta se comporta como solo — erro, nunca pânico.
func (s *Servidor) clienteKommo(ctx context.Context, contaID uuid.UUID) (account.KommoClient, error) {
	if s.credenciais == nil || s.novoKommo == nil {
		return nil, credencial.ErrNaoConfigurada
	}
	dados, err := s.credenciais.Kommo(ctx, contaID)
	if err != nil {
		return nil, err
	}
	return s.novoKommo(dados.Subdominio, dados.Token, contaID.String()), nil
}

// executarAcao roda UMA ação sobre a conversa e devolve (resultado legível,
// sucesso). Nunca entra em pânico: ação desconhecida ou malformada vira um
// resultado com ok=false, que o histórico registra.
func (s *Servidor) executarAcao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	tipo, err := ac.Discriminator()
	if err != nil {
		return "ação sem tipo reconhecível", false
	}

	at := gen.ActionType(tipo)
	// As ações que escrevem no card precisam do Kommo. Sem cliente (conta sem
	// token), não dá para executá-las — as demais seguem.
	// mover_card, preencher_campo e as reavaliações saíram da lista: no CRM
	// nativo elas operam sobre a conversa e a ficha local.
	precisaKommo := at == gen.ActionTypeAdicionarTag || at == gen.ActionTypeRemoverTag ||
		at == gen.ActionTypeCriarTarefa || at == gen.ActionTypeConcluirTarefas
	if kc == nil && precisaKommo {
		return "Kommo não configurado nesta conta", false
	}
	// atribuir_responsavel saiu da lista acima: ela tem dois caminhos, e só um
	// deles precisa do CRM. Direcionar para um MEMBRO da conta funciona em conta
	// sem Kommo — é a mesma coluna que o rodízio e o seletor da ficha usam. Quem
	// decide é o campo preenchido na regra, dentro da própria ação.

	switch at {
	case gen.ActionTypeResponderComentarioNoDirect:
		return s.acaoResponderComentario(ctx, contaID, conv, ac)
	case gen.ActionTypeMoverCard:
		return s.acaoMoverCard(ctx, contaID, conv, kc, ac)
	case gen.ActionTypePreencherCampo:
		return s.acaoPreencherCampo(ctx, contaID, conv, kc, ac)
	case gen.ActionTypeAdicionarTag:
		return s.acaoAdicionarTag(ctx, contaID, conv, kc, ac)
	case gen.ActionTypeRemoverTag:
		return s.acaoRemoverTag(ctx, contaID, conv, kc, ac)
	case gen.ActionTypeAtribuirResponsavel:
		return s.acaoAtribuirResponsavel(ctx, contaID, conv, kc, ac)
	case gen.ActionTypeDistribuirLead:
		return s.acaoDistribuirLead(ctx, contaID, conv)
	case gen.ActionTypeCriarTarefa:
		return s.acaoCriarTarefa(ctx, conv, kc, ac)
	case gen.ActionTypeConcluirTarefas:
		return s.acaoConcluirTarefas(ctx, conv, kc, ac)
	case gen.ActionTypeEnviarMensagem:
		return s.acaoEnviarMensagem(ctx, contaID, conv, ac)
	case gen.ActionTypeEnviarMensagemIa:
		return s.acaoEnviarMensagemIA(ctx, contaID, conv, ac)
	case gen.ActionTypeToggleAgente:
		return s.acaoToggleAgente(ctx, contaID, conv, ac)
	case gen.ActionTypeIniciarCadencia:
		return s.acaoIniciarCadencia(ctx, contaID, conv, ac)
	case gen.ActionTypePararCadencia:
		return s.acaoPararCadencia(ctx, contaID, conv, ac)
	case gen.ActionTypeNotificarEquipe:
		return s.acaoNotificarEquipe(ctx, contaID, conv, ac)
	case gen.ActionTypeChamarWebhookExterno:
		return s.acaoChamarWebhookExterno(ctx, contaID, conv, ac)
	case gen.ActionTypeReavaliarFicha:
		return s.reavaliarFicha(ctx, contaID, conv, kc, false)
	case gen.ActionTypeReavaliarFichaEtapa:
		return s.reavaliarFicha(ctx, contaID, conv, kc, true)
	default:
		return fmt.Sprintf("ação %q desconhecida", tipo), false
	}
}

// cardAlvo resolve o card que a ação deve tocar: SEMPRE o mais antigo daquele
// número de telefone (é onde a conversa e os dados estão), evitando as cópias
// "Autolead" que espalham os dados.
//
// A prioridade é o TELEFONE — o âncora estável da conversa. Busca no Kommo os
// cards do número e escolhe o mais antigo. Só se o telefone não achar nada (ou
// estiver vazio) cai no lead já vinculado à conversa, como último recurso.
func (s *Servidor) cardAlvo(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient) (int64, bool) {
	if kc == nil {
		return 0, false
	}

	if conv.Phone != "" {
		if alvo, err := account.CardMaisAntigoPorTelefone(ctx, kc, conv.Phone); err != nil {
			s.log.WarnContext(ctx, "busca de card por telefone falhou; tento pelo lead vinculado",
				"conversa", conv.ID, "err", err)
		} else if alvo != 0 {
			return alvo, true
		}
	}

	if conv.ExternalLeadID != nil && *conv.ExternalLeadID != 0 {
		alvo, _ := account.CardMaisAntigo(ctx, kc, *conv.ExternalLeadID)
		return alvo, true
	}
	return 0, false
}

// etapaAtualDoCard lê do KOMMO onde o card está agora e traduz para a etapa
// local. É a fonte da verdade das travas de movimento: a etapa gravada na
// conversa pode estar defasada — ou referir-se a OUTRO card do mesmo telefone
// (a ação mira o card mais antigo, a conversa pode estar vinculada a uma
// cópia). Foi assim que uma regra com a condição de etapa CERTA continuou
// demovendo cards que estavam bem à frente no funil: a condição olhava um
// card, a ação movia outro.
func (s *Servidor) etapaAtualDoCard(ctx context.Context, contaID uuid.UUID, kc account.KommoClient, alvo int64) (dbv1.PipelineStage, bool) {
	if kc == nil || alvo == 0 {
		return dbv1.PipelineStage{}, false
	}
	lead, err := kc.LeadPorID(ctx, alvo)
	if err != nil || lead.EtapaExternaID == 0 {
		return dbv1.PipelineStage{}, false
	}
	// Casa pelo PAR (funil, status): os status de fechamento do Kommo — 142
	// ganha, 143 perdida — repetem o id em todos os funis da conta, então o
	// status sozinho acharia a etapa de um funil qualquer, e o guard de
	// funil/retrocesso compararia o card com a etapa errada.
	if lead.FunilExternoID != 0 {
		if atual, err := s.q().BuscarEtapaDoCardV1(ctx, dbv1.BuscarEtapaDoCardV1Params{
			AccountID: contaID, FunilExterno: &lead.FunilExternoID, EtapaExterna: &lead.EtapaExternaID,
		}); err == nil {
			return atual, true
		}
	}
	atual, err := s.q().BuscarEtapaPorExternoV1(ctx, dbv1.BuscarEtapaPorExternoV1Params{
		AccountID: contaID, ExternalID: &lead.EtapaExternaID,
	})
	if err != nil {
		return dbv1.PipelineStage{}, false
	}
	return atual, true
}

// recusaMovimentoDoCard decide se o movimento é vedado, comparando a etapa
// REAL atual com a de destino. Devolve o motivo legível, ou vazio quando pode
// mover. As duas regras valem para todo movedor automático (automação e IA):
// card não troca de funil, e não retrocede — a menos que a regra declare
// permitir_retroceder, que é a exceção explícita de quem QUER "voltar pro
// início".
func recusaMovimentoDoCard(atual, destino dbv1.PipelineStage, permitirRetroceder bool) string {
	if atual.PipelineID != destino.PipelineID {
		return fmt.Sprintf("o card está em outro funil (etapa atual %q) — mover não troca card de funil", atual.Name)
	}
	if !permitirRetroceder && destino.Sort < atual.Sort {
		return fmt.Sprintf("a etapa %q é anterior à atual (%q) — retroceder é vedado; ligue permitir_retroceder na regra se for intencional",
			destino.Name, atual.Name)
	}
	return ""
}

func (s *Servidor) acaoMoverCard(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionMoverCard()
	if err != nil {
		return "mover_card malformada", false
	}
	etapa, err := s.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: a.StageID, AccountID: contaID})
	if err != nil {
		// Regra herdada da v1: ela guarda a etapa pelo NOME, em args.etapa_destino,
		// e não há stage_id para buscar. Resolver aqui é o que faz o acervo antigo
		// voltar a funcionar sem reescrever dado de cliente.
		achada, motivo := s.etapaDaAcaoV1(ctx, contaID, ac)
		if motivo != "" {
			return motivo, false
		}
		etapa = achada
	}
	return s.moverParaEtapa(ctx, contaID, conv, kc, etapa, boolDe(a.PermitirRetroceder), movidoPelaAutomacao)
}

// moverParaEtapa leva o lead para a etapa com as travas de toda movimentação
// automática: o card mais antigo, a etapa REAL dele no Kommo, o mesmo funil e
// — salvo permitirRetroceder — só para frente. É o miolo da ação mover_card e
// da venda que vira lead.
func (s *Servidor) moverParaEtapa(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, etapa dbv1.PipelineStage, permitirRetroceder bool, autor autorDoMovimento) (string, bool) {
	// CRM nativo: sem Kommo, ou com etapa criada só na plataforma, move a
	// CONVERSA — mesmas travas, destino local.
	if kc == nil || etapa.ExternalID == nil {
		return s.moverConversaLocal(ctx, contaID, conv, etapa.ID, permitirRetroceder, autor)
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo", false
	}
	// A trava olha a etapa REAL do card no Kommo, não a gravada na conversa: a
	// local pode estar defasada, ou referir-se a outro card do mesmo telefone —
	// e a ação mira o card mais antigo. Foi assim que uma regra com a condição
	// de etapa certa seguiu demovendo cards lá da frente do funil.
	if atual, ok := s.etapaAtualDoCard(ctx, contaID, kc, alvo); ok {
		if atual.ID == etapa.ID {
			// Já está lá: não repetir o movimento evita re-disparar as
			// automações de entrada de etapa do próprio Kommo (salesbot).
			return fmt.Sprintf("card %d já estava na etapa %q", alvo, etapa.Name), true
		}
		if motivo := recusaMovimentoDoCard(atual, etapa, permitirRetroceder); motivo != "" {
			s.log.InfoContext(ctx, "automação recusou mover o card",
				"conta", contaID, "conversa", conv.ID, "lead", alvo,
				"etapa_atual", atual.Name, "etapa_destino", etapa.Name, "motivo", motivo)
			return motivo, false
		}
	} else if funil, err := s.q().BuscarFunilV1(ctx, dbv1.BuscarFunilV1Params{ID: etapa.PipelineID, AccountID: contaID}); err == nil {
		// Sem conseguir ler o card no CRM, sobra a comparação pelos nomes
		// locais — melhor que nenhuma trava.
		if conv.Funnel != "" && !strings.EqualFold(strings.TrimSpace(conv.Funnel), strings.TrimSpace(funil.Name)) {
			s.log.InfoContext(ctx, "automação recusou mover: etapa de outro funil",
				"conta", contaID, "conversa", conv.ID, "funil_do_card", conv.Funnel, "funil_da_etapa", funil.Name)
			return fmt.Sprintf("a etapa %q é do funil %q e este card está no funil %q — a automação só move dentro do mesmo funil",
				etapa.Name, funil.Name, conv.Funnel), false
		}
	}
	if err := kc.MoverCard(ctx, alvo, *etapa.ExternalID); err != nil {
		return "falha ao mover o card: " + err.Error(), false
	}
	if funil, err := s.q().BuscarFunilV1(ctx, dbv1.BuscarFunilV1Params{ID: etapa.PipelineID, AccountID: contaID}); err == nil {
		s.espelharCardMovido(ctx, contaID, conv, alvo, funil.Name, etapa.Name, autor)
	}
	return fmt.Sprintf("card %d movido para a etapa %q", alvo, etapa.Name), true
}

func (s *Servidor) acaoPreencherCampo(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionPreencherCampo()
	if err != nil {
		return "preencher_campo malformada", false
	}
	campo, err := s.q().BuscarCampoV1(ctx, dbv1.BuscarCampoV1Params{ID: a.FieldID, AccountID: contaID})
	if err != nil {
		return "campo não encontrado", false
	}
	// O destino (card do Kommo ou ficha local) é decidido pelo próprio campo.
	_ = kc
	return s.gravarCampoNaFicha(ctx, contaID, conv, campo, a.Value, "ai")
}

func (s *Servidor) acaoAdicionarTag(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionAdicionarTag()
	if err != nil {
		return "adicionar_tag malformada", false
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo", false
	}
	nome := s.nomeDaTag(ctx, contaID, a.TagID)
	if nome == "" {
		return "tag não encontrada", false
	}
	if err := kc.AdicionarTag(ctx, alvo, nome); err != nil {
		return "falha ao aplicar a tag: " + err.Error(), false
	}
	return fmt.Sprintf("tag %q aplicada no card %d", nome, alvo), true
}

// acaoAtribuirResponsavel direciona o card para alguém da equipe.
//
// `somente_se_vago` existe porque o caso comum de direcionamento automático é
// "distribuir o que ninguém pegou": com ele ligado, a regra nunca tira o lead
// de um vendedor que já o assumiu. Quem quer redirecionar de verdade desliga a
// opção, e aí a intenção está escrita na regra em vez de implícita.
// acaoDistribuirLead dá dono ao lead pelo rodízio da casa — a irmã nativa de
// atribuir_responsavel, que só funciona com Kommo. Não rouba lead: quem já tem
// responsável é deixado como está.
func (s *Servidor) acaoDistribuirLead(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) (string, bool) {
	if conv.AssigneeUserID.Valid {
		return "lead já tem responsável; o rodízio não tira de quem está com ele", true
	}
	escolhido := s.distribuirNoRodizio(ctx, contaID, conv.ID)
	if escolhido == uuid.Nil {
		return "ninguém para receber o lead: a conta precisa de membros admin ou operator", false
	}
	nome := escolhido.String()
	if u, err := s.q().BuscarUsuarioPorIDV1(ctx, escolhido); err == nil {
		nome = u.Name
	}
	return "lead distribuído para " + nome, true
}

func (s *Servidor) acaoAtribuirResponsavel(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionAtribuirResponsavel()
	if err != nil {
		return "atribuir_responsavel malformada", false
	}

	// O caminho NATIVO vem primeiro de propósito: ele funciona em qualquer
	// conta, com ou sem CRM. Recusar a atribuição por causa do Kommo quando a
	// regra escolheu um membro da casa seria falhar tendo como fazer.
	if a.AssigneeUserID != nil && *a.AssigneeUserID != uuid.Nil {
		return s.atribuirMembroDaConta(ctx, contaID, conv, *a.AssigneeUserID, a)
	}

	if kc == nil {
		return "Kommo não configurado nesta conta; escolha um membro da conta na regra para direcionar sem CRM", false
	}
	if a.ResponsibleUserID == nil || *a.ResponsibleUserID == 0 {
		return "nenhum responsável escolhido na regra", false
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo", false
	}

	// Ler antes de escrever: além de sustentar o somente_se_vago, evita um PATCH
	// à toa quando o card já está com a pessoa certa — o orçamento da conta no
	// Kommo é de ~7 requisições por segundo.
	if lead, err := kc.LeadPorID(ctx, alvo); err == nil {
		if lead.ResponsavelExternoID == *a.ResponsibleUserID {
			return fmt.Sprintf("card %d já estava com o responsável %d", alvo, *a.ResponsibleUserID), true
		}
		if a.SomenteSeVago != nil && *a.SomenteSeVago && lead.ResponsavelExternoID != 0 {
			return fmt.Sprintf("card %d já tem responsável; a regra só direciona os vagos", alvo), true
		}
	}

	if err := kc.AtribuirResponsavel(ctx, alvo, *a.ResponsibleUserID); err != nil {
		return "falha ao direcionar o card: " + err.Error(), false
	}
	nome := ""
	if a.ResponsibleUserLabel != nil {
		nome = " (" + *a.ResponsibleUserLabel + ")"
	}
	return fmt.Sprintf("card %d direcionado para o usuário %d%s", alvo, *a.ResponsibleUserID, nome), true
}

func (s *Servidor) acaoRemoverTag(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionRemoverTag()
	if err != nil {
		return "remover_tag malformada", false
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo", false
	}
	nome := s.nomeDaTag(ctx, contaID, a.TagID)
	if nome == "" {
		return "tag não encontrada", false
	}
	if err := kc.RemoverTag(ctx, alvo, nome); err != nil {
		return "falha ao remover a tag: " + err.Error(), false
	}
	return fmt.Sprintf("tag %q removida do card %d", nome, alvo), true
}

// prazoPadraoDaTarefa é o prazo quando a regra não diz outro: 24 horas. Uma
// tarefa sem prazo não existe no Kommo, e o dia seguinte é o que um vendedor
// espera de um "me lembra disso".
const prazoPadraoDaTarefa = 24 * time.Hour

func (s *Servidor) acaoCriarTarefa(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionCriarTarefa()
	if err != nil {
		return "criar_tarefa malformada", false
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo", false
	}

	// A trava de repetição vem ANTES de escrever: a fila entrega ao menos uma
	// vez, e sem isto cada reentrega empilha outra tarefa na agenda de alguém.
	// Falha ao LER também barra — entre criar duplicata e não criar, quem
	// reclama é o dono da agenda.
	if a.SkipIfOpen == nil || *a.SkipIfOpen {
		abertas, err := kc.TarefasDoLead(ctx, alvo, true)
		if err != nil {
			return "não consegui conferir se o card já tem tarefa aberta: " + err.Error(), false
		}
		if n := len(tarefasDoTipo(abertas, a.TaskTypeID)); n > 0 {
			return fmt.Sprintf("card %d já tem %d tarefa(s) em aberto — nada criado", alvo, n), true
		}
	}

	nova := account.NovaTarefa{
		LeadExternoID: alvo,
		Texto:         a.Text,
		Prazo:         time.Now().Add(prazoDaTarefa(a.DueInMinutes)),
	}
	if a.TaskTypeID != nil {
		nova.TipoID = *a.TaskTypeID
	}
	// Responsável do card é o padrão porque tarefa na agenda do usuário da
	// integração (que é robô) não é vista por ninguém. Se a leitura do card
	// falhar, segue sem responsável: o Kommo põe no usuário do token, e uma
	// tarefa no lugar meio certo vale mais do que nenhuma.
	if a.AssignTo == nil || *a.AssignTo == gen.TaskAssigneeResponsavelDoCard {
		if lead, err := kc.LeadPorID(ctx, alvo); err == nil {
			nova.Responsavel = lead.ResponsavelExternoID
		} else {
			s.log.WarnContext(ctx, "não li o responsável do card; a tarefa fica com o usuário do token",
				"conversa", conv.ID, "lead", alvo, "err", err)
		}
	}

	id, err := kc.CriarTarefa(ctx, nova)
	if err != nil {
		return "falha ao criar a tarefa: " + err.Error(), false
	}
	return fmt.Sprintf("tarefa %d criada no card %d para %s", id, alvo, nova.Prazo.Format("02/01 15:04")), true
}

func (s *Servidor) acaoConcluirTarefas(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionConcluirTarefas()
	if err != nil {
		return "concluir_tarefas malformada", false
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo", false
	}

	abertas, err := kc.TarefasDoLead(ctx, alvo, true)
	if err != nil {
		return "falha ao ler as tarefas do card: " + err.Error(), false
	}
	alvos := tarefasDoTipo(abertas, a.TaskTypeID)
	if len(alvos) == 0 {
		// Nada aberto é o estado desejado, não uma falha: é o que torna a ação
		// repetível sem ruído no histórico da regra.
		return fmt.Sprintf("card %d não tinha tarefa em aberto", alvo), true
	}

	resultado := a.Result
	fechadas, falhas := 0, 0
	for _, t := range alvos {
		if err := kc.ConcluirTarefa(ctx, t.ExternoID, resultado); err != nil {
			s.log.WarnContext(ctx, "não consegui concluir a tarefa",
				"conversa", conv.ID, "lead", alvo, "tarefa", t.ExternoID, "err", err)
			falhas++
			continue
		}
		fechadas++
	}
	if fechadas == 0 {
		return fmt.Sprintf("nenhuma das %d tarefa(s) do card %d pôde ser concluída", len(alvos), alvo), false
	}
	if falhas > 0 {
		return fmt.Sprintf("%d tarefa(s) concluída(s) no card %d, %d falharam", fechadas, alvo, falhas), true
	}
	return fmt.Sprintf("%d tarefa(s) concluída(s) no card %d", fechadas, alvo), true
}

// tarefasDoTipo peneira por tipo quando a regra pede um; sem tipo, devolve
// todas. Existe para que "fecha a tarefa de contato" não feche a reunião que o
// vendedor marcou.
func tarefasDoTipo(tarefas []account.Tarefa, tipo *int64) []account.Tarefa {
	if tipo == nil || *tipo == 0 {
		return tarefas
	}
	out := make([]account.Tarefa, 0, len(tarefas))
	for _, t := range tarefas {
		if t.TipoID == *tipo {
			out = append(out, t)
		}
	}
	return out
}

// prazoDaTarefa traduz os minutos da regra em duração, com o padrão de 24h
// quando a regra não diz nada.
func prazoDaTarefa(minutos *int32) time.Duration {
	if minutos == nil || *minutos <= 0 {
		return prazoPadraoDaTarefa
	}
	return time.Duration(*minutos) * time.Minute
}

// nomeDaTag resolve o nome da tag pelo id local — o KommoClient aplica a tag por
// nome, não por id.
func (s *Servidor) nomeDaTag(ctx context.Context, contaID, tagID uuid.UUID) string {
	tags, err := s.q().ListarTagsV1(ctx, dbv1.ListarTagsV1Params{AccountID: contaID, Entity: string(account.EntidadeLead)})
	if err != nil {
		return ""
	}
	for _, t := range tags {
		if t.ID == tagID {
			return t.Name
		}
	}
	return ""
}

// mensagemAutomaticaRecente é o cooldown GLOBAL de fala automática: vale entre
// REGRAS diferentes e entre regra e cadência — o razão registra toda mensagem
// automática por conversa. Duas regras mal configuradas mirando o mesmo lead
// deixam de significar duas mensagens; cada mensagem a menos é uma resposta a
// menos com chance de virar card duplicado no canal do Kommo. Falha aberta:
// sem a tabela (instalação sem -ddl), o comportamento é o de antes.
func (s *Servidor) mensagemAutomaticaRecente(ctx context.Context, contaID, conversaID uuid.UUID) bool {
	if s.pool == nil {
		return false // processo sem banco (teste de guardas): sem razão, sem cooldown
	}
	n, err := s.q().ContarMensagensAutomaticasRecentesV1(ctx, dbv1.ContarMensagensAutomaticasRecentesV1Params{
		AccountID: contaID, ConversationID: conversaID,
		Desde: pgTimestamptz(time.Now().Add(-cooldownDisparo)),
	})
	return err == nil && n > 0
}

func (s *Servidor) acaoEnviarMensagem(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionEnviarMensagem()
	if err != nil {
		return "enviar_mensagem malformada", false
	}
	if err := semDestino(conv); err != nil {
		return motivoSemDestino(err), false
	}
	if s.mensagemAutomaticaRecente(ctx, contaID, conv.ID) {
		return "cooldown: outra mensagem automática saiu há menos de 15min nesta conversa — envio pulado", false
	}
	// Mesmo guard da variante IA: processo sem os serviços (teste, ferramenta
	// avulsa) responde com texto, não com pânico.
	if motivo := s.canalIndisponivel(conv); motivo != "" {
		return motivo, false
	}
	// As variáveis do texto ({{nome}}, {{telefone}}) viram o dado real aqui —
	// a regra gravada continua com as variáveis.
	//
	// A mensagem vai para a fila do número, não sai na hora: o despachante
	// (envio_automatico.go) a envia no ritmo do número e só então a grava na
	// thread, com o id do provedor que casa com o eco do webhook. O gatilho
	// mensagem_enviada continua NÃO disparando daqui: automação que dispara
	// automação de mensagem é um laço infinito.
	texto := interpolarVariaveis(a.Text, conv.Name, conv.Phone)
	return s.mensagemDaRegraNaFila(ctx, contaID, conv, texto)
}

// mensagemDaRegraNaFila põe a mensagem de uma automação na fila e diz ao
// histórico da execução quando ela deve sair.
func (s *Servidor) mensagemDaRegraNaFila(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, texto string) (string, bool) {
	// Sem o canal configurado, avisar agora: na fila, a mensagem só falharia
	// na vez dela, longe de quem montou a regra.
	switch {
	case canalDaConversa(conv) == janela.WhatsApp:
		if _, err := s.credenciaisDaConversa(ctx, contaID, conv.ID); err != nil {
			return "WhatsApp não configurado nesta conta", false
		}
	case canalDaConversa(conv) == janela.Instagram:
		if ig, err := s.q().InstagramDaConversaV1(ctx, dbv1.InstagramDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID}); err != nil || ig.Status != "conectada" {
			return "mensagem não enviada: " + errInstagramDesconectado.Error(), false
		}
	default:
		// Numa integração, a regra só fala no fio que aceita automação.
		if _, err := s.fioDaResposta(ctx, contaID, conv, enviaAutomatico, nil); err != nil {
			return "mensagem não enviada: " + err.Error(), false
		}
	}
	// Quem dispara com chave própria (a URL de automação) pode reexecutar a
	// mesma ação — a fila entrega o evento ao menos uma vez —, e a chave faz a
	// segunda vez cair na mesma linha da fila em vez de falar com o lead de novo.
	chave := "automacao:" + uuid.NewString()
	if k, ok := chaveDoDisparoNoContexto(ctx); ok {
		chave = "automacao:" + k
	}
	previsao, err := s.enfileirarEnvio(ctx, contaID, EnvioAutomatico{
		Conversa: conv, Origem: "automacao", Chave: chave, Texto: texto,
	}, time.Now())
	if errors.Is(err, ErrSemAutorizacao) || errors.Is(err, ErrPediuParaParar) || errors.Is(err, conversation.ErrForaDaJanela) {
		return "mensagem não enviada: " + err.Error(), false
	}
	if err != nil {
		return "a mensagem não entrou na fila de envio: " + err.Error(), false
	}
	if previsao.IsZero() {
		return "mensagem já estava na fila de envio por este mesmo disparo", true
	}
	return "mensagem na fila de envio — sai por volta de " + previsao.In(s.fusoDoPainel(ctx, contaID)).Format("15:04"), true
}

// acaoEnviarMensagemIA gera o texto com o modelo da conta — mesmo prompt do
// sistema, modelo e temperatura do Agente de IA, considerando o histórico da
// conversa — e envia ao lead pelo WhatsApp. Sem ferramentas: o turno aqui só
// escreve UMA mensagem, não decide ações no CRM (quem decide isso é a regra,
// nas outras ações da mesma automação).
func (s *Servidor) acaoEnviarMensagemIA(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionEnviarMensagemIA()
	if err != nil {
		return "enviar_mensagem_ia malformada", false
	}
	if err := semDestino(conv); err != nil {
		return motivoSemDestino(err), false
	}
	if s.mensagemAutomaticaRecente(ctx, contaID, conv.ID) {
		return "cooldown: outra mensagem automática saiu há menos de 15min nesta conversa — envio pulado", false
	}
	if s.credenciais == nil {
		return "IA indisponível neste processo", false
	}
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return "Agente de IA não configurado nesta conta", false
	}
	// O modelo do agente decide o provedor — a mensagem da automação fala com
	// a mesma voz (e o mesmo fornecedor) que o turno.
	rota, err := s.rotaDoModelo(ctx, contaID, agente.Model)
	if errors.Is(err, agent.ErrSemChave) {
		if rota.Provedor != agent.ProvedorOpenAI {
			return rota.orientacaoSemChave(), false
		}
		return "Configure a chave da OpenAI desta conta em Configurações › Inteligência artificial para usar esta ação.", false
	}
	if err != nil {
		return "falha ao ler a chave da " + rota.nomeDoProvedor() + ": " + err.Error(), false
	}
	if rota.LLM == nil {
		return "IA indisponível neste processo", false
	}
	modelo := rota.LLM
	req := agent.Requisicao{
		Modelo:      agente.Model,
		Temperatura: float64(agente.Temperature),
		Sistema:     agente.SystemPrompt,
		Historico:   s.historicoParaLLM(ctx, contaID, conv.ID),
		// Sem ferramentas: o modelo só pode responder com texto. A instrução vai no
		// contexto final, não no prompt do sistema — mesma razão do turno normal
		// (RodarTurnoAgente): o prefixo do prompt fica igual entre chamadas, o que
		// mantém o cache da OpenAI quente mesmo para as mensagens da automação.
		//
		// O que o lead já recebeu vem do mesmo bloco do turno: a mensagem da
		// automação lê o mesmo histórico e repetiria o link do mesmo jeito. A
		// instrução da regra fica por último — é o operador falando.
		ContextoFinal: "Gere agora UMA mensagem para esta conversa, considerando o histórico acima. " +
			"Responda só com o texto da mensagem a enviar ao lead — sem aspas, sem comentário, sem chamar ferramenta." +
			avisoDasMarcas +
			blocoDeContexto(contextoDoLead{LinksRecebidos: s.linksJaEnviados(ctx, contaID, conv.ID, time.Time{})}) +
			"\n\nInstrução desta mensagem: " + a.Instruction,
		ChaveDeCache: "conta-" + contaID.String(),
	}
	r, err := modelo.Completar(ctx, req)
	if err != nil {
		return "falha ao gerar a mensagem: " + err.Error(), false
	}
	s.log.InfoContext(ctx, "uso de IA",
		"tarefa", "automacao_enviar_mensagem_ia", "modelo", r.Uso.Modelo, "provedor", rota.Provedor, "conta", contaID,
		"tokens_in", r.Uso.TokensEntrada, "tokens_out", r.Uso.TokensSaida, "tokens_cache", r.Uso.TokensCache)
	texto := semMarcasDoHistorico(r.Texto)
	if texto == "" {
		if strings.TrimSpace(r.Texto) != "" {
			return "a IA respondeu só com marcação do histórico ([atendente], [enviamos …]); nada foi enviado", false
		}
		return "a IA não gerou texto para esta mensagem", false
	}
	s.avisarLinkRepetido(ctx, contaID, conv.ID, "automacao_enviar_mensagem_ia", rota, texto)

	// O texto gerado vai para a fila do número, como a mensagem fixa da regra:
	// é o despachante que envia no ritmo do número e grava na thread. Se o
	// envio falhar, o texto fica na fila com o motivo — não se perde.
	if motivo := s.canalIndisponivel(conv); motivo != "" {
		return motivo, false
	}
	return s.mensagemDaRegraNaFila(ctx, contaID, conv, texto)
}

// acaoIniciarCadencia inscreve a conversa na cadência — uma inscrição ativa por
// conversa por cadência (reinscrever quem já está é ruído, não follow-up). O
// primeiro passo respeita a própria espera: a cadência começa a contar agora.
func (s *Servidor) acaoIniciarCadencia(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionIniciarCadencia()
	if err != nil {
		return "iniciar_cadencia malformada", false
	}

	cad, err := s.q().BuscarCadenciaV1(ctx, dbv1.BuscarCadenciaV1Params{ID: a.CadenceID, AccountID: contaID})
	if err != nil {
		return "cadência não encontrada", false
	}
	return s.inscreverEmCadencia(ctx, contaID, conv, cad)
}

// inscreverEmCadencia é o núcleo da inscrição, compartilhado entre a ação de
// automação e a ferramenta agendar_followup do agente: cadência ativa e com
// passos, uma inscrição ativa por conversa (idempotente), e a primeira espera
// respeitando o próprio passo.
func (s *Servidor) inscreverEmCadencia(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, cad dbv1.FollowupCadence) (string, bool) {
	if !cad.Active {
		return fmt.Sprintf("cadência %q está desativada", cad.Name), false
	}
	passos, err := s.q().ListarPassosCadenciaV1(ctx, cad.ID)
	if err != nil || len(passos) == 0 {
		return fmt.Sprintf("cadência %q não tem passos", cad.Name), false
	}

	if _, err := s.q().BuscarEnrollmentAtivoV1(ctx, dbv1.BuscarEnrollmentAtivoV1Params{
		AccountID: contaID, CadenceID: cad.ID, ConversationID: pgUUID(conv.ID),
	}); err == nil {
		return fmt.Sprintf("conversa já inscrita na cadência %q", cad.Name), true
	}

	primeiraEspera := time.Now().Add(time.Duration(passos[0].WaitMinutes) * time.Minute)
	if _, err := s.q().CriarEnrollmentV1(ctx, dbv1.CriarEnrollmentV1Params{
		AccountID: contaID, CadenceID: cad.ID, ConversationID: pgUUID(conv.ID),
		LeadLabel: conv.Name, NextRunAt: pgTimestamptz(primeiraEspera),
	}); err != nil {
		return "falha ao inscrever na cadência: " + err.Error(), false
	}
	return fmt.Sprintf("conversa inscrita na cadência %q", cad.Name), true
}

// acaoPararCadencia encerra as inscrições ativas da conversa — todas, ou só as
// da cadência indicada.
func (s *Servidor) acaoPararCadencia(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionPararCadencia()
	if err != nil {
		return "parar_cadencia malformada", false
	}

	params := dbv1.PararEnrollmentsDaConversaV1Params{
		AccountID: contaID, ConversationID: pgUUID(conv.ID), StopReason: "parada por automação",
	}
	if a.CadenceID != nil {
		params.FiltrarCadencia = true
		params.CadenceID = *a.CadenceID
	}
	n, err := s.q().PararEnrollmentsDaConversaV1(ctx, params)
	if err != nil {
		return "falha ao parar cadências: " + err.Error(), false
	}
	if n == 0 {
		return "nenhuma cadência ativa para esta conversa", true
	}
	return fmt.Sprintf("%d cadência(s) interrompida(s)", n), true
}

// acaoNotificarEquipe registra a notificação na central do painel. Os canais
// e-mail e WhatsApp ainda não têm remetente — a notificação fica registrada e o
// resultado diz a verdade.
func (s *Servidor) acaoNotificarEquipe(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionNotificarEquipe()
	if err != nil {
		return "notificar_equipe malformada", false
	}

	nivel := "info"
	if a.Level != nil {
		nivel = string(*a.Level)
	}
	// O registro no painel acontece em TODO canal: é o histórico de que a
	// notificação existiu, mesmo quando o envio externo falha depois.
	if _, err := s.q().CriarNotificacaoV1(ctx, dbv1.CriarNotificacaoV1Params{
		AccountID: pgUUID(contaID), Event: "automation", Category: "automacao",
		Level: nivel, Title: a.Message, Body: "Conversa: " + conv.Name,
	}); err != nil {
		return "falha ao registrar a notificação: " + err.Error(), false
	}

	switch a.Channel {
	case gen.NotificationChannelInApp:
		return "equipe notificada no painel", true

	case gen.NotificationChannelWhatsapp:
		return s.notificarPorWhatsApp(ctx, contaID, conv, a)

	default:
		// Canal não implementado FALHA. Durante meses isto devolvia sucesso
		// dizendo que o envio "entra com o worker de notificações": a regra
		// aparecia verde no histórico e ninguém recebia nada. Um canal que não
		// entrega precisa dizer que não entregou.
		return fmt.Sprintf("canal %s ainda não envia; use WhatsApp ou o painel", a.Channel), false
	}
}

// notificarPorWhatsApp manda a notificação para o número configurado na regra,
// pelo mesmo canal por onde a conta fala com os leads.
//
// A mensagem leva o nome do lead e o telefone dele: quem recebe "Venda
// identificada" às 15h precisa saber de QUEM, senão o alerta obriga a abrir o
// painel e procurar — e um alerta que dá trabalho vira alerta ignorado.
func (s *Servidor) notificarPorWhatsApp(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, a gen.ActionNotificarEquipe) (string, bool) {
	destino := ""
	if a.Phone != nil {
		destino = somenteDigitos(*a.Phone)
	}
	if destino == "" {
		return "a regra não tem telefone de destino; informe o número da equipe na ação", false
	}
	if s.whatsapp == nil {
		return "WhatsApp indisponível neste processo", false
	}
	creds, err := s.credenciaisWhatsApp(ctx, contaID)
	if err != nil {
		return "WhatsApp não configurado nesta conta", false
	}

	texto := a.Message
	if conv.Name != "" {
		texto += "\n\nLead: " + conv.Name
	}
	if conv.Phone != "" {
		texto += "\nTelefone: " + conv.Phone
	}

	if _, err := s.whatsapp.EnviarTexto(ctx, creds, destino, texto, uuid.NewString()); err != nil {
		return "falha ao enviar a notificação por WhatsApp: " + err.Error(), false
	}
	return "equipe notificada por WhatsApp em " + destino, true
}

func (s *Servidor) acaoToggleAgente(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionToggleAgente()
	if err != nil {
		return "toggle_agente malformada", false
	}
	if a.Enabled {
		// Ligar é devolver a conversa à IA — inclusive a que a equipe assumiu.
		// Só tirar a pausa (o que esta ação fazia) deixava a conversa com a
		// equipe, e a IA seguia calada: a ação não tinha efeito justo onde ela
		// é pedida, como no gatilho lead_aguardando_equipe.
		if _, err := s.q().LiberarConversaV1(ctx, dbv1.LiberarConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
			return "falha ao religar a IA: " + err.Error(), false
		}
		s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
		if s.responderLeadQueEspera(ctx, contaID, conv.ID) {
			return "IA religada na conversa e respondeu ao lead", true
		}
		return "IA religada na conversa", true
	}
	if _, err := s.q().PausarConversaV1(ctx, dbv1.PausarConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
		return "falha ao pausar a IA: " + err.Error(), false
	}
	return "IA pausada na conversa", true
}

// canalIndisponivel diz, em texto para o histórico da execução, quando o
// processo não tem o provedor do canal desta conversa.
func (s *Servidor) canalIndisponivel(conv dbv1.Conversation) string {
	switch {
	case s.credenciais == nil:
		return "credenciais indisponíveis neste processo"
	case canalDaConversa(conv) == janela.Instagram && s.instagram == nil:
		return "Instagram indisponível neste processo"
	case canalDaConversa(conv) == janela.WhatsApp && s.whatsapp == nil:
		return "WhatsApp indisponível neste processo"
	case ehIntegracao(conv):
		if _, err := s.integracoes.Servico(string(canalDaConversa(conv))); err != nil {
			return "a integração " + string(canalDaConversa(conv)) + " não está disponível nesta instalação"
		}
	}
	return ""
}

// O comentário que disparou a regra viaja no contexto da chamada: é o dado da
// própria requisição, e as outras ações não precisam saber que ele existe.
type chaveDoComentario struct{}

type comentarioDoGatilho struct {
	ID string
}

func comComentario(ctx context.Context, c comentarioDoGatilho) context.Context {
	return context.WithValue(ctx, chaveDoComentario{}, c)
}

func comentarioDoContexto(ctx context.Context) (comentarioDoGatilho, bool) {
	c, ok := ctx.Value(chaveDoComentario{}).(comentarioDoGatilho)
	return c, ok && c.ID != ""
}

// acaoResponderComentario manda a resposta privada, no Direct, ao autor do
// comentário que disparou a regra. Sai na hora, fora da fila: responde a um
// gesto do lead agora, como a IA respondendo quem escreveu.
func (s *Servidor) acaoResponderComentario(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ac gen.AutomationAction) (string, bool) {
	a, err := ac.AsActionResponderComentarioNoDirect()
	if err != nil {
		return "responder_comentario_no_direct malformada", false
	}
	comentario, ok := comentarioDoContexto(ctx)
	if !ok {
		return "esta ação só funciona com o gatilho de comentário do Instagram", false
	}
	if s.instagram == nil || s.credenciais == nil {
		return "Instagram indisponível neste processo", false
	}
	ig, err := s.q().InstagramDaConversaV1(ctx, dbv1.InstagramDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err != nil || ig.Status != "conectada" || ig.TokenRef == "" {
		return "resposta não enviada: " + errInstagramDesconectado.Error(), false
	}
	token, err := s.credenciais.AbrirRef(ig.TokenRef)
	if err != nil {
		return "resposta não enviada: o token do Instagram não abriu", false
	}
	texto := strings.TrimSpace(interpolarVariaveis(a.Text, conv.Name, conv.Phone))
	externo, err := s.instagram.ResponderComentario(ctx, token, ig.IgUserID, comentario.ID, texto)
	if err != nil {
		return "a Meta recusou a resposta privada: " + err.Error(), false
	}
	// Na thread como fala automática, com o id da Meta: é ele que casa com o
	// eco do webhook.
	id := string(externo)
	if _, err := s.q().InserirMensagemV1(ctx, dbv1.InserirMensagemV1Params{
		AccountID: contaID, ConversationID: conv.ID, Direction: "out", Author: "ai", Type: "text", Body: texto, ExternalID: &id,
	}); err != nil {
		s.log.WarnContext(ctx, "resposta privada enviada, mas não gravada na thread", "conversa", conv.ID, "err", err)
	}
	_ = s.q().TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)
	return "resposta privada enviada no Direct", true
}

// responderLeadQueEspera roda o turno da IA quando a última mensagem é do lead
// — a conversa acabou de voltar para ela e alguém está esperando. O cadeado é o
// da ingestão, chave (conversa, mensagem do lead): duas execuções da regra, ou
// a regra e o turno normal, não respondem a mesma mensagem duas vezes.
func (s *Servidor) responderLeadQueEspera(ctx context.Context, contaID, convID uuid.UUID) bool {
	ult, err := s.q().UltimaMensagemDaConversaV1(ctx, dbv1.UltimaMensagemDaConversaV1Params{
		ConversationID: convID, AccountID: contaID,
	})
	if err != nil || ult.Direction != "in" {
		return false
	}
	if n, err := s.q().ReivindicarTurnoV1(ctx, dbv1.ReivindicarTurnoV1Params{
		ConversationID: convID, InboundMessageID: ult.ID,
	}); err != nil || n == 0 {
		return false // falha FECHADA: responder duas vezes é pior que esperar
	}
	if _, err := s.RodarTurnoAgente(ctx, contaID, convID); err != nil {
		if !errors.Is(err, agent.ErrAgenteDesligado) && !errors.Is(err, agent.ErrSemChave) {
			s.log.WarnContext(ctx, "a IA foi religada mas o turno falhou", "conversa", convID, "err", err)
		}
		return false
	}
	return true
}
