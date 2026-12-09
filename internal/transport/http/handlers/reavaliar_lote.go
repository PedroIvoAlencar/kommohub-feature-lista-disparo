package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// Reavaliação em lote, sob demanda.
//
// A regra "Revalidar" é periódica e condicionada à etapa de entrada, mas o
// evento periódico não traz etapa: o motor resolve pelo NOME gravado na conversa,
// e a ingestão da v2 cria a conversa sem funil/etapa. Resultado: todo lead que
// entrou pela v2 é invisível para a regra. Enquanto a causa não é corrigida na
// ingestão, este lote roda a MESMA reavaliação diretamente nas conversas.
//
// É operação de produção: escreve na ficha do lead no CRM do cliente. Por isso
// nasce com trava — janela recente, teto por conta, e movimento de card DESLIGADO
// por padrão (mover dispara salesbot do Kommo, que manda mensagem ao cliente).

// AlvoReavaliacao é uma conversa candidata ao lote.
type AlvoReavaliacao struct {
	ContaID, ConversaID uuid.UUID
	ContaNome, Lead     string
	Mensagens           int64
}

// ContasComReavaliacao lista as contas cuja automação de reavaliação está ATIVA
// — é o recorte que o operador pediu: só quem tem a automação habilitada.
func ContasComReavaliacao(ctx context.Context, db *pgxpool.Pool) ([]uuid.UUID, map[uuid.UUID]string, error) {
	rows, err := db.Query(ctx, `
		SELECT DISTINCT a.id, a.name
		FROM accounts a
		JOIN automation_rules r ON r.account_id = a.id
		WHERE r.actions::text LIKE '%reavaliar%' AND r.active
		ORDER BY a.name`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	nomes := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var nome string
		if err := rows.Scan(&id, &nome); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		nomes[id] = nome
	}
	return ids, nomes, rows.Err()
}

// AlvosDaReavaliacao escolhe as conversas que valem uma reavaliação: com
// mensagens de verdade (menos de 3 falas não sustentam uma ficha) e movimento
// recente. O teto por conta é a trava de custo e de raio.
func AlvosDaReavaliacao(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID, nome string, janela time.Duration, teto int) ([]AlvoReavaliacao, error) {
	rows, err := db.Query(ctx, `
		SELECT c.id, coalesce(c.name,''), count(m.id) AS msgs
		FROM conversations c
		JOIN messages m ON m.conversation_id = c.id
		WHERE c.account_id = $1
		  AND c.external_lead_id IS NOT NULL
		  -- Atendida por IA ou por humano: o que vale é o que a CONVERSA diz. O
		  -- trabalho manual é protegido campo a campo, não bloqueando a conversa.
		  AND c.last_message_at > now() - make_interval(secs => $2)
		GROUP BY c.id, c.name
		HAVING count(m.id) >= 3
		ORDER BY max(m.created_at) DESC
		LIMIT $3`, conta, janela.Seconds(), teto)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlvoReavaliacao
	for rows.Next() {
		a := AlvoReavaliacao{ContaID: conta, ContaNome: nome}
		if err := rows.Scan(&a.ConversaID, &a.Lead, &a.Mensagens); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ReavaliarConversa roda a reavaliação de ficha de UMA conversa e devolve o
// relato. comEtapa liga o movimento de card — desligado no lote por padrão.
func (s *Servidor) ReavaliarConversa(ctx context.Context, contaID, conversaID uuid.UUID, comEtapa bool) (string, bool) {
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conversaID, AccountID: contaID})
	if err != nil {
		return "conversa não encontrada: " + err.Error(), false
	}
	kc, err := s.clienteKommo(ctx, contaID)
	if err != nil {
		return "conta sem credencial do Kommo: " + err.Error(), false
	}
	return s.reavaliarFicha(ctx, contaID, conv, kc, comEtapa)
}

