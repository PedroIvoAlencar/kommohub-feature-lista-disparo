package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A execução da URL de automação. TriggerAutomationWebhook valida o corpo,
// grava o evento em webhook_events e responde; daqui para baixo é o trabalho:
// achar a conversa de cada lead do corpo e rodar a regra sobre ela pelo mesmo
// miolo dos outros gatilhos (dispararRegra), com run no histórico.
//
// Toda ação de automação age sobre uma conversa. Por isso o disparo exige que
// o corpo identifique o lead, e por isso ele nunca cria conversa nem card: um
// lead que não conversou por um canal conectado não tem sobre o que agir, e
// abrir card a partir de um webhook do próprio Kommo seria fabricar a cópia
// que a regra do card mais antigo existe para evitar.

// alvoDoDisparo é um lead sobre quem a regra vai agir, como o chamador o
// identificou. Mais de um campo pode vir; a busca segue a ordem dos campos.
type alvoDoDisparo struct {
	ConversaID uuid.UUID
	Telefone   string // só dígitos, com código do país
	LeadID     int64  // id do lead no Kommo
}

// rotulo é como o alvo aparece no histórico quando não há conversa para dar o
// nome do lead.
func (a alvoDoDisparo) rotulo() string {
	switch {
	case a.Telefone != "":
		return "+" + a.Telefone
	case a.LeadID != 0:
		return "lead " + strconv.FormatInt(a.LeadID, 10) + " do Kommo"
	default:
		return "conversa " + a.ConversaID.String()
	}
}

// maxAlvosPorDisparo é o teto de leads num corpo só. O Kommo junta os leads de
// uma movimentação em lote num POST, mas a própria API dele pagina em 250 —
// um corpo maior que isso não é do Pipeline Digital.
const maxAlvosPorDisparo = 250

// erroDoDisparo é o 422 do corpo que não serve: a mensagem vai para quem
// configurou a chamada no Salesbot ou no Pipeline Digital.
func erroDoDisparo(code, msg string) error {
	return &transport.ErroAPI{Status: http.StatusUnprocessableEntity, Code: code, Msg: msg}
}

// alvosDoDisparo lê do corpo sobre quem a regra age, na ordem do contrato: os
// campos no corpo; os mesmos campos dentro de data (o widget_request do
// Salesbot põe ali o que foi configurado); e o corpo padrão de webhook do
// Kommo, que é o que o Pipeline Digital manda, com um alvo por lead.
func alvosDoDisparo(entrada *gen.AutomationWebhookPayload) ([]alvoDoDisparo, error) {
	if entrada == nil {
		return nil, errSemAlvo()
	}

	campos := map[string]any{}
	if entrada.ConversationID != nil {
		campos["conversation_id"] = entrada.ConversationID.String()
	}
	if entrada.Phone != nil {
		campos["phone"] = *entrada.Phone
	}
	if entrada.LeadID != nil {
		campos["lead_id"] = *entrada.LeadID
	}
	for _, fonte := range []map[string]any{campos, entrada.Data} {
		alvo, achou, err := alvoDosCampos(fonte)
		if err != nil {
			return nil, err
		}
		if achou {
			return []alvoDoDisparo{alvo}, nil
		}
	}

	leads := leadsDoCorpoDoKommo(entrada.AdditionalProperties)
	if len(leads) > maxAlvosPorDisparo {
		return nil, erroDoDisparo("disparo_com_leads_demais", fmt.Sprintf(
			"O corpo traz %d leads, e o limite é %d por chamada. Divida o lote em chamadas menores.",
			len(leads), maxAlvosPorDisparo))
	}
	if len(leads) > 0 {
		alvos := make([]alvoDoDisparo, len(leads))
		for i, id := range leads {
			alvos[i] = alvoDoDisparo{LeadID: id}
		}
		return alvos, nil
	}
	return nil, errSemAlvo()
}

func errSemAlvo() error {
	return erroDoDisparo("disparo_sem_alvo",
		"Diga sobre quem a automação age: mande no corpo conversation_id, phone (E.164, como +5511999990000) "+
			"ou lead_id (o número do lead no Kommo — no Salesbot, {{lead.id}}), soltos ou dentro de data.")
}

