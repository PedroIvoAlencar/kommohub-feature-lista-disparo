package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Varredura de reconciliação: garante que nenhuma conversa da v2 aponte para um
// card duplicado. Para cada conversa, resolve o card mais antigo do TELEFONE (o
// âncora estável, onde a conversa está) e, se o vínculo atual for outro, reaponta.
//
// A escrita (AtualizarExternalLeadV1) só acontece com gravar=true — o padrão é
// dry-run, que percorre e relata sem tocar em nada. Roda pelo binário
// cmd/varredura, deliberadamente, nunca por um request do painel.

// RelatorioVarredura resume o que a varredura viu (e corrigiu, se gravar).
type RelatorioVarredura struct {
	Examinadas     int
	SemTelefone    int                // conversa sem telefone — não dá para ancorar
	SemCardNoKommo int                // o telefone não achou card no Kommo (nada a fazer)
	FalhasLeitura  int                // o Kommo falhou no meio da resolução — pulada NESTA rodada, sem veredito
	EmDuplicata    int                // o card vinculado não é o mais antigo do telefone
	Corrigidas     int                // reapontadas (só com gravar=true)
	Amostras       []AmostraVarredura // dry-run: prévia (≤30) para o operador conferir
	Aplicadas      []AmostraVarredura // gravar: TODA correção escrita, sem teto — a trilha de reversão
	Reancoragens   []AmostraVarredura // divergências onde o card atual NÃO é do telefone — sem teto, para revisão
}

// AmostraVarredura é uma das primeiras divergências, para o operador conferir
// antes de mandar gravar.
type AmostraVarredura struct {
	ConversaID uuid.UUID
	Telefone   string
	CardAtual  int64 // 0 se a conversa não tinha lead vinculado
	CardAntigo int64 // o card mais antigo do telefone
}

const loteVarredura = 500

// VarrerCardsDuplicados percorre as conversas da conta (paginado por id), resolve
// o card mais antigo de cada telefone e aponta as que estão numa cópia ou sem
// vínculo. Com gravar=true, reaponta o external_lead_id — a ÚNICA escrita, feita
// conversa a conversa. maxConversas limita o total examinado (0 = todas). desde
// não-zero restringe às conversas criadas a partir daquele instante (o modo
// incremental da varredura agendada — ver [Servidor.VarrerComKommo]).
func (s *Servidor) VarrerCardsDuplicados(ctx context.Context, contaID uuid.UUID, gravar, conservador bool, desde time.Time, maxConversas int) (RelatorioVarredura, error) {
	// Conta solo (sem subdomínio = sem Kommo) não tem card para reconciliar —
	// relatório vazio, não erro. Sem este curto-circuito, cada rodada agendada
	// imprimiria "erro — credencial não configurada" para clientes só-WhatsApp.
	if sub, err := s.q().BuscarSubdominioDaContaV1(ctx, contaID); err == nil && sub == "" {
		return RelatorioVarredura{}, nil
	}

	kc, err := s.clienteKommo(ctx, contaID)
	if err != nil {
		return RelatorioVarredura{}, err
	}
	return s.VarrerComKommo(ctx, contaID, kc, gravar, conservador, desde, maxConversas)
}

// convLinha é a forma comum das duas queries de listagem (completa e incremental),
// que o sqlc gera como tipos distintos mas idênticos.
type convLinha struct {
	ID             uuid.UUID
	Phone          string
	ExternalLeadID *int64
}

