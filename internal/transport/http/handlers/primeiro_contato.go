package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// primeiroContatoDoImportado roda a cada mensagem de lead e só faz algo para
// quem veio de planilha. A primeira mensagem é o nascimento de fato desse
// lead: ele entra no inbox e nas automações por tempo (as guardas olham
// first_contact_at), adota a grafia do WhatsApp e, em conta com Kommo, ganha o
// card — só agora, porque abrir mil cards no dia da importação encheria o CRM
// de gente que talvez nunca responda.
//
// Devolve a conversa como ficou: quem reage à mensagem (IA, automações) precisa
// já ver o card e a etapa novos.
func (s *Servidor) primeiroContatoDoImportado(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada) dbv1.Conversation {
	q := s.q()
	_, err := q.ReivindicarPrimeiroContatoV1(ctx, dbv1.ReivindicarPrimeiroContatoV1Params{ConversationID: conv.ID, AccountID: contaID})
	switch {
	case err == nil:
		// A grafia só é adotada quando o WhatsApp deu o número real: um @lid
		// não é telefone, e trocar por ele cortaria o envio.
		fone := conv.Phone
		if !ehIdentificadorLID(ev.Telefone) {
			fone = telefoneDoJID(ev.Telefone)
		}
		atualizada, err := q.AdotarGrafiaDoWhatsAppV1(ctx, dbv1.AdotarGrafiaDoWhatsAppV1Params{
			ID: conv.ID, AccountID: contaID, Phone: fone, NomeWhatsapp: strings.TrimSpace(ev.NomeContato),
		})
		if err != nil {
			s.log.WarnContext(ctx, "não consegui adotar a grafia do WhatsApp no lead importado", "conversa", conv.ID, "err", err)
		} else {
			conv = atualizada
		}
		s.log.InfoContext(ctx, "lead importado escreveu pela primeira vez", "conta", contaID, "conversa", conv.ID)
	case !errors.Is(err, pgx.ErrNoRows):
		s.log.WarnContext(ctx, "não consegui marcar o primeiro contato do lead importado", "conversa", conv.ID, "err", err)
		return conv
	}

	// O card é tentado a cada mensagem até dar certo (teto de 5 na query):
	// um Kommo fora do ar no primeiro contato não deixa o lead sem card.
	marca, err := q.ReivindicarCardDoImportadoV1(ctx, dbv1.ReivindicarCardDoImportadoV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.WarnContext(ctx, "não consegui reivindicar o card do lead importado", "conversa", conv.ID, "err", err)
		}
		return conv
	}
	// Uma resolução por número POR VEZ neste processo, pelo mesmo motivo da
	// criação de conversa: duas mensagens seguidas abririam dois cards.
	chave := "card:" + contaID.String() + ":" + account.ChaveTelefone(conv.Phone)
	v, _, _ := s.criacoesDeConversa.Do(chave, func() (any, error) {
		ctx, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancelar()
		return s.cardDoImportado(ctx, contaID, conv, marca), nil
	})
	return v.(dbv1.Conversation)
}