// alvoDosCampos lê conversation_id, phone e lead_id de um objeto. Campo vazio
// conta como ausente; campo com valor que não serve é erro, porque o chamador
// quis identificar alguém e errou — seguir para outra forma esconderia isso.
func alvoDosCampos(campos map[string]any) (alvoDoDisparo, bool, error) {
	var alvo alvoDoDisparo
	achou := false

	if bruto := textoDoIdentificador(campos["conversation_id"]); bruto != "" {
		id, err := uuid.Parse(bruto)
		if err != nil {
			return alvo, false, erroDoDisparo("conversation_id_invalido", fmt.Sprintf(
				"conversation_id precisa ser o id de uma conversa do KommoHub, um UUID (recebido: %q).", bruto))
		}
		alvo.ConversaID, achou = id, true
	}
	if bruto := textoDoIdentificador(campos["phone"]); bruto != "" {
		digitos := somenteDigitos(bruto)
		// E.164 vai de 10 a 15 dígitos com o código do país; abaixo disso o
		// número chegou sem DDI ou sem DDD, e a busca acharia o lead errado ou
		// nenhum.
		if len(digitos) < 10 || len(digitos) > 15 {
			return alvo, false, erroDoDisparo("telefone_invalido", fmt.Sprintf(
				"phone precisa estar em E.164, com código do país e DDD: +5511999990000 (recebido: %q).", bruto))
		}
		alvo.Telefone, achou = digitos, true
	}
	if bruto := textoDoIdentificador(campos["lead_id"]); bruto != "" {
		id, err := strconv.ParseInt(bruto, 10, 64)
		if err != nil || id <= 0 {
			return alvo, false, erroDoDisparo("lead_id_invalido", fmt.Sprintf(
				"lead_id precisa ser o número do lead no Kommo (recebido: %q). No Salesbot, use {{lead.id}}.", bruto))
		}
		alvo.LeadID, achou = id, true
	}
	return alvo, achou, nil
}

