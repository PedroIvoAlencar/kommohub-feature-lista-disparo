package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// O CRM nativo: em conta sem Kommo, a etapa do lead vive na própria conversa e
// o valor de campo vive em custom_field_values. Este arquivo carrega o
// movimento local de etapa (IA, automação e gente), a escrita de campo com
// dois destinos e a ficha que o painel lê.

// moverConversaLocal muda a etapa da CONVERSA — o movimento do CRM nativo.
// As mesmas travas da IA valem aqui quando permitirRetroceder é falso:
// recusaMovimentoDoCard é pura e opera sobre etapas locais. Movimento de
// humano passa permitirRetroceder=true e pode inclusive trocar de funil. O
// autor vai para o histórico de etapa.
func (s *Servidor) moverConversaLocal(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, etapaID uuid.UUID, permitirRetroceder bool, autor autorDoMovimento) (string, bool) {
	destino, err := s.q().BuscarEtapaComFunilV1(ctx, dbv1.BuscarEtapaComFunilV1Params{ID: etapaID, AccountID: contaID})
	if err != nil {
		return "etapa não encontrada", false
	}

	if strings.EqualFold(conv.Stage, destino.EtapaNome) && strings.EqualFold(conv.Funnel, destino.FunilNome) {
		return fmt.Sprintf("o lead já está na etapa %q", destino.EtapaNome), true
	}

	if atual, errAtual := s.q().BuscarEtapaPorNomeV1(ctx, dbv1.BuscarEtapaPorNomeV1Params{
		AccountID: contaID, Funil: conv.Funnel, Etapa: conv.Stage,
	}); errAtual == nil {
		alvo, errAlvo := s.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: etapaID, AccountID: contaID})
		if errAlvo == nil && !permitirRetroceder {
			if motivo := recusaMovimentoDoCard(atual, alvo, false); motivo != "" {
				s.log.InfoContext(ctx, "movimento local recusado",
					"conta", contaID, "conversa", conv.ID, "de", conv.Stage, "para", destino.EtapaNome, "motivo", motivo)
				return motivo, false
			}
		}
	}
	// Conversa ainda sem etapa (nasceu antes de haver funil): qualquer destino
	// vale — é a adoção do lead pelo CRM.

	if err := s.gravarEtapa(ctx, autor, dbv1.AtualizarEtapaConversaV1Params{
		ID: conv.ID, AccountID: contaID, Funnel: destino.FunilNome, Stage: destino.EtapaNome,
	}); err != nil {
		return "falha ao mover: " + err.Error(), false
	}
	s.publicarEvento(ctx, contaID, sse.EventoConversaAlterada, conv.ID)
	s.log.InfoContext(ctx, "lead movido de etapa no CRM nativo",
		"conta", contaID, "conversa", conv.ID, "de", conv.Stage, "para", destino.EtapaNome)
	return fmt.Sprintf("lead movido para a etapa %q", destino.EtapaNome), true
}

