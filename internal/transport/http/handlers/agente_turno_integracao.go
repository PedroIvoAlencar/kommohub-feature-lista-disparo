package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O turno da IA numa conversa de integração: o que muda é que ele responde UM
// fio, com as regras dele.

// motivoDeNaoResponderNaIntegracao diz por que a IA não responde esta
// conversa de integração agora. Vazio: responde.
func (s *Servidor) motivoDeNaoResponderNaIntegracao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) string {
	_, err := s.fioDaResposta(ctx, contaID, conv, enviaIA, nil)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errNadaAResponder):
		return "nenhuma pergunta ou mensagem esperando resposta nesta conversa"
	case errors.Is(err, errIANoFio):
		m, _ := s.manifestoDe(ctx, string(canalDaConversa(conv)))
		nome := nomeDaIntegracao(string(canalDaConversa(conv)), m)
		return "a IA está desligada no que espera resposta nesta conta do " + nome +
			" (as perguntas públicas e o pós-venda ligam separados em Integrações › " + nome + ")"
	}
	return "não deu para saber o que responder nesta conversa: " + err.Error()
}

// ferramentasDoFio tira o que o fio não aceita: a pergunta do anúncio não
// recebe foto (enviar_produto) nem cadência (agendar_followup).
func (s *Servidor) ferramentasDoFio(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ferramentas []agent.Ferramenta) []agent.Ferramenta {
	if !ehIntegracao(conv) {
		return ferramentas
	}
	fio, err := s.fioDaResposta(ctx, contaID, conv, enviaIA, nil)
	if err != nil {
		return ferramentas
	}
	out := ferramentas[:0:0]
	for _, f := range ferramentas {
		switch {
		case f.Nome == "enviar_produto" && !fio.regras.AceitaMidia:
		case f.Nome == "agendar_followup" && !fio.regras.Automacoes:
		default:
			out = append(out, f)
		}
	}
	return out
}

// proximoFioDaIntegracao agenda o turno do próximo fio que espera resposta.
// Só depois de uma resposta ter saído: assim um turno que não conseguiu
// responder não se reagenda para sempre — e o fio respondido já não espera.
func (s *Servidor) proximoFioDaIntegracao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) {
	if _, err := s.fioDaResposta(ctx, contaID, conv, enviaIA, nil); err != nil {
		return
	}
	s.agendarTurnoAgente(contaID, conv.ID, 2*time.Second)
}

// noAnuncio é o "no anúncio \"X\"" do histórico, quando a mensagem cita um.
func noAnuncio(contexto []byte) string {
	var c protocolo.Contexto
	if len(contexto) == 0 || json.Unmarshal(contexto, &c) != nil || c.Titulo == "" {
		return ""
	}
	return " no anúncio \"" + c.Titulo + "\""
}