// textoDoIdentificador aceita o que um JSON livre pode trazer num identificador: texto,
// ou número — o lead_id sai sem aspas de quem monta o corpo à mão.
func textoDoIdentificador(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

// leadsDoCorpoDoKommo junta os ids de lead do corpo padrão de webhook do
// Kommo, de qualquer seção — o Pipeline Digital manda status, add, mail_in,
// chat, call_in, site_visit —, sem repetir. leads[delete] fica de fora: não há
// o que fazer por um card apagado.
//
// A ordem é estável (seções e índices ordenados) porque a posição do lead vira
// parte da chave de idempotência do envio: reprocessar o mesmo evento precisa
// dar a mesma chave ao mesmo lead.
func leadsDoCorpoDoKommo(corpo map[string]any) []int64 {
	if len(corpo) == 0 {
		return nil
	}
	payload := gen.WebhookPayload(corpo)

	secoes := map[string]bool{}
	for chave := range payload {
		if resto, ok := strings.CutPrefix(chave, "leads["); ok {
			if secao, _, ok := strings.Cut(resto, "]"); ok {
				secoes[secao] = true
			}
		}
	}
	if aninhado, ok := payload["leads"].(map[string]any); ok {
		for secao := range aninhado {
			secoes[secao] = true
		}
	}
	delete(secoes, "delete")

	nomes := make([]string, 0, len(secoes))
	for secao := range secoes {
		nomes = append(nomes, secao)
	}
	sort.Strings(nomes)

	var ids []int64
	vistos := map[int64]bool{}
	for _, secao := range nomes {
		porIndice := leadsDaSecao(payload, secao)
		indices := make([]string, 0, len(porIndice))
		for i := range porIndice {
			indices = append(indices, i)
		}
		sort.Strings(indices)
		for _, i := range indices {
			id := inteiroDe(porIndice[i]["id"])
			if id <= 0 || vistos[id] {
				continue
			}
			vistos[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// envelopeDoDisparo é o que TriggerAutomationWebhook grava em webhook_events.
type envelopeDoDisparo struct {
	RegraID uuid.UUID                     `json:"rule_id"`
	Entrada *gen.AutomationWebhookPayload `json:"input,omitempty"`
}

// vagasDeDisparo limita quantos disparos executam ao mesmo tempo. Um lote
// movido de etapa no Kommo chega como dezenas de POSTs no mesmo segundo, e
// cada execução fala com o CRM, com a IA e com o banco.
var vagasDeDisparo = make(chan struct{}, 4)

// prazoPorAlvo é o teto de uma execução sobre um lead: as ações mais lentas
// são a mensagem gerada pela IA e as idas ao Kommo atrás do limitador de
// requisições da conta.
const prazoPorAlvo = 90 * time.Second

// processarDisparoEmSegundoPlano executa o disparo sem segurar a resposta: o
// Kommo espera 2 segundos e, sem resposta, reenvia — e cada reenvio da URL é
// um disparo novo.
func (s *Servidor) processarDisparoEmSegundoPlano(ctx context.Context, contaID uuid.UUID, eventoID string) {
	ctx = context.WithoutCancel(ctx)
	s.disparosEmVoo.Add(1)
	go func() {
		defer s.disparosEmVoo.Done()
		vagasDeDisparo <- struct{}{}
		defer func() { <-vagasDeDisparo }()
		if err := s.ProcessarDisparoDeAutomacao(ctx, contaID, eventoID); err != nil {
			// O evento fica com processed = false: retrabalho visível, e a
			// reserva vence sozinha para quem for reprocessá-lo.
			s.log.WarnContext(ctx, "disparo de automação ficou por processar",
				"conta", contaID, "evento", eventoID, "err", err)
		}
	}()
}

// ProcessarDisparoDeAutomacao executa um disparo gravado em webhook_events.
// É idempotente: o evento é reservado antes (TomarDisparoDeAutomacaoV1) e
// marcado como processado no fim, então uma segunda entrega do mesmo evento
// não faz nada. Uma execução interrompida no meio volta a rodar por inteiro
// quando a reserva vence; aí as ações de card são idempotentes por natureza
// (mover para onde já está, tag que já existe), a mensagem ao lead cai na mesma
// linha da fila pela chave do disparo, e a trava de 15 minutos segura a regra
// que já falou com a conversa.
//
// Devolve erro só quando vale tentar de novo (banco fora); falha de ação ou
// lead sem conversa é resultado, e vai para o histórico da regra.
func (s *Servidor) ProcessarDisparoDeAutomacao(ctx context.Context, contaID uuid.UUID, eventoID string) error {
	var bruto json.RawMessage
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		var err error
		bruto, err = dbv1.New(tx).TomarDisparoDeAutomacaoV1(ctx, dbv1.TomarDisparoDeAutomacaoV1Params{
			AccountID: pgUUID(contaID), ExternalID: eventoID,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // já processado, ou outra execução está com ele
	}
	if err != nil {
		return fmt.Errorf("reservando o disparo: %w", err)
	}

	var env envelopeDoDisparo
	if err := json.Unmarshal(bruto, &env); err != nil {
		// Envelope ilegível não melhora na próxima tentativa.
		s.log.WarnContext(ctx, "disparo de automação com envelope ilegível; fechado sem executar",
			"conta", contaID, "evento", eventoID, "err", err)
		return s.fecharDisparo(ctx, contaID, eventoID)
	}

	var regra dbv1.AutomationRule
	err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		var err error
		regra, err = dbv1.New(tx).BuscarAutomacaoV1(ctx, dbv1.BuscarAutomacaoV1Params{ID: env.RegraID, AccountID: contaID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.log.InfoContext(ctx, "disparo de automação de regra apagada; fechado sem executar",
			"conta", contaID, "evento", eventoID, "regra", env.RegraID)
		return s.fecharDisparo(ctx, contaID, eventoID)
	}
	if err != nil {
		return fmt.Errorf("lendo a regra do disparo: %w", err)
	}
	// Quem desativou a regra entre o POST e a execução — ou antes de um
	// reprocessamento — desativou porque não queria que ela rodasse.
	if !regra.Active {
		s.log.InfoContext(ctx, "disparo de automação de regra desativada; fechado sem executar",
			"conta", contaID, "evento", eventoID, "regra", regra.ID)
		return s.fecharDisparo(ctx, contaID, eventoID)
	}

	alvos, err := alvosDoDisparo(env.Entrada)
	if err != nil {
		// O handler valida o mesmo corpo antes de gravar; chegar aqui é evento
		// antigo ou gravado por outro caminho. O motivo vai para o histórico.
		s.registrarRunSemExecucao(ctx, contaID, regra.ID, "", "não executou: "+err.Error(), false)
		return s.fecharDisparo(ctx, contaID, eventoID)
	}

	for i, alvo := range alvos {
		chave := "hook:" + eventoID + ":" + strconv.Itoa(i)
		if err := s.dispararNoAlvo(ctx, contaID, regra, alvo, chave); err != nil {
			return err
		}
	}
	return s.fecharDisparo(ctx, contaID, eventoID)
}

// fecharDisparo marca o evento como processado — a partir daqui, nenhuma
// entrega dele executa nada.
func (s *Servidor) fecharDisparo(ctx context.Context, contaID uuid.UUID, eventoID string) error {
	return postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		return dbv1.New(tx).MarcarEventoProcessadoV1(ctx, dbv1.MarcarEventoProcessadoV1Params{
			AccountID: pgUUID(contaID), Source: "hook", ExternalID: eventoID,
		})
	})
}

// dispararNoAlvo roda a regra sobre a conversa de um lead do corpo. Lead sem
// conversa vira uma linha no histórico com o motivo — é o que o chamador lê
// para saber por que nada aconteceu.
func (s *Servidor) dispararNoAlvo(ctx context.Context, contaID uuid.UUID, regra dbv1.AutomationRule, alvo alvoDoDisparo, chave string) error {
	ctx, cancelar := context.WithTimeout(ctx, prazoPorAlvo)
	defer cancelar()

	conv, motivo, err := s.conversaDoAlvo(ctx, contaID, alvo)
	if err != nil {
		return err
	}
	if motivo != "" {
		s.registrarRunSemExecucao(ctx, contaID, regra.ID, alvo.rotulo(), "não executou: "+motivo, false)
		return nil
	}
	s.dispararRegraPorURL(comChaveDoDisparo(ctx, chave), contaID, conv, regra)
	return nil
}

// dispararRegraPorURL é o AvaliarAutomacoes de uma regra só: a URL escolhe a
// regra no lugar do gatilho, e o resto vale igual — as condições filtram, e a
// trava de 15 minutos segura a regra que já falou com a conversa (o Salesbot
// num laço chamaria a URL a cada passo).
//
// Diferente dos outros gatilhos, o que não executou também vai para o
// histórico: quem chama a URL espera uma execução, e o 202 sozinho não diz
// por que ela não veio.
func (s *Servidor) dispararRegraPorURL(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, r dbv1.AutomationRule) {
	// Sem evento, o contexto é o estado da conversa: etapa e funil gravados
	// (ou lidos do card quando faltam). Condição sobre a mensagem não casa —
	// não houve mensagem.
	ctxAuto := s.montarContextoAutomacao(ctx, contaID, conv, contextoEvento{})
	ctxAuto.Agora = time.Now()

	var leituras leiturasSobDemanda
	conds := condicoesDaRegra(r.Conditions)
	s.completarContexto(ctx, contaID, conv, conds, &ctxAuto, &leituras)
	if !avaliarCondicoes(conds, ctxAuto) {
		s.registrarRunSemExecucao(ctx, contaID, r.ID, conv.Name,
			"não executou: as condições da regra não casaram com esta conversa", true)
		return
	}
	if regraNaoPodeRepetir(acoesDaRegra(r.Actions)) && s.regraDisparouHaPouco(ctx, contaID, r.ID, conv.ID) {
		s.registrarRunSemExecucao(ctx, contaID, r.ID, conv.Name,
			"não executou: esta regra já disparou nesta conversa há menos de 15 minutos — a trava contra mensagem repetida segurou", true)
		return
	}
	s.dispararRegra(ctx, contaID, conv, s.kommoParaAcoes(ctx, contaID, &leituras), r)
}

// registrarRunSemExecucao põe no histórico um disparo que não executou ações.
// ok diz se foi a regra funcionando como pedido (condição, trava) ou algo que
// alguém precisa olhar (lead sem conversa). O contador de execuções não sobe.
func (s *Servidor) registrarRunSemExecucao(ctx context.Context, contaID, regraID uuid.UUID, rotulo, resultado string, ok bool) {
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		return dbv1.New(tx).RegistrarRunAutomacaoV1(ctx, dbv1.RegistrarRunAutomacaoV1Params{
			AccountID: contaID, RuleID: regraID, LeadLabel: rotulo, Result: resultado, Ok: ok,
		})
	})
	if err != nil {
		s.log.WarnContext(ctx, "disparo sem registro no histórico da regra", "regra", regraID, "resultado", resultado, "err", err)
	}
}

// conversaDoAlvo acha a conversa sobre quem a regra age. Devolve o motivo,
// em texto para o histórico, quando não acha; erro só quando o banco falhou.
//
// O banco vem primeiro, na ordem do contrato. Sem conversa local, o Kommo
// ainda pode apontar o card mais antigo do contato: o Salesbot e o Pipeline
// Digital rodam no card onde o lead está, que pode ser uma cópia "Autolead",
// enquanto a conversa fica vinculada ao card original. Pelo telefone, o mesmo
// caminho acha a conversa cujo número ficou gravado em outra grafia.
func (s *Servidor) conversaDoAlvo(ctx context.Context, contaID uuid.UUID, alvo alvoDoDisparo) (dbv1.Conversation, string, error) {
	conv, achou, err := s.conversaLocalDoAlvo(ctx, contaID, alvo)
	if err != nil || achou {
		return conv, "", err
	}

	if alvo.Telefone == "" && alvo.LeadID == 0 {
		return conv, "a conversa " + alvo.ConversaID.String() +
			" não existe nesta conta. Confira o conversation_id enviado, ou mande phone ou lead_id.", nil
	}
	const naoCria = " A automação age sobre conversas e não cria nenhuma: ela roda quando esse lead conversar por um canal conectado aqui."
	semConversa := "nenhuma conversa desta conta com " + alvo.rotulo() + "." + naoCria
	// Conta sem Kommo (clienteKommo devolve nil) não tem card mais antigo a
	// consultar: a busca local era tudo.
	kc, _ := s.clienteKommo(ctx, contaID)
	if kc == nil {
		return conv, semConversa, nil
	}

	// Falha do CRM vira texto do histórico, não erro: repetir o disparo agora
	// não faria o Kommo responder, e o motivo é o que o chamador precisa ler.
	var antigo int64
	falhaNoKommo := ""
	if alvo.Telefone != "" {
		if id, err := account.CardMaisAntigoPorTelefone(ctx, kc, alvo.Telefone); err != nil {
			falhaNoKommo = err.Error()
		} else {
			antigo = id
		}
	}
	if antigo == 0 && alvo.LeadID != 0 {
		if id, err := account.CardMaisAntigo(ctx, kc, alvo.LeadID); err != nil {
			falhaNoKommo = err.Error()
		} else if id != alvo.LeadID {
			antigo = id
		}
	}
	if antigo == 0 {
		if falhaNoKommo != "" {
			return conv, "nenhuma conversa desta conta com " + alvo.rotulo() +
				", e a busca pelo card mais antigo do contato no Kommo falhou (" + falhaNoKommo + ").", nil
		}
		return conv, semConversa, nil
	}

	conv, achou, err = s.conversaLocalDoAlvo(ctx, contaID, alvoDoDisparo{LeadID: antigo})
	if err != nil || achou {
		return conv, "", err
	}
	return conv, "nenhuma conversa desta conta com " + alvo.rotulo() +
		" nem com o card mais antigo do contato (lead " + strconv.FormatInt(antigo, 10) + " do Kommo)." + naoCria, nil
}

// conversaLocalDoAlvo tenta, numa transação só, cada identificador do alvo na
// ordem do contrato, e para no primeiro que achar.
func (s *Servidor) conversaLocalDoAlvo(ctx context.Context, contaID uuid.UUID, alvo alvoDoDisparo) (dbv1.Conversation, bool, error) {
	var conv dbv1.Conversation
	achou := false
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var buscas []func() (dbv1.Conversation, error)
		if alvo.ConversaID != uuid.Nil {
			buscas = append(buscas, func() (dbv1.Conversation, error) {
				return q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: alvo.ConversaID, AccountID: contaID})
			})
		}
		if alvo.Telefone != "" {
			buscas = append(buscas, func() (dbv1.Conversation, error) {
				return buscarConversaPorTelefone(ctx, q, contaID, alvo.Telefone)
			})
		}
		if alvo.LeadID != 0 {
			buscas = append(buscas, func() (dbv1.Conversation, error) {
				return q.BuscarConversaPorLeadExternoV1(ctx, dbv1.BuscarConversaPorLeadExternoV1Params{
					AccountID: contaID, ExternalLeadID: &alvo.LeadID,
				})
			})
		}
		for _, buscar := range buscas {
			c, err := buscar()
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			conv, achou = c, true
			return nil
		}
		return nil
	})
	return conv, achou, err
}

// A chave do disparo viaja no contexto, como o comentário do gatilho: é dado
// desta execução, e só a ação que põe mensagem na fila precisa dela.
type chaveDoDisparo struct{}

func comChaveDoDisparo(ctx context.Context, chave string) context.Context {
	return context.WithValue(ctx, chaveDoDisparo{}, chave)
}

func chaveDoDisparoNoContexto(ctx context.Context) (string, bool) {
	k, ok := ctx.Value(chaveDoDisparo{}).(string)
	return k, ok && k != ""
}