// gravarCampoNaFicha valida o valor pelo tipo do campo e escreve no destino
// certo: card do Kommo quando o campo é sincronizado E a conta tem CRM;
// custom_field_values nos demais casos. É o miolo comum da IA e da equipe.
func (s *Servidor) gravarCampoNaFicha(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, campo dbv1.CustomField, bruto, autor string) (string, bool) {
	valorLimpo := strings.TrimSpace(bruto)
	if valorLimpo == "" {
		if err := s.q().LimparValorCampoV1(ctx, dbv1.LimparValorCampoV1Params{
			ConversationID: conv.ID, FieldID: campo.ID, AccountID: contaID,
		}); err != nil {
			return "falha ao limpar o campo: " + err.Error(), false
		}
		s.publicarEvento(ctx, contaID, sse.EventoConversaAlterada, conv.ID)
		return fmt.Sprintf("campo %q limpo", campo.Name), true
	}

	valor, ok := formatarValorCampo(campo, valorLimpo, s.localDaConta(ctx, contaID))
	if !ok {
		return fmt.Sprintf("valor %q não serve para o campo %q (%s)", valorLimpo, campo.Name, campo.FieldType), false
	}

	// Campo sincronizado numa conta com Kommo: o card de lá é a verdade — e o
	// espelho local também recebe, para a ficha do painel não depender de uma
	// ida ao CRM a cada abertura.
	// Campo de contato vai para o contato principal do card: no Kommo ele não
	// existe no card, e o id dele lá é recusado.
	if campo.ExternalID != nil && !s.aguardaPrimeiroContato(ctx, contaID, conv.ID) {
		if kc, err := s.clienteKommo(ctx, contaID); err == nil && kc != nil {
			if alvo, temCard := s.cardAlvo(ctx, conv, kc); temCard {
				switch entidadeDoContrato(campo.Entity) {
				case gen.EntityTypeLead:
					if err := kc.PreencherCampo(ctx, alvo, *campo.ExternalID, valor); err != nil {
						return "falha ao preencher o campo no Kommo: " + err.Error(), false
					}
				case gen.EntityTypeContact:
					card, err := kc.LeadPorID(ctx, alvo)
					if err != nil || card.ContatoID == 0 {
						return "o card deste lead no Kommo não tem contato para receber o campo", false
					}
					if err := kc.PreencherCampoDoContato(ctx, card.ContatoID, *campo.ExternalID, valor); err != nil {
						return "falha ao preencher o campo do contato no Kommo: " + err.Error(), false
					}
				}
			}
		}
	}

	if err := s.q().SalvarValorCampoV1(ctx, dbv1.SalvarValorCampoV1Params{
		AccountID: contaID, ConversationID: conv.ID, FieldID: campo.ID,
		Value: valorLimpo, FilledBy: autor,
	}); err != nil {
		return "falha ao gravar o campo: " + err.Error(), false
	}
	s.publicarEvento(ctx, contaID, sse.EventoConversaAlterada, conv.ID)
	return fmt.Sprintf("campo %q preenchido", campo.Name), true
}

// fichaDaConversa monta os campos do lead_card: TODA definição de campo da
// entidade lead, com o valor local quando houver. Campo sem valor entra com
// filled=false — é o que alimenta {{campos_pendentes}} e a ficha editável.
func (s *Servidor) fichaDaConversa(ctx context.Context, contaID, conversaID uuid.UUID) []gen.LeadCardField {
	return s.fichaDaEntidade(ctx, contaID, conversaID, "lead")
}

// fichaDaEntidade é a ficha de uma entidade só: "lead" ou "contact".
func (s *Servidor) fichaDaEntidade(ctx context.Context, contaID, conversaID uuid.UUID, entidade string) []gen.LeadCardField {
	defs, err := s.q().ListarCamposV1(ctx, dbv1.ListarCamposV1Params{AccountID: contaID, Entity: entidade})
	if err != nil {
		return nil
	}
	valores, _ := s.q().ListarValoresDaConversaV1(ctx, dbv1.ListarValoresDaConversaV1Params{
		AccountID: contaID, ConversationID: conversaID,
	})
	porCampo := map[uuid.UUID]dbv1.ListarValoresDaConversaV1Row{}
	for _, v := range valores {
		porCampo[v.FieldID] = v
	}

	out := make([]gen.LeadCardField, 0, len(defs))
	for _, d := range defs {
		f := gen.LeadCardField{FieldID: d.ID, Name: d.Name, FieldType: gen.FieldType(d.FieldType)}
		if v, ok := porCampo[d.ID]; ok && v.Value != "" {
			valor := v.Value
			autor := gen.LeadCardFieldFilledBy(v.FilledBy)
			f.Filled, f.Value, f.FilledBy = true, &valor, &autor
			if v.UpdatedAt.Valid {
				quando := v.UpdatedAt.Time
				f.FilledAt = &quando
			}
		}
		out = append(out, f)
	}
	return out
}

