package handlers

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// O responsável pelo lead e o rodízio que o distribui.
//
// Responsável é DONO da oportunidade: quem trabalha o lead até o fim. Não
// confundir com conversations.human, o handoff — esse diz quem está no volante
// agora e volta para a IA quando a pessoa devolve. Um lead pode estar com a IA
// e ter dono; um lead pode ser respondido por quem não é o dono.
//
// Em conta com Kommo o dono do card é o do CRM (LeadCard.responsible); este
// aqui é o do CRM nativo, e é o que aparece no painel de quem não usa Kommo.

// distribuirNoRodizio escolhe a PRÓXIMA pessoa da fila e grava. A fila é a dos
// membros que recebem lead (admin e operator) em ordem estável — ou só os que a
// conta escolheu para o rodízio —, e o cursor
// (assignment_config.last_assignee_user_id) diz quem recebeu por último: o
// próximo vai para quem vem depois dele. Cursor em banco, não em memória, para
// o rodízio continuar girando entre instâncias e entre reinícios.
//
// Devolve o usuário escolhido, ou uuid.Nil quando não havia a quem dar (conta
// sem elegíveis) — silêncio é o certo aqui: distribuir é melhor-esforço e
// nunca pode derrubar a ingestão de uma mensagem.
func (s *Servidor) distribuirNoRodizio(ctx context.Context, contaID, conversaID uuid.UUID) uuid.UUID {
	elegiveis, err := s.q().ListarElegiveisV1(ctx, contaID)
	if err != nil || len(elegiveis) == 0 {
		return uuid.Nil
	}

	var ultimo uuid.UUID
	var escolhidos []uuid.UUID
	if cfg, err := s.q().BuscarConfigAtribuicaoV1(ctx, contaID); err == nil {
		if cfg.LastAssigneeUserID.Valid {
			ultimo = uuid.UUID(cfg.LastAssigneeUserID.Bytes)
		}
		escolhidos = cfg.MembrosDoRodizio
	}

	ordem := make([]uuid.UUID, len(elegiveis))
	for i, e := range elegiveis {
		ordem[i] = e.UserID
	}
	escolhido := proximoDoRodizio(ordem, escolhidos, ultimo)
	if escolhido == uuid.Nil {
		s.log.WarnContext(ctx, "rodízio sem ninguém: as pessoas escolhidas saíram da conta ou deixaram de atender",
			"conta", contaID, "conversa", conversaID)
		return uuid.Nil
	}
	if _, err := s.q().DefinirResponsavelV1(ctx, dbv1.DefinirResponsavelV1Params{
		ID: conversaID, AccountID: contaID, AssigneeUserID: pgUUID(escolhido),
	}); err != nil {
		s.log.WarnContext(ctx, "não consegui gravar o responsável do rodízio", "conversa", conversaID, "err", err)
		return uuid.Nil
	}
	if err := s.q().AvancarCursorV1(ctx, dbv1.AvancarCursorV1Params{
		AccountID: contaID, LastAssigneeUserID: pgUUID(escolhido),
	}); err != nil {
		// Cursor não avançou: o próximo lead cai na mesma pessoa. Chato, não
		// grave — e melhor do que perder a atribuição que já foi gravada.
		s.log.WarnContext(ctx, "responsável definido mas o cursor do rodízio não avançou", "conversa", conversaID, "err", err)
	}
	s.log.InfoContext(ctx, "lead distribuído no rodízio",
		"conta", contaID, "conversa", conversaID, "responsavel", escolhido,
		"fila", len(elegiveis), "restrita", escolhidos != nil)
	return escolhido
}

// proximoDoRodizio é a regra da fila, sem banco: quem vem depois do último a
// receber, na ordem estável dos elegíveis, pulando quem não está no rodízio.
//
// A volta é contada sobre a ordem COMPLETA, não sobre a lista filtrada: se a
// última a receber saiu do rodízio, o próximo é quem vinha depois dela — e não
// o primeiro da fila, que levaria dois leads seguidos. escolhidos nil =
// todos. Devolve uuid.Nil quando ninguém do rodízio ainda recebe lead.
func proximoDoRodizio(ordem, escolhidos []uuid.UUID, ultimo uuid.UUID) uuid.UUID {
	noRodizio := func(id uuid.UUID) bool {
		if escolhidos == nil {
			return true
		}
		for _, p := range escolhidos {
			if p == id {
				return true
			}
		}
		return false
	}

	inicio := 0
	for i, id := range ordem {
		if id == ultimo {
			inicio = i + 1
			break
		}
	}
	for passo := 0; passo < len(ordem); passo++ {
		candidato := ordem[(inicio+passo)%len(ordem)]
		if noRodizio(candidato) {
			return candidato
		}
	}
	return uuid.Nil
}