// cardDoImportado vincula o card que o número já tem ou abre um na etapa que a
// planilha deu. Card existente é do Kommo: não é movido, e só recebe os campos
// que estão vazios lá.
func (s *Servidor) cardDoImportado(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, marca dbv1.ImportedLead) dbv1.Conversation {
	q := s.q()
	concluir := func(status, erro string) {
		if err := q.ConcluirCardDoImportadoV1(ctx, dbv1.ConcluirCardDoImportadoV1Params{
			ConversationID: conv.ID, AccountID: contaID, CardStatus: status, CardError: erro,
		}); err != nil {
			s.log.WarnContext(ctx, "não consegui registrar o desfecho do card do lead importado", "conversa", conv.ID, "err", err)
		}
	}
	falhar := func(motivo string, err error) dbv1.Conversation {
		s.log.WarnContext(ctx, "card do lead importado não saiu; tento de novo na próxima mensagem",
			"conta", contaID, "conversa", conv.ID, "tentativa", marca.CardAttempts, "motivo", motivo, "err", err)
		concluir("failed", motivo)
		return conv
	}

	if conv.ExternalLeadID != nil {
		// Alguém (webhook do Kommo, varredura) já ligou um card.
		concluir("done", "")
		return conv
	}
	kc, err := s.clienteKommo(ctx, contaID)
	if err != nil {
		return falhar("O Kommo desta conta não está conectado. Reconecte em Configurações › Kommo.", err)
	}
	if s.ehNumeroDaEquipe(ctx, contaID, conv.Phone) {
		return falhar("Este número é da equipe (resumo diário): não abrimos card para gente da casa.", nil)
	}

	valores, err := q.ValoresParaOCardV1(ctx, dbv1.ValoresParaOCardV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err != nil {
		return falhar("Não consegui ler a ficha do lead.", err)
	}
	local := s.localDaConta(ctx, contaID)
	campos, camposDoContato := map[int64]any{}, map[int64]any{}
	for _, v := range valores {
		campo := dbv1.CustomField{ID: v.ID, Name: v.Name, FieldType: v.FieldType, Enums: v.Enums}
		valor, ok := formatarValorCampo(campo, v.Value, local)
		if !ok {
			continue
		}
		switch entidadeDoContrato(v.Entity) {
		case gen.EntityTypeLead:
			campos[v.ExternalID] = valor
		case gen.EntityTypeContact:
			camposDoContato[v.ExternalID] = valor
		}
	}

	existente, err := account.CardMaisAntigoPorTelefone(ctx, kc, conv.Phone)
	if err != nil {
		return falhar("Não consegui procurar o número no Kommo.", err)
	}
	lead := existente
	criado := false
	if lead == 0 {
		novo := account.NovoLead{
			Nome: conv.Name, Telefone: conv.Phone, Email: conv.Email,
			Campos: campos, CamposDoContato: camposDoContato,
		}
		if par, err := q.EtapaExternaPorNomesV1(ctx, dbv1.EtapaExternaPorNomesV1Params{
			AccountID: contaID, Funil: conv.Funnel, Etapa: conv.Stage,
		}); err == nil {
			novo.FunilExternoID, novo.EtapaExternaID = par.FunilExterno, par.EtapaExterna
		}
		lead, err = kc.CriarLeadCom(ctx, novo)
		if errors.Is(err, account.ErrDadosRecusados) {
			// O Kommo recusou o pacote (um campo que ele não aceita derruba o
			// card inteiro). Recusa é certeza de que nada foi criado: abre o
			// card simples e manda o resto peça por peça, e o que falhar fica
			// só de fora — o lead não fica sem card por causa de um campo.
			s.log.WarnContext(ctx, "o Kommo recusou o card completo do lead importado; abrindo o simples", "conversa", conv.ID, "err", err)
			if lead, err = kc.CriarLead(ctx, conv.Name, conv.Phone); err == nil && lead != 0 {
				if novo.EtapaExternaID != 0 {
					if err := kc.MoverCard(ctx, lead, novo.EtapaExternaID); err != nil {
						s.log.WarnContext(ctx, "card aberto, mas não consegui pô-lo na etapa da planilha", "lead", lead, "err", err)
					}
				}
				s.preencherCamposNoCard(ctx, kc, lead, campos, nil)
				s.preencherCamposNoContato(ctx, kc, lead, camposDoContato)
			}
		}
		if err != nil || lead == 0 {
			return falhar("Não consegui abrir o card no Kommo.", err)
		}
		criado = true
		s.log.InfoContext(ctx, "card aberto no Kommo para lead importado", "conta", contaID, "conversa", conv.ID, "lead", lead)
	}

	n, err := q.VincularCardDaConversaV1(ctx, dbv1.VincularCardDaConversaV1Params{ID: conv.ID, AccountID: contaID, ExternalLeadID: &lead})
	if err != nil {
		return falhar("Não consegui gravar o card na conversa.", err)
	}
	if n == 0 {
		// Outro caminho ligou um card entre a leitura e agora: o dele vale.
		concluir("done", "")
		return s.conversaAtual(ctx, contaID, conv)
	}

	if !criado {
		// Card que já existia: adota a etapa dele e completa só o vazio.
		if cheios, err := kc.CamposDoLead(ctx, lead); err == nil {
			s.preencherCamposNoCard(ctx, kc, lead, campos, cheios)
		} else {
			s.log.WarnContext(ctx, "vinculei o card, mas não consegui ler os campos dele", "lead", lead, "err", err)
		}
	}
	// A conversa passa a mostrar a etapa em que o card está de fato (a do
	// card existente, ou a que o Kommo escolheu quando a da planilha não
	// existe lá).
	if funil, etapa, ok := s.EtapaDoCard(ctx, contaID, kc, lead); ok {
		if err := s.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
			Funnel: funil, Stage: etapa, ID: conv.ID, AccountID: contaID,
		}); err != nil {
			s.log.WarnContext(ctx, "não consegui adotar a etapa do card", "conversa", conv.ID, "err", err)
		}
	}
	concluir("done", "")
	return s.conversaAtual(ctx, contaID, conv)
}

// preencherCamposNoCard manda um campo por vez, pulando os que o card já tem.
// Falha num campo não para os outros.
func (s *Servidor) preencherCamposNoCard(ctx context.Context, kc account.KommoClient, lead int64, campos map[int64]any, cheios map[int64][]string) {
	for id, valor := range campos {
		if len(cheios[id]) > 0 {
			continue
		}
		if err := kc.PreencherCampo(ctx, lead, id, valor); err != nil {
			s.log.WarnContext(ctx, "não consegui preencher um campo no card do lead importado", "lead", lead, "campo", id, "err", err)
		}
	}
}

// preencherCamposNoContato é o campo a campo do contato do card (o caminho de
// reserva, quando o card completo foi recusado). Falha num campo não para os
// outros.
func (s *Servidor) preencherCamposNoContato(ctx context.Context, kc account.KommoClient, lead int64, campos map[int64]any) {
	if len(campos) == 0 {
		return
	}
	card, err := kc.LeadPorID(ctx, lead)
	if err != nil || card.ContatoID == 0 {
		s.log.WarnContext(ctx, "card aberto, mas não achei o contato dele para os campos de contato", "lead", lead, "err", err)
		return
	}
	for id, valor := range campos {
		if err := kc.PreencherCampoDoContato(ctx, card.ContatoID, id, valor); err != nil {
			s.log.WarnContext(ctx, "não consegui preencher um campo no contato do lead importado", "contato", card.ContatoID, "campo", id, "err", err)
		}
	}
}

func (s *Servidor) conversaAtual(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) dbv1.Conversation {
	if atual, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conv.ID, AccountID: contaID}); err == nil {
		return atual
	}
	return conv
}