// MoveConversationStage é o movimento HUMANO: o arrastar do kanban e o seletor
// da ficha. Gente pode mover para qualquer etapa, inclusive voltar — as travas
// de retrocesso existem para a IA e as automações.
func (s *Servidor) MoveConversationStage(ctx context.Context, req gen.MoveConversationStageRequestObject) (gen.MoveConversationStageResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a etapa de destino.")
	}
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	if err := s.moverEtapaPelaEquipe(ctx, req.AccountID, conv, req.Body.StageID, claims.UserID); err != nil {
		return nil, err
	}

	c, err := s.conversas.Buscar(ctx, claims.UserID, req.AccountID, req.ConversationID)
	if err != nil {
		return nil, erroDeConversa(err)
	}
	return gen.MoveConversationStage200JSONResponse(paraConversaDoContrato(c)), nil
}

// moverEtapaPelaEquipe é o movimento HUMANO (quadro, ficha, cadastro): pode ir
// a qualquer etapa, inclusive voltar. Conta com Kommo e etapa sincronizada: o
// card de lá acompanha, e se o CRM recusar (etapa de outro funil, por exemplo)
// nada muda aqui também.
func (s *Servidor) moverEtapaPelaEquipe(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, etapaID, usuario uuid.UUID) error {
	etapa, err := s.q().BuscarEtapaComFunilV1(ctx, dbv1.BuscarEtapaComFunilV1Params{ID: etapaID, AccountID: contaID})
	if err != nil {
		return transport.NotFound("Etapa não encontrada.")
	}
	if etapa.EtapaExt != nil && !s.aguardaPrimeiroContato(ctx, contaID, conv.ID) {
		if kc, errK := s.clienteKommo(ctx, contaID); errK == nil && kc != nil {
			if alvo, temCard := s.cardAlvo(ctx, conv, kc); temCard {
				if err := kc.MoverCard(ctx, alvo, *etapa.EtapaExt); err != nil {
					return transport.Conflict("movimento_recusado",
						"O Kommo recusou o movimento: "+err.Error())
				}
			}
		}
	}
	if motivo, ok := s.moverConversaLocal(ctx, contaID, conv, etapaID, true, movidoPelaEquipe(usuario)); !ok {
		return transport.Conflict("movimento_recusado", "Movimento recusado: "+motivo)
	}
	return nil
}

// aguardaPrimeiroContato: lead de planilha ou cadastrado no painel que ainda não
// escreveu. Mover e preencher ficam só no painel — o card do Kommo nasce, ou é
// vinculado, no primeiro contato (primeiro_contato.go), levando a etapa e os
// campos daqui. Sem esta trava, a busca do card por telefone acharia um card
// antigo do número e escreveria nele antes de a pessoa aparecer.
func (s *Servidor) aguardaPrimeiroContato(ctx context.Context, contaID, conversaID uuid.UUID) bool {
	aguardando, err := s.q().LeadAguardandoV1(ctx, dbv1.LeadAguardandoV1Params{ConversationID: conversaID, AccountID: contaID})
	return err == nil && aguardando
}

// PutConversationFieldValue é a equipe preenchendo a ficha pelo painel.
func (s *Servidor) PutConversationFieldValue(ctx context.Context, req gen.PutConversationFieldValueRequestObject) (gen.PutConversationFieldValueResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o valor do campo.")
	}
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	campo, err := s.q().BuscarCampoV1(ctx, dbv1.BuscarCampoV1Params{ID: req.FieldID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Campo não encontrado.")
	}

	msg, ok := s.gravarCampoNaFicha(ctx, req.AccountID, conv, campo, req.Body.Value, "human")
	if !ok {
		return nil, &transport.ErroAPI{Status: 422, Code: "campo_invalido", Msg: msg}
	}

	f := gen.LeadCardField{FieldID: campo.ID, Name: campo.Name, FieldType: gen.FieldType(campo.FieldType)}
	if valor := strings.TrimSpace(req.Body.Value); valor != "" {
		agora := time.Now().UTC()
		autor := gen.LeadCardFieldFilledBy("human")
		f.Filled, f.Value, f.FilledAt, f.FilledBy = true, &valor, &agora, &autor
	}
	return gen.PutConversationFieldValue200JSONResponse(f), nil
}