// distribuirSeConfigurado é o gancho dos momentos automáticos. quando é
// "criacao" ou "handoff" — o mesmo nome da chave na configuração.
//
// Nunca rouba lead: conversa que já tem dono é pulada. É a mesma promessa que
// somente_se_vago faz na ação do Kommo, aqui como regra da casa e não opção.
func (s *Servidor) distribuirSeConfigurado(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, quando string) {
	if conv.AssigneeUserID.Valid {
		return
	}
	cfg, err := s.q().BuscarConfigAtribuicaoV1(ctx, contaID)
	if err != nil || !cfg.Enabled {
		return // conta sem distribuição ligada (ou sem a tabela ainda): nada a fazer
	}
	if (quando == "criacao" && !cfg.OnCreate) || (quando == "handoff" && !cfg.OnHandoff) {
		return
	}
	s.distribuirNoRodizio(ctx, contaID, conv.ID)
}

// SetConversationAssignee é a atribuição MANUAL: o seletor da ficha e o
// "pegar para mim" do inbox.
func (s *Servidor) SetConversationAssignee(ctx context.Context, req gen.SetConversationAssigneeRequestObject) (gen.SetConversationAssigneeResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o responsável (ou nulo para devolver o lead à fila).")
	}

	// Nulo devolve à fila; com id, a pessoa precisa ser elegível — atribuir a
	// quem não é da conta deixaria o lead num limbo que ninguém vê.
	var alvo pgtype.UUID
	if req.Body.AssigneeUserID != nil {
		if err := s.validarResponsavel(ctx, req.AccountID, *req.Body.AssigneeUserID); err != nil {
			return nil, err
		}
		alvo = pgUUID(*req.Body.AssigneeUserID)
	}

	conv, err := s.q().DefinirResponsavelV1(ctx, dbv1.DefinirResponsavelV1Params{
		ID: req.ConversationID, AccountID: req.AccountID, AssigneeUserID: alvo,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	s.publicarEvento(ctx, req.AccountID, eventoConversaAlterada, conv.ID)
	return gen.SetConversationAssignee200JSONResponse(s.conversaComResponsavel(ctx, conv)), nil
}

// validarResponsavel recusa quem não recebe lead na conta: atribuir a quem não
// é admin ou operador dela deixaria o lead num limbo que ninguém vê.
func (s *Servidor) validarResponsavel(ctx context.Context, contaID, usuarioID uuid.UUID) error {
	elegiveis, err := s.q().ListarElegiveisV1(ctx, contaID)
	if err != nil {
		return transport.Interno(err)
	}
	for _, e := range elegiveis {
		if e.UserID == usuarioID {
			return nil
		}
	}
	return transport.Conflict("responsavel_inelegivel",
		"Esse usuário não recebe lead nesta conta: só admin e operator podem ser responsáveis.")
}

// conversaComResponsavel é paraConversaV1 mais o nome do responsável. O nome
// mora em users, então só quem tem banco à mão resolve — por isso não entra no
// mapper puro.
func (s *Servidor) conversaComResponsavel(ctx context.Context, c dbv1.Conversation) gen.Conversation {
	out := paraConversaV1(c)
	if !c.AssigneeUserID.Valid {
		return out
	}
	dono := uuid.UUID(c.AssigneeUserID.Bytes)
	out.AssigneeUserID = &dono
	if u, err := s.q().BuscarUsuarioPorIDV1(ctx, dono); err == nil {
		nome := u.Name
		out.AssigneeName = &nome
	}
	return out
}

// ListAssignees alimenta o seletor de responsável e mostra a carga de cada um.
func (s *Servidor) ListAssignees(ctx context.Context, req gen.ListAssigneesRequestObject) (gen.ListAssigneesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	linhas, err := s.q().ListarElegiveisV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.Assignee, 0, len(linhas))
	for _, l := range linhas {
		email := openapiEmail(l.Email)
		itens = append(itens, gen.Assignee{
			UserID: l.UserID, Name: l.Name, Email: &email,
			Role: gen.Role(l.Role), OpenLeads: int(l.LeadsAbertos),
		})
	}
	return gen.ListAssignees200JSONResponse{Items: itens}, nil
}