// ExplicarFicha replica a extração de UMA conversa SEM escrever nada, e conta o
// que aconteceu em cada etapa: quais campos existem, o que o modelo devolveu
// cru, e a decisão de cada campo (gravaria / pulou e por quê). É a resposta para
// "a revisão saiu imprecisa" — mostra se o erro foi do modelo (leu errado) ou
// nosso (descartamos um valor bom).
func (s *Servidor) ExplicarFicha(ctx context.Context, contaID, conversaID uuid.UUID) string {
	var b strings.Builder

	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conversaID, AccountID: contaID})
	if err != nil {
		return "conversa não encontrada: " + err.Error()
	}
	campos, err := s.q().ListarCamposAiFillV1(ctx, contaID)
	if err != nil {
		return "falha ao listar campos: " + err.Error()
	}
	fmt.Fprintf(&b, "conversa %s  lead %q  funil=%q etapa=%q\n", conv.ID, conv.Name, conv.Funnel, conv.Stage)

	fmt.Fprintf(&b, "\n--- CAMPOS COM IA (%d) ---\n", len(campos))
	for _, c := range campos {
		fmt.Fprintf(&b, "  %-28q tipo=%-9s (canônico %s)\n", c.Name, c.FieldType, tipoCanonicoCampo(c.FieldType))
		if c.AiFillInstruction != "" {
			fmt.Fprintf(&b, "        instrução: %s\n", c.AiFillInstruction)
		}
		if ops := opcoesDeCampo(c.Enums); len(ops) > 0 {
			nomes := make([]string, 0, len(ops))
			for _, o := range ops {
				nomes = append(nomes, o.Value)
			}
			fmt.Fprintf(&b, "        opções: %s\n", strings.Join(nomes, " | "))
		}
	}

	// O que já está gravado na ficha — sem isto não dá para dizer se o valor
	// errado veio desta extração ou de antes. O mapa também é reusado na decisão
	// campo a campo: sem ele o relatório diz "GRAVARIA" para campo que a
	// execução de verdade preservaria, e passa a impressão de que a IA
	// sobrescreve o que o humano digitou — justamente o que ela não faz.
	var jaNoCard map[int64][]string
	if kc, err := s.clienteKommo(ctx, contaID); err == nil && conv.ExternalLeadID != nil {
		if atuais, err := kc.CamposDoLead(ctx, *conv.ExternalLeadID); err == nil {
			jaNoCard = atuais
			fmt.Fprintf(&b, "\n--- O QUE ESTÁ NO CARD AGORA ---\n")
			for _, c := range campos {
				if c.ExternalID == nil {
					continue
				}
				v, tem := atuais[*c.ExternalID]
				if !tem {
					fmt.Fprintf(&b, "  %-28q  (vazio)\n", c.Name)
					continue
				}
				fmt.Fprintf(&b, "  %-28q  %s\n", c.Name, strings.Join(v, " | "))
			}
		}
	}

	historico := s.historicoParaLLM(ctx, contaID, conv.ID)
	fmt.Fprintf(&b, "\n--- CONVERSA ENVIADA AO MODELO: %d fala(s) ---\n", len(historico))
	for i, f := range historico {
		if i >= 30 {
			fmt.Fprintf(&b, "  … (%d falas anteriores omitidas)\n", len(historico)-30)
			break
		}
		fmt.Fprintf(&b, "  [%s] %s\n", f.Papel, encurtar(strings.ReplaceAll(f.Texto, "\n", " "), 110))
	}

	rota, err := s.rotaDaConta(ctx, contaID, tarefaExtracao)
	if err != nil {
		fmt.Fprintf(&b, "\nsem chave da %s: %v\n", rota.nomeDoProvedor(), err)
		return b.String()
	}
	if rota.LLM == nil {
		return b.String() + "\nLLM indisponível neste processo\n"
	}
	fmt.Fprintf(&b, "\n--- MODELO DA EXTRAÇÃO: %s (%s) ---\n", rota.Modelo, rota.nomeDoProvedor())
	resp, err := rota.LLM.Completar(ctx, agent.Requisicao{
		Modelo: rota.Modelo, Temperatura: 0,
		Sistema:   promptDeExtracao(campos, nil, false, linhaDeHoje(time.Now(), s.localDaConta(ctx, contaID))),
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: transcricaoParaExtracao(historico)}},
	})
	if err != nil {
		fmt.Fprintf(&b, "\nextração falhou: %v\n", err)
		return b.String()
	}

	fmt.Fprintf(&b, "\n--- RESPOSTA CRUA DO MODELO ---\n%s\n", encurtar(resp.Texto, 1500))

	var ex extracaoFicha
	if err := json.Unmarshal([]byte(jsonDaResposta(resp.Texto)), &ex); err != nil {
		fmt.Fprintf(&b, "\nJSON ILEGÍVEL: %v\n", err)
		return b.String()
	}

	fmt.Fprintf(&b, "\n--- DECISÃO CAMPO A CAMPO ---\n")
	cf := contextoFicha{
		Local:       s.localDaConta(ctx, contaID),
		Transcricao: transcricaoParaExtracao(historico),
		Inicio:      s.inicioDaConversa(ctx, contaID, conv),
	}
	for _, c := range campos {
		item := ex.Campos[c.ID.String()]
		bruto := strings.TrimSpace(item.Valor)
		if bruto == "" {
			fmt.Fprintf(&b, "  %-28q  (o modelo não extraiu — o campo fica como está)\n", c.Name)
			continue
		}
		if cf.Transcricao != "" && !trechoConfere(cf.Transcricao, item.Trecho) {
			fmt.Fprintf(&b, "  %-28q  BARRADO POR FALTA DE PROVA: valor %q, citação %q não existe na conversa\n",
				c.Name, bruto, encurtar(item.Trecho, 60))
			continue
		}
		valor, ok := formatarValorNoContexto(c, bruto, cf)
		if !ok {
			fmt.Fprintf(&b, "  %-28q  PULADO: modelo disse %q, que não vira %s válido (ou data impossível)\n",
				c.Name, bruto, tipoCanonicoCampo(c.FieldType))
			continue
		}
		if c.ExternalID != nil && temValor(jaNoCard[*c.ExternalID]) {
			fmt.Fprintf(&b, "  %-28q  MANTIDO: o card já tem %q — a IA extraiu %q e não sobrescreve\n",
				c.Name, strings.Join(jaNoCard[*c.ExternalID], " | "), bruto)
			continue
		}
		fmt.Fprintf(&b, "  %-28q  GRAVARIA: %q → Kommo %v   [prova: %q]\n",
			c.Name, bruto, valor, encurtar(item.Trecho, 50))
	}
	return b.String()
}

