package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Duas ferramentas que as automações já tinham e o agente não: escrever nota no
// card e abrir tarefa.
//
// A assimetria era estranha na prática: uma regra de automação registrava a
// conversa no histórico do CRM, mas a IA — que é quem estava conversando —
// não conseguia. Quem trabalha o lead abre o card no Kommo, não o nosso painel;
// sem nota, tudo que a IA apurou ficava só do nosso lado.

// prazoPadraoDaNotaDeIA é a janela em que uma nota de texto igual é considerada
// repetida. A IA reconta o mesmo fato a cada volta do turno se deixarmos.
const janelaDeNotaRepetida = 12

// ferramentaCriarNota escreve uma nota no histórico do card.
//
// Lê as notas recentes antes de escrever: o modelo repete o mesmo resumo entre
// voltas do turno, e nota duplicada no card é ruído para quem trabalha o lead —
// o mesmo motivo pelo qual NotasDoLead existe.
func (s *Servidor) ferramentaCriarNota(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient, args json.RawMessage) string {
	var a struct {
		Texto string `json:"texto"`
	}
	_ = json.Unmarshal(args, &a)
	texto := strings.TrimSpace(a.Texto)
	if texto == "" {
		return "não escrevi a nota: o texto veio vazio"
	}

	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo"
	}

	if recentes, err := kc.NotasDoLead(ctx, alvo, janelaDeNotaRepetida); err == nil {
		for _, n := range recentes {
			if strings.EqualFold(strings.TrimSpace(n), texto) {
				return fmt.Sprintf("esta nota já estava no card %d — nada escrito", alvo)
			}
		}
	}

	if err := kc.CriarNota(ctx, alvo, texto); err != nil {
		return "não consegui escrever a nota no card: " + err.Error()
	}
	return fmt.Sprintf("nota escrita no card %d", alvo)
}

// ferramentaCriarTarefa abre uma tarefa no card.
//
// Duas guardas, as mesmas da ação de automação e pelo mesmo motivo: não empilha
// tarefa se o card já tem uma em aberto (a IA pediria de novo a cada volta), e a
// tarefa vai para o responsável do card — tarefa na agenda do usuário do token,
// que é robô, ninguém vê.
func (s *Servidor) ferramentaCriarTarefa(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient, args json.RawMessage) string {
	var a struct {
		Texto     string `json:"texto"`
		EmMinutos int32  `json:"em_minutos"`
	}
	_ = json.Unmarshal(args, &a)
	texto := strings.TrimSpace(a.Texto)
	if texto == "" {
		return "não criei a tarefa: o texto veio vazio"
	}

	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo"
	}

	abertas, err := kc.TarefasDoLead(ctx, alvo, true)
	if err != nil {
		return "não consegui conferir se o card já tem tarefa aberta: " + err.Error()
	}
	if n := len(abertas); n > 0 {
		return fmt.Sprintf("card %d já tem %d tarefa(s) em aberto — nada criado", alvo, n)
	}

	prazo := a.EmMinutos
	nova := account.NovaTarefa{
		LeadExternoID: alvo,
		Texto:         texto,
		Prazo:         time.Now().Add(prazoDaTarefa(&prazo)),
	}
	if lead, err := kc.LeadPorID(ctx, alvo); err == nil {
		nova.Responsavel = lead.ResponsavelExternoID
	}

	id, err := kc.CriarTarefa(ctx, nova)
	if err != nil {
		return "não consegui criar a tarefa: " + err.Error()
	}
	return fmt.Sprintf("tarefa %d criada no card %d para %s", id, alvo, nova.Prazo.Format("02/01 15:04"))
}

// registrarEventoNoCard existe para o caso de a conta não ter Kommo: a
// ferramenta nem é oferecida, mas se chegar aqui a resposta precisa ser
// legível pelo modelo em vez de um erro de nil.
func semKommoParaEvento(kc account.KommoClient, contaID uuid.UUID) string {
	if kc == nil {
		return fmt.Sprintf("a conta %s não tem Kommo configurado; não há card para registrar", contaID)
	}
	return ""
}

// ferramentaRemoverTag tira UMA tag do card, mantendo as outras.
func (s *Servidor) ferramentaRemoverTag(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, args json.RawMessage) string {
	var a struct {
		TagID string `json:"tag_id"`
	}
	_ = json.Unmarshal(args, &a)
	id, err := uuid.Parse(strings.TrimSpace(a.TagID))
	if err != nil {
		return "não removi a tag: o id veio inválido"
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return "conversa sem lead vinculado no Kommo"
	}
	nome := s.nomeDaTag(ctx, contaID, id)
	if nome == "" {
		return "essa tag não existe nesta conta"
	}
	if err := kc.RemoverTag(ctx, alvo, nome); err != nil {
		return "não consegui remover a tag: " + err.Error()
	}
	return fmt.Sprintf("tag %q removida do card %d", nome, alvo)
}

// ferramentaEncerrarConversa fecha o atendimento.
//
// Encerrar PAUSA a IA — é o que o turno consulta antes de falar. E o
// encerramento é desfeito sozinho quando o lead escreve de novo: sem isso, um
// "obrigado, até mais" encerrado hoje deixaria a conversa muda para sempre, e o
// lead que volta semana que vem não teria resposta.
func (s *Servidor) ferramentaEncerrarConversa(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, args json.RawMessage) string {
	var a struct {
		Motivo string `json:"motivo"`
	}
	_ = json.Unmarshal(args, &a)

	if _, err := s.q().EncerrarConversaV1(ctx, dbv1.EncerrarConversaV1Params{ID: conv.ID, AccountID: contaID}); err != nil {
		return "não consegui encerrar a conversa: " + err.Error()
	}
	motivo := strings.TrimSpace(a.Motivo)
	if motivo == "" {
		return "conversa encerrada"
	}
	return "conversa encerrada: " + motivo
}