// VarrerComKommo é o núcleo da varredura, com o cliente do Kommo injetado — é o
// que a simulação usa com um Kommo de mentira e um banco de verdade.
//
// conservador=true grava só o dedup seguro (o card atual é uma cópia do mesmo
// telefone) e as órfãs (conversa sem card), ADIANDO as reancoragens — divergências
// onde o card atual é de OUTRO contato — que ficam registradas em Reancoragens
// para revisão, nunca gravadas nesse modo.
//
// desde não-zero liga o modo incremental: só as conversas criadas a partir dele
// entram na varredura. É o que a execução agendada (a cada 10 min) usa para olhar
// apenas os contatos novos, sem revarrer a base inteira e martelar o Kommo.
func (s *Servidor) VarrerComKommo(ctx context.Context, contaID uuid.UUID, kc account.KommoClient, gravar, conservador bool, desde time.Time, maxConversas int) (RelatorioVarredura, error) {
	var rel RelatorioVarredura
	cursor := uuid.Nil
	for {
		lote, err := s.paginaVarredura(ctx, contaID, desde, cursor)
		if err != nil {
			return rel, err
		}
		if len(lote) == 0 {
			break
		}

		for _, c := range lote {
			cursor = c.ID
			if maxConversas > 0 && rel.Examinadas >= maxConversas {
				return rel, nil
			}
			rel.Examinadas++

			if c.Phone == "" {
				rel.SemTelefone++
				continue
			}
			antigo, todos, err := account.ResolverPorTelefone(ctx, kc, c.Phone)
			if err != nil {
				// Erro de leitura NÃO é veredito: antes ele encolhia o conjunto
				// e virava "sem card" (autorizando cópia) ou reancoragem para o
				// card errado. A conversa fica para a próxima rodada.
				rel.FalhasLeitura++
				continue
			}
			if antigo == 0 {
				rel.SemCardNoKommo++
				continue
			}

			atual := int64(0)
			if c.ExternalLeadID != nil {
				atual = *c.ExternalLeadID
			}
			if antigo == atual {
				continue // já está no card mais antigo — nada a fazer
			}

			rel.EmDuplicata++
			amostra := AmostraVarredura{ConversaID: c.ID, Telefone: c.Phone, CardAtual: atual, CardAntigo: antigo}
			if len(rel.Amostras) < 30 {
				rel.Amostras = append(rel.Amostras, amostra)
			}

			// Reancoragem: o card já vinculado não é NENHUM card deste telefone
			// (e não é o caso "sem card", atual==0, que é órfã e só melhora). Em
			// vez de deduplicar uma cópia do mesmo contato, reaponta a conversa
			// para longe de um card de OUTRO contato — a mudança mais forte, onde
			// mora o risco de separar a conversa do card que tem o histórico. No
			// modo conservador ela é adiada: registrada para revisão, nunca gravada.
			if atual != 0 && !contem(todos, atual) {
				rel.Reancoragens = append(rel.Reancoragens, amostra)
				if conservador {
					continue
				}
			}

			if gravar {
				alvo := antigo
				if err := s.q().AtualizarExternalLeadV1(ctx, dbv1.AtualizarExternalLeadV1Params{
					ID: c.ID, AccountID: contaID, ExternalLeadID: &alvo,
				}); err == nil {
					rel.Corrigidas++
					// Banco de produção sem backup: registramos CADA reaponte
					// (de→para) para poder reverter conversa a conversa. Ao
					// contrário de Amostras, esta lista não tem teto — é o mapa
					// completo do que mudou.
					rel.Aplicadas = append(rel.Aplicadas, amostra)
				}
			}
		}

		if len(lote) < loteVarredura {
			break
		}
	}
	return rel, nil
}

// paginaVarredura busca a próxima página de conversas (após o cursor). Com desde
// zero varre tudo; com desde não-zero, só as criadas a partir dele. As duas
// queries do sqlc têm tipos de linha distintos, então normalizamos para convLinha.
func (s *Servidor) paginaVarredura(ctx context.Context, contaID uuid.UUID, desde time.Time, cursor uuid.UUID) ([]convLinha, error) {
	if desde.IsZero() {
		rows, err := s.q().ListarConversasParaVarreduraV1(ctx, dbv1.ListarConversasParaVarreduraV1Params{
			AccountID: contaID, Apos: cursor, Lim: loteVarredura,
		})
		if err != nil {
			return nil, err
		}
		out := make([]convLinha, len(rows))
		for i, r := range rows {
			out[i] = convLinha{ID: r.ID, Phone: r.Phone, ExternalLeadID: r.ExternalLeadID}
		}
		return out, nil
	}
	rows, err := s.q().ListarConversasNovasParaVarreduraV1(ctx, dbv1.ListarConversasNovasParaVarreduraV1Params{
		AccountID: contaID, Desde: pgtype.Timestamptz{Time: desde, Valid: true}, Apos: cursor, Lim: loteVarredura,
	})
	if err != nil {
		return nil, err
	}
	out := make([]convLinha, len(rows))
	for i, r := range rows {
		out[i] = convLinha{ID: r.ID, Phone: r.Phone, ExternalLeadID: r.ExternalLeadID}
	}
	return out, nil
}

func contem(ids []int64, alvo int64) bool {
	for _, id := range ids {
		if id == alvo {
			return true
		}
	}
	return false
}