// ConversasSemEtapa lista as conversas com card vinculado mas sem funil/etapa —
// o passivo criado pela ingestão da v2 antes de passarmos a gravá-los.
func ConversasSemEtapa(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID, teto int) ([]uuid.UUID, []int64, error) {
	rows, err := db.Query(ctx, `
		SELECT id, external_lead_id FROM conversations
		WHERE account_id = $1 AND external_lead_id IS NOT NULL
		  AND (coalesce(funnel,'') = '' OR coalesce(stage,'') = '')
		ORDER BY last_message_at DESC NULLS LAST
		LIMIT $2`, conta, teto)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	var leads []int64
	for rows.Next() {
		var id uuid.UUID
		var lead int64
		if err := rows.Scan(&id, &lead); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		leads = append(leads, lead)
	}
	return ids, leads, rows.Err()
}

// PreencherEtapaDaConversa descobre a etapa do card no CRM e grava na conversa.
// Devolve os nomes gravados. Não toca no CRM: só LÊ o card e escreve no espelho.
func (s *Servidor) PreencherEtapaDaConversa(ctx context.Context, contaID, conversaID uuid.UUID, leadExterno int64, gravar bool) (funil, etapa string, ok bool) {
	kc, err := s.clienteKommo(ctx, contaID)
	if err != nil {
		return "", "", false
	}
	funil, etapa, ok = s.EtapaDoCard(ctx, contaID, kc, leadExterno)
	if !ok || !gravar {
		return funil, etapa, ok
	}
	if err := s.gravarEtapa(ctx, movidoPeloKommo, dbv1.AtualizarEtapaConversaV1Params{
		ID: conversaID, AccountID: contaID, Funnel: funil, Stage: etapa,
	}); err != nil {
		return funil, etapa, false
	}
	return funil, etapa, true
}

// RelatoLote resume o que o lote fez numa conta.
type RelatoLote struct {
	Conta               string
	Tentadas, OK, Falha int
}

func (r RelatoLote) String() string {
	return fmt.Sprintf("%-28s tentadas=%d ok=%d falha=%d", r.Conta, r.Tentadas, r.OK, r.Falha)
}