func (s *Servidor) GetAssignmentConfig(ctx context.Context, req gen.GetAssignmentConfigRequestObject) (gen.GetAssignmentConfigResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	cfg, err := s.q().BuscarConfigAtribuicaoV1(ctx, req.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Conta que nunca configurou: o padrão é desligado, com os dois
		// momentos prontos para quando alguém ligar.
		return gen.GetAssignmentConfig200JSONResponse{Enabled: false, OnCreate: true, OnHandoff: true}, nil
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.GetAssignmentConfig200JSONResponse(paraConfigAtribuicao(cfg)), nil
}

func (s *Servidor) SetAssignmentConfig(ctx context.Context, req gen.SetAssignmentConfigRequestObject) (gen.SetAssignmentConfigResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe se a distribuição automática fica ligada.")
	}
	escolhidos, err := s.escolhidosValidos(ctx, req.AccountID, req.Body.Participants)
	if err != nil {
		return nil, err
	}
	cfg, err := s.q().SalvarConfigAtribuicaoV1(ctx, dbv1.SalvarConfigAtribuicaoV1Params{
		AccountID:        req.AccountID,
		Enabled:          req.Body.Enabled,
		OnCreate:         req.Body.OnCreate == nil || *req.Body.OnCreate,
		OnHandoff:        req.Body.OnHandoff == nil || *req.Body.OnHandoff,
		MembrosDoRodizio: escolhidos,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetAssignmentConfig200JSONResponse(paraConfigAtribuicao(cfg)), nil
}

// escolhidosValidos confere a lista do rodízio contra quem recebe lead na
// conta. nil (campo ausente) = todos, e segue nil. Lista vazia é recusada: o
// jeito de ninguém receber é desligar a distribuição, não esvaziar a fila — que
// deixaria o rodízio ligado distribuindo para ninguém, sem aviso.
func (s *Servidor) escolhidosValidos(ctx context.Context, contaID uuid.UUID, pedidos []uuid.UUID) ([]uuid.UUID, error) {
	if pedidos == nil {
		return nil, nil
	}
	if len(pedidos) == 0 {
		return nil, transport.Conflict("rodizio_vazio",
			"Deixe ao menos uma pessoa no rodízio. Para ninguém receber leads automaticamente, desligue a distribuição.")
	}
	elegiveis, err := s.q().ListarElegiveisV1(ctx, contaID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	pode := make(map[uuid.UUID]bool, len(elegiveis))
	for _, e := range elegiveis {
		pode[e.UserID] = true
	}
	vistos := make(map[uuid.UUID]bool, len(pedidos))
	lista := make([]uuid.UUID, 0, len(pedidos))
	for _, id := range pedidos {
		if !pode[id] {
			return nil, transport.Conflict("membro_inelegivel",
				"Só admin e operador desta conta podem entrar no rodízio. Atualize a página e escolha de novo.")
		}
		if !vistos[id] {
			vistos[id] = true
			lista = append(lista, id)
		}
	}
	return lista, nil
}

func paraConfigAtribuicao(c dbv1.AssignmentConfig) gen.AssignmentConfig {
	out := gen.AssignmentConfig{Enabled: c.Enabled, OnCreate: c.OnCreate, OnHandoff: c.OnHandoff}
	if c.MembrosDoRodizio != nil {
		out.Participants = c.MembrosDoRodizio
	}
	if quando := quandoContrato(c.UpdatedAt); !quando.IsZero() {
		out.UpdatedAt = &quando
	}
	if c.LastAssigneeUserID.Valid {
		ultimo := uuid.UUID(c.LastAssigneeUserID.Bytes)
		out.LastAssigneeUserID = &ultimo
	}
	return out
}

// atribuirMembroDaConta é o braço NATIVO de atribuir_responsavel: a regra
// escolheu uma pessoa da casa, e a atribuição acontece na conversa, não no card.
//
// É o que torna a distribuição possível sem Kommo. O rodízio já dava um dono
// por vez; faltava poder dizer "os leads desta campanha vão para a Karol" — e
// isso só existia pelo CRM, com id inteiro de usuário do Kommo.
//
// Recusa quem não é elegível pelo mesmo motivo da atribuição manual: lead com
// dono que não atende é lead que ninguém vê.
func (s *Servidor) atribuirMembroDaConta(
	ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation,
	membro uuid.UUID, a gen.ActionAtribuirResponsavel,
) (string, bool) {
	// somente_se_vago tem o mesmo sentido dos dois lados: aqui, "vago" é a
	// conversa ainda sem dono. Sem isso, uma regra periódica tiraria o lead de
	// quem já o assumiu a cada rodada.
	if a.SomenteSeVago != nil && *a.SomenteSeVago && conv.AssigneeUserID.Valid {
		return "o lead já tem responsável; a regra só direciona os vagos", true
	}
	if conv.AssigneeUserID.Valid && uuid.UUID(conv.AssigneeUserID.Bytes) == membro {
		return "o lead já estava com este responsável", true
	}

	elegiveis, err := s.q().ListarElegiveisV1(ctx, contaID)
	if err != nil {
		return "falha ao ler a fila de atendimento: " + err.Error(), false
	}
	nome := ""
	for _, e := range elegiveis {
		if e.UserID == membro {
			nome = e.Name
			break
		}
	}
	if nome == "" {
		return "a pessoa escolhida na regra não recebe lead nesta conta (só admin e operator recebem)", false
	}

	if _, err := s.q().DefinirResponsavelV1(ctx, dbv1.DefinirResponsavelV1Params{
		ID: conv.ID, AccountID: contaID, AssigneeUserID: pgUUID(membro),
	}); err != nil {
		return "falha ao gravar o responsável: " + err.Error(), false
	}
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, conv.ID)
	return "lead direcionado para " + nome, true
}
