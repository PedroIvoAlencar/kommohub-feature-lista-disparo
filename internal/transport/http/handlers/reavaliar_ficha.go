package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// Reavaliação de ficha: o LLM relê a conversa e reextrai os campos com
// preenchimento por IA ligado (ai_fill_enabled), sem responder ao lead. Na
// variante com etapa, também propõe a etapa do funil. Toda escrita vai para o
// card mais antigo do telefone — a mesma regra de todas as ações de card.

// extracaoFicha é o JSON que pedimos ao modelo.
type extracaoFicha struct {
	Campos map[string]valorExtraido `json:"campos"`
	Etapa  string                   `json:"etapa_id,omitempty"`
}

// valorExtraido é o valor de um campo COM a prova: o trecho literal da conversa
// que o justifica.
//
// A prova existe porque o modelo inventava com naturalidade — gravou "Google"
// como origem numa conversa que nunca fala em Google, e uma data de agendamento
// de um ano que não aparece em lugar nenhum. Pedir a citação e CONFERIR se ela
// existe mesmo no histórico transfere a decisão do "o modelo afirmou" para o
// "está escrito ali" — e a conferência é nossa, não dele.
type valorExtraido struct {
	Valor  string `json:"valor"`
	Trecho string `json:"trecho"`
}

// UnmarshalJSON aceita as duas formas: o objeto {valor,trecho} que pedimos hoje
// e a string solta do contrato antigo. Sem isto, um modelo que responda no
// formato velho derrubaria a extração inteira em vez de perder só a prova.
func (v *valorExtraido) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v.Valor, v.Trecho = s, ""
		return nil
	}
	var obj struct {
		Valor  string `json:"valor"`
		Trecho string `json:"trecho"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	v.Valor, v.Trecho = obj.Valor, obj.Trecho
	return nil
}

// modeloDeExtracao é o modelo da reavaliação de ficha. Diferente do
// modeloDeTarefas (mini, para resumo/digest em volume), aqui a acurácia importa
// — o valor extraído vira dado do lead no Kommo. gpt-4o acerta muito mais os
// campos que o mini deixava vazios ou errados.
const modeloDeExtracao = "gpt-4o"

// orcamentoDaExtracao é o tempo total que UM lead pode consumir falando com o
// modelo, tentativas incluídas. Quatro minutos porque a chamada não é stream (a
// resposta chega inteira de uma vez) e o adaptador tenta até três vezes; menos
// que isso e a repetição não caberia.
const orcamentoDaExtracao = 4 * time.Minute

// etapaLiberada é uma etapa que o operador autorizou a IA a mover o card, com a
// observação que descreve QUANDO mover — o critério que o modelo lê.
type etapaLiberada struct {
	ID         uuid.UUID
	Nome       string
	Nota       string
	ExternalID *int64
	FunilNome  string
	Sort       int32
}

// etapasPermitidasMover lê da tool mover_card do agente as etapas que a IA pode
// mover o card (id → observação). Vazio = a IA NÃO move — o freio do
// "bagunçando o CRM": sem liberação explícita, nenhuma movimentação acontece.
func etapasPermitidasMover(a dbv1.AiAgent) map[uuid.UUID]string {
	out := map[uuid.UUID]string{}
	for _, t := range ferramentasDoAgente(a.Tools) {
		if t.Name != "mover_card" {
			continue
		}
		for _, e := range t.AllowedStages {
			nota := ""
			if e.Note != nil {
				nota = *e.Note
			}
			out[e.StageID] = nota
		}
	}
	return out
}

// etapasLiberadasDaConta cruza as etapas liberadas na config com as etapas reais
// (para pegar nome e external_id). É a lista que vai ao prompt e a que autoriza o
// movimento.
func (s *Servidor) etapasLiberadasDaConta(ctx context.Context, contaID uuid.UUID) []etapaLiberada {
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return nil
	}
	permitidas := etapasPermitidasMover(agente)
	if len(permitidas) == 0 {
		return nil
	}
	// O nome do funil de cada etapa vem junto porque aplicarEtapaExtraida precisa
	// dele para recusar mover o card para o funil errado (a mesma regra que
	// ferramentaMoverCard já aplica na conversa) — sem isto, uma etapa liberada
	// por engano no funil de testes deixava a reavaliação diária arrastar leads
	// de verdade para lá.
	funis, _ := s.q().ListarFunisV1(ctx, contaID)
	nomeDoFunil := map[uuid.UUID]string{}
	for _, f := range funis {
		nomeDoFunil[f.ID] = f.Name
	}
	todas, _ := s.q().ListarTodasEtapasV1(ctx, contaID)
	var out []etapaLiberada
	for i := range todas {
		if nota, ok := permitidas[todas[i].ID]; ok {
			out = append(out, etapaLiberada{
				ID: todas[i].ID, Nome: todas[i].Name, Nota: nota, ExternalID: todas[i].ExternalID,
				FunilNome: nomeDoFunil[todas[i].PipelineID], Sort: todas[i].Sort,
			})
		}
	}
	return out
}

func (s *Servidor) reavaliarFicha(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, kc account.KommoClient, comEtapa bool) (string, bool) {
	// A ficha é revisada tenha atendido a IA ou um humano: o que importa é o que
	// a CONVERSA diz, e a conversa é a mesma. O trabalho manual do atendente é
	// protegido de outro jeito, mais preciso que bloquear a conversa inteira —
	// campo que já tem valor não é sobrescrito (ver planoRespeitandoOPreenchido).
	campos, err := s.q().ListarCamposAiFillV1(ctx, contaID)
	if err != nil {
		return "falha ao listar os campos de IA: " + err.Error(), false
	}
	if len(campos) == 0 && !comEtapa {
		return "nenhum campo com preenchimento por IA ligado", true
	}

	// O provedor é o que a conta escolheu para o agente; o modelo é o de
	// extração dele (ver modeloDaTarefa).
	rota, err := s.rotaDaConta(ctx, contaID, tarefaExtracao)
	if errors.Is(err, agent.ErrSemChave) {
		return rota.orientacaoSemChave(), false
	}
	if err != nil {
		return "falha ao ler a credencial da IA: " + err.Error(), false
	}
	if rota.LLM == nil {
		return "LLM indisponível neste processo", false
	}

	var etapasLib []etapaLiberada
	if comEtapa {
		etapasLib = s.etapasLiberadasDaConta(ctx, contaID)
	}

	local := s.localDaConta(ctx, contaID)
	transcricao := transcricaoParaExtracao(s.historicoParaLLM(ctx, contaID, conv.ID))

	// Orçamento da extração deste lead. O adaptador limita CADA tentativa; quem
	// limita o total é este contexto, e ele precisa caber mais de uma tentativa —
	// senão a repetição que consertou o timeout de 12/08 nunca acontece. Também
	// serve de teto: um lead patológico não pode segurar a passada inteira.
	ctx, encerrar := context.WithTimeout(ctx, orcamentoDaExtracao)
	defer encerrar()

	resposta, err := rota.LLM.Completar(ctx, agent.Requisicao{
		// Extração da ficha PRECISA de acurácia: o valor vai direto para o CRM.
		// O mini (modeloDeTarefas) errava muito e deixava campos em branco — a
		// "imprecisão grande" reclamada. Como a reavaliação agora é diária e só na
		// etapa de entrada (baixo volume), cabe um modelo forte sem estourar custo.
		Modelo:      rota.Modelo,
		Temperatura: 0, // extração pede determinismo, não criatividade
		Sistema:     promptDeExtracao(campos, etapasLib, comEtapa, linhaDeHoje(time.Now(), local)),
		// A conversa vai como TEXTO num único turno, não como histórico de chat.
		// Mandando como histórico, o modelo assumia o papel de atendente e
		// RESPONDIA ao lead ("Entendi, cancelado então…") em vez de extrair — era
		// 28% das reavaliações falhando com "não devolveu JSON legível". O resumo
		// sempre fez assim e nunca teve esse problema.
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: transcricao}},
	})
	if err != nil {
		return "extração falhou: " + err.Error(), false
	}

	var ex extracaoFicha
	if err := json.Unmarshal([]byte(jsonDaResposta(resposta.Texto)), &ex); err != nil {
		return "o modelo não devolveu a extração em JSON legível", false
	}

	// O card é obrigatório só quando a conta TEM Kommo — no CRM nativo a ficha
	// é da conversa, e alvo fica 0.
	alvo, temCard := s.cardAlvo(ctx, conv, kc)
	if kc != nil && !temCard {
		return "conversa sem lead vinculado no Kommo", false
	}

	plano, pulados := planoDePreenchimento(campos, ex.Campos, contextoFicha{
		Local:       local,
		Transcricao: transcricao,
		Inicio:      s.inicioDaConversa(ctx, contaID, conv),
	})

	// O que já está preenchido manda — no card ou na ficha local.
	plano, preservados := s.planoRespeitandoOPreenchido(ctx, kc, alvo, conv, plano)

	preenchidos := 0
	for _, p := range plano {
		if p.ExternoID != 0 && kc != nil && temCard {
			if err := kc.PreencherCampo(ctx, alvo, p.ExternoID, p.Valor); err != nil {
				s.log.WarnContext(ctx, "reavaliação não preencheu campo", "campo", p.Nome, "tipo", p.Tipo, "err", err)
				continue
			}
		}
		// A ficha local recebe SEMPRE: é ela que o painel mostra sem ir ao CRM.
		if err := s.q().SalvarValorCampoV1(ctx, dbv1.SalvarValorCampoV1Params{
			AccountID: contaID, ConversationID: conv.ID, FieldID: p.Campo.ID,
			Value: p.Bruto, FilledBy: "ai",
		}); err != nil {
			s.log.WarnContext(ctx, "reavaliação não gravou campo na ficha local", "campo", p.Nome, "err", err)
			continue
		}
		preenchidos++
	}
	if preenchidos > 0 {
		s.publicarEvento(ctx, contaID, sse.EventoConversaAlterada, conv.ID)
	}

	resultado := fmt.Sprintf("%d campo(s) reextraído(s) na ficha", preenchidos)
	if preservados > 0 {
		resultado += fmt.Sprintf(" (%d já preenchido(s), mantido(s))", preservados)
	}
	if pulados > 0 {
		resultado += fmt.Sprintf(" (%d sem valor gravável)", pulados)
	}
	if comEtapa {
		// O MOVIMENTO continua vedado durante atendimento humano — só o
		// preenchimento da ficha é que passou a valer nos dois casos.
		//
		// Mover é diferente de preencher: dispara salesbot e gatilho do Kommo (o
		// loop mover→mensagem→reavaliar→mover que derrubamos hoje), e o atendente
		// que assumiu pode ter fechado o negócio como ganho ou perdido. Ressuscitar
		// card fechado corrompe o funil do cliente, e o desfazer é manual.
		switch {
		case conv.Human || conv.Paused:
			resultado += ", etapa mantida (conversa em atendimento humano)"
		default:
			// O sort da etapa ATUAL é resolvido aqui, uma vez, e não dentro de
			// aplicarEtapaExtraida — mantém a função pura (sem ida ao banco) e
			// testável sem pool, igual sempre foi. Sem achar a etapa atual (nome
			// não sincronizado, funil desconhecido), etapaAtualSort fica nil e a
			// trava de retrocesso não se aplica — falha aberta, como o resto desta
			// função: não travar o reengajamento por falta de um dado incidental.
			var etapaAtualSort *int32
			if atual, err := s.q().BuscarEtapaPorNomeV1(ctx, dbv1.BuscarEtapaPorNomeV1Params{
				AccountID: contaID, Funil: conv.Funnel, Etapa: conv.Stage,
			}); err == nil {
				etapaAtualSort = &atual.Sort
			}
			resultado += ", " + s.aplicarEtapaExtraida(ctx, conv, kc, alvo, etapasLib, ex.Etapa, etapaAtualSort)
		}
	}
	return resultado, true
}

// inicioDaConversa é a referência para julgar uma data extraída: quando a
// conversa REALMENTE começou. Usa a primeira mensagem, não conversations.
// created_at — para tudo que veio do v1 a linha nasceu no corte, muito depois
// das mensagens, e a referência errada barrava data legítima.
func (s *Servidor) inicioDaConversa(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) time.Time {
	if t, err := s.q().PrimeiraMensagemDaConversaV1(ctx, dbv1.PrimeiraMensagemDaConversaV1Params{
		ConversationID: conv.ID, AccountID: contaID,
	}); err == nil && t.Valid {
		return t.Time
	}
	return conv.CreatedAt.Time
}

// linhaDeHoje diz ao modelo em que dia ele está.
//
// Sem isto, "amanhã às 16h" virava uma data QUALQUER: o modelo não tem relógio e
// preenche o ano da época em que foi treinado. Foi assim que um agendamento
// pedido em 2026 foi gravado como 20/06/2024 16:00 — hora certa, data inventada.
// O dia da semana vai junto porque o lead marca por ele ("na quinta").
func linhaDeHoje(agora time.Time, local *time.Location) string {
	if local == nil {
		local = time.UTC
	}
	t := agora.In(local)
	dias := []string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
	return fmt.Sprintf("HOJE é %s, %s (horário local da empresa). Resolva \"hoje\", \"amanhã\", \"depois de amanhã\" e dias da semana a partir desta data, sempre no ano corrente.",
		dias[int(t.Weekday())], t.Format("02/01/2006 15:04"))
}

// campoPreenchido é uma escrita já decidida: campo, valor no formato do Kommo.
type campoPreenchido struct {
	Campo      dbv1.CustomField
	ExternoID  int64 // 0 quando o campo é local (CRM nativo)
	Nome, Tipo string
	Valor      any
	Bruto      string // o texto validado — é o que a ficha local guarda
}

// planoRespeitandoOPreenchido tira do plano os campos que JÁ têm valor no card.
//
// É a resposta para "e se o humano preencher à mão?": não há como perguntar ao
// Kommo quem escreveu, então a regra é por ESTADO, não por autor — campo com
// valor é decisão de alguém, e a IA não desfaz decisão de ninguém. Ela preenche
// o que está vazio, que é o trabalho que ninguém fez.
//
// O preço disso é conhecido: valor que muda depois (o lead remarca) não é
// corrigido sozinho — quem remarcou limpa o campo, ou corrige à mão. Preferimos
// esse preço ao contrário, que é a IA apagar o que o atendente combinou por
// telefone e não está escrito na conversa.
//
// Se o CRM não responder, mantém o plano inteiro: perder o preenchimento por uma
// falha de leitura seria pior que o risco de sobrescrever.
func (s *Servidor) planoRespeitandoOPreenchido(ctx context.Context, kc account.KommoClient, alvo int64,
	conv dbv1.Conversation, plano []campoPreenchido,
) (filtrado []campoPreenchido, preservados int) {
	if len(plano) == 0 {
		return plano, 0
	}

	// A ficha LOCAL: o que a IA ou a equipe já gravou aqui vale tanto quanto o
	// card — preenchido não se sobrescreve, em nenhum dos dois mundos.
	locais := map[uuid.UUID]bool{}
	if valores, err := s.valoresLocaisDaConversa(ctx, conv); err == nil {
		for _, v := range valores {
			if strings.TrimSpace(v.Value) != "" {
				locais[v.FieldID] = true
			}
		}
	}

	// O card do Kommo, quando há: falha FECHADA para os campos sincronizados —
	// sem saber o que está lá, os campos DELE saem do plano; os locais seguem,
	// porque a fonte deles respondeu.
	var atuais map[int64][]string
	cardLegivel := false
	if kc != nil && alvo != 0 {
		var err error
		atuais, err = kc.CamposDoLead(ctx, alvo)
		if err != nil {
			s.log.WarnContext(ctx, "não consegui ler a ficha do card; campos sincronizados ficam para a próxima passada",
				"lead", alvo, "err", err)
		} else {
			cardLegivel = true
		}
	}

	for _, p := range plano {
		if locais[p.Campo.ID] {
			preservados++
			continue
		}
		if p.ExternoID != 0 && kc != nil {
			if !cardLegivel {
				preservados++ // falha fechada por fonte
				continue
			}
			if temValor(atuais[p.ExternoID]) {
				preservados++
				continue
			}
		}
		filtrado = append(filtrado, p)
	}
	return filtrado, preservados
}

// valoresLocaisDaConversa lê a ficha local com tolerância a processo sem pool
// (os testes puros do plano montam Servidor sem banco — e aí não há ficha
// local para consultar mesmo).
func (s *Servidor) valoresLocaisDaConversa(ctx context.Context, conv dbv1.Conversation) ([]dbv1.ListarValoresDaConversaV1Row, error) {
	if s.pool == nil || conv.ID == uuid.Nil {
		return nil, nil
	}
	return s.q().ListarValoresDaConversaV1(ctx, dbv1.ListarValoresDaConversaV1Params{
		AccountID: conv.AccountID, ConversationID: conv.ID,
	})
}

// temValor diz se o campo do card está preenchido.
//
// A lista vem de CamposDoLead, que formata para LEITURA HUMANA — e é por isso
// que os artefatos abaixo precisam ser descartados: um campo nulo no Kommo
// chegaria aqui como "<nil>" e seria lido como decisão de alguém, congelando o
// campo para sempre (a IA nunca mais o preencheria). "false" e "0" idem: são o
// vazio de checkbox e de número, não escolha.
func temValor(valores []string) bool {
	vazios := map[string]bool{"": true, "<nil>": true, "null": true, "false": true, "0": true}
	for _, v := range valores {
		if !vazios[strings.ToLower(strings.TrimSpace(v))] {
			return true
		}
	}
	return false
}

// contextoFicha é o que a decisão precisa saber além dos campos: o fuso da conta
// (para datas), a conversa inteira (para conferir a prova) e quando ela começou
// (para descartar data impossível).
type contextoFicha struct {
	Local       *time.Location
	Transcricao string
	Inicio      time.Time
}

// transcricaoParaExtracao embrulha a conversa como DOCUMENTO a ser analisado.
// O enquadramento importa mais do que parece: entregue como histórico de chat, a
// conversa convida o modelo a responder o lead; entregue como texto entre
// marcadores, ela vira material de leitura, e o modelo faz o que o sistema
// pediu — devolver o JSON.
func transcricaoParaExtracao(falas []agent.Fala) string {
	var b strings.Builder
	b.WriteString("Analise a conversa abaixo e devolva APENAS o JSON pedido. ")
	b.WriteString("Não responda ao cliente, não continue o atendimento.\n\n")
	b.WriteString("<conversa>\n")
	for _, f := range falas {
		quem := "LEAD"
		if f.Papel == agent.PapelAgente {
			quem = "ATENDIMENTO"
		}
		texto := strings.TrimSpace(f.Texto)
		if texto == "" {
			continue
		}
		b.WriteString(quem + ": " + texto + "\n")
	}
	b.WriteString("</conversa>\n")
	return b.String()
}

// trechoConfere diz se a citação do modelo existe MESMO na conversa. Compara sem
// caixa, sem acento e com espaços normalizados, porque o modelo reescreve
// pontuação e quebra de linha ao copiar. Citação curta demais não serve de prova
// ("sim" casaria em qualquer conversa).
func trechoConfere(transcricao, trecho string) bool {
	t := normalizarProva(trecho)
	if len([]rune(t)) < 8 {
		return false
	}
	return strings.Contains(normalizarProva(transcricao), t)
}

func normalizarProva(s string) string {
	s = semAcento(strings.ToLower(s))
	var b strings.Builder
	espaco := false
	for _, r := range s {
		letraOuDigito := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if letraOuDigito {
			b.WriteRune(r)
			espaco = false
			continue
		}
		// Pontuação e quebra viram um espaço só: o modelo troca "10:30 hj." por
		// "10:30hj" ao citar, e isso não pode invalidar a prova.
		if !espaco {
			b.WriteRune(' ')
			espaco = true
		}
	}
	return strings.TrimSpace(b.String())
}

// dataPlausivel barra a data que não pode ter saído desta conversa. Uma data
// ANTERIOR ao início do atendimento é certamente invenção — ninguém agenda para
// antes de falar com a loja — e foi assim que um "2023-10-02" apareceu numa
// conversa que nunca citou 2023. A folga de um dia cobre fuso e "hoje" na
// virada; o teto de dois anos corta o ano digitado errado.
func dataPlausivel(t, inicio time.Time) bool {
	if inicio.IsZero() {
		return true // sem referência, não há o que checar
	}
	if t.Before(inicio.AddDate(0, 0, -1)) {
		return false
	}
	return !t.After(inicio.AddDate(2, 0, 0))
}

// planoDePreenchimento decide, SEM tocar em rede, o que vai para o Kommo: para
// cada campo com valor extraído, formata pelo tipo e descarta o que não dá para
// gravar (data ilegível, opção que não existe). Separar a decisão da escrita é o
// que permite testar a regra inteira sem Kommo nem banco — e é onde moravam os
// 400 em massa, quando valor cru ia direto para o PATCH.
//
// Campo sem valor extraído fica de FORA: silêncio do modelo não apaga o que o
// time já preencheu à mão no card.
func planoDePreenchimento(campos []dbv1.CustomField, extraidos map[string]valorExtraido, ctx contextoFicha) (plano []campoPreenchido, pulados int) {
	for _, campo := range campos {
		ex := extraidos[campo.ID.String()]
		bruto := strings.TrimSpace(ex.Valor)
		if bruto == "" {
			continue
		}
		// A prova vem antes do formato: valor sem citação que exista na conversa é
		// invenção, e invenção não entra no CRM de ninguém. Só se exige prova
		// quando há conversa para conferir — sem ela não há como julgar.
		if ctx.Transcricao != "" && !trechoConfere(ctx.Transcricao, ex.Trecho) {
			pulados++
			continue
		}
		valor, ok := formatarValorNoContexto(campo, bruto, ctx)
		if !ok {
			pulados++
			continue
		}
		p := campoPreenchido{Campo: campo, Nome: campo.Name, Tipo: campo.FieldType, Valor: valor, Bruto: bruto}
		if campo.ExternalID != nil {
			p.ExternoID = *campo.ExternalID
		}
		plano = append(plano, p)
	}
	return plano, pulados
}

// aplicarEtapaExtraida move o card quando o modelo propôs uma etapa LIBERADA,
// sincronizada e diferente da atual. Como `etapasLib` já é só o que o operador
// autorizou, uma etapa fora da lista (o modelo alucinou um id) simplesmente não
// casa — é o enforcement: a IA não move para onde não foi liberada.
//
// Duas travas a mais, as duas aprendidas com o Marcio Santos: a reavaliação
// não troca o card de funil (etapa liberada por engano num funil de teste não
// arrasta lead de verdade pra lá) e não retrocede etapa (a releitura da
// conversa 1h após o lead nascer não pode desfazer um avanço que já aconteceu
// — nem por um humano, nem pela própria IA antes). etapaAtualSort vem pronto
// de quem chama (nil quando a etapa atual não foi encontrada) para esta função
// continuar pura, sem ida ao banco.
func (s *Servidor) aplicarEtapaExtraida(ctx context.Context, conv dbv1.Conversation, kc account.KommoClient, alvo int64, etapasLib []etapaLiberada, etapaID string, etapaAtualSort *int32) string {
	id, err := uuid.Parse(strings.TrimSpace(etapaID))
	if err != nil {
		return "etapa mantida"
	}
	for _, e := range etapasLib {
		if e.ID != id {
			continue
		}
		if e.Nome == conv.Stage {
			return "etapa mantida"
		}
		if conv.Funnel != "" && e.FunilNome != "" && !strings.EqualFold(strings.TrimSpace(conv.Funnel), strings.TrimSpace(e.FunilNome)) {
			s.log.InfoContext(ctx, "reavaliação recusou mover: etapa liberada é de outro funil",
				"conversa", conv.ID, "funil_do_card", conv.Funnel, "funil_da_etapa", e.FunilNome)
			return fmt.Sprintf("a etapa %q é do funil %q e este card está no funil %q — a reavaliação só move dentro do mesmo funil",
				e.Nome, e.FunilNome, conv.Funnel)
		}
		if etapaAtualSort != nil && e.Sort < *etapaAtualSort {
			return fmt.Sprintf("etapa %q é anterior à atual (%q) — a reavaliação não retrocede etapa", e.Nome, conv.Stage)
		}
		if e.ExternalID == nil || kc == nil {
			// CRM nativo: o movimento é da conversa — mesmas travas, já aplicadas
			// acima (funil e retrocesso); daqui é só gravar e avisar o painel.
			msg, _ := s.moverConversaLocal(ctx, conv.AccountID, conv, e.ID, true, movidoPelaIA)
			return msg
		}
		if err := kc.MoverCard(ctx, alvo, *e.ExternalID); err != nil {
			s.log.WarnContext(ctx, "reavaliação tentou mover card e falhou",
				"conversa", conv.ID, "lead", alvo, "de", conv.Stage, "para", e.Nome, "err", err)
			return "falha ao mover de etapa: " + err.Error()
		}
		s.log.InfoContext(ctx, "IA moveu card (reavaliação diária)",
			"conversa", conv.ID, "lead", alvo, "de", conv.Stage, "para", e.Nome)
		s.espelharCardMovido(ctx, conv.AccountID, conv, alvo, e.FunilNome, e.Nome, movidoPelaIA)
		return fmt.Sprintf("card movido para %q", e.Nome)
	}
	return "etapa proposta não está liberada para a IA"
}

// formatarValorCampo põe o valor extraído pelo modelo no formato que o Kommo
// exige para o tipo do campo. Devolve (valor, true) quando dá para gravar; (nil,
// false) quando não — e aí o campo é PULADO, para não gerar um PATCH que o Kommo
// recusa. É o que distingue "preencher" de "martelar o CRM com 400".
func formatarValorCampo(campo dbv1.CustomField, bruto string, local *time.Location) (any, bool) {
	return formatarValorNoContexto(campo, bruto, contextoFicha{Local: local})
}

// formatarValorNoContexto é o formatador completo: além do tipo, considera o
// início da conversa (para barrar data impossível). formatarValorCampo é o
// atalho de quem não tem esse contexto.
func formatarValorNoContexto(campo dbv1.CustomField, bruto string, ctx contextoFicha) (any, bool) {
	switch tipoCanonicoCampo(campo.FieldType) {
	case "date", "datetime":
		// O Kommo recusa texto solto num campo de data: exige ISO-8601 com fuso
		// (Y-m-d\TH:i:sP), como diz o próprio 400 InvalidDateFormat. Interpretamos
		// a data no fuso da CONTA — "quinta às 14h" é 14h na loja, não em UTC.
		t, comHora, ok := parseData(bruto, ctx.Local)
		if !ok {
			return nil, false
		}
		if !dataPlausivel(t, ctx.Inicio) {
			return nil, false
		}
		if !comHora {
			t = time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, fusoOuUTC(ctx.Local))
		}
		return t.Format("2006-01-02T15:04:05-07:00"), true
	case "multiselect":
		// Campo de MÚLTIPLA escolha aceita várias opções — e o normal é o lead
		// querer mais de uma ("notebook e placa de vídeo"). Tratá-lo como seleção
		// única gravava no máximo um valor e, quando duas opções casavam,
		// NENHUM (a regra da ambiguidade). Aqui todas as que casam entram.
		if opts := casarOpcoes(campo.Enums, bruto); len(opts) > 0 {
			return opts, true
		}
		return nil, false
	case "select":
		// Seleção única: só uma opção EXISTENTE entra, e na dúvida não grava.
		if opt, ok := casarOpcao(campo.Enums, bruto); ok {
			return opt, true
		}
		return nil, false
	default: // text, number — texto puro serve
		return bruto, true
	}
}

func fusoOuUTC(l *time.Location) *time.Location {
	if l == nil {
		return time.UTC
	}
	return l
}

// casarOpcoes devolve TODAS as opções compatíveis com o texto do modelo, na
// ordem do catálogo. É a versão de multisseleção do casarOpcao: aqui a
// ambiguidade não é problema, é o caso de uso.
func casarOpcoes(raw json.RawMessage, valor string) []string {
	alvo := semAcento(strings.ToLower(strings.TrimSpace(valor)))
	if alvo == "" {
		return nil
	}
	palavrasAlvo := palavrasDe(alvo)

	// Candidata é a opção cujas palavras estão TODAS no texto do modelo.
	type candidata struct {
		valor    string
		palavras map[string]bool
	}
	var cands []candidata
	for _, op := range opcoesDeCampo(raw) {
		norm := semAcento(strings.ToLower(strings.TrimSpace(op.Value)))
		if norm == "" {
			continue
		}
		p := palavrasDe(norm)
		if norm == alvo || (len(p) > 0 && contidoEm(p, palavrasAlvo)) {
			cands = append(cands, candidata{op.Value, p})
		}
	}

	// Entre as candidatas, a MAIS ESPECÍFICA vence: "Notebook Gamer" engole
	// "Notebook" quando o texto diz "notebook gamer". Sem isto o catálogo com
	// prefixo comum devolvia o genérico junto com o específico — e, na seleção
	// única, virava "ambíguo" e não gravava nada.
	var out []string
	for i, c := range cands {
		engolida := false
		for j, outra := range cands {
			if i != j && len(outra.palavras) > len(c.palavras) && contidoEm(c.palavras, outra.palavras) {
				engolida = true
				break
			}
		}
		if !engolida {
			out = append(out, c.valor)
		}
	}
	return out
}

// tipoCanonicoCampo normaliza o field_type para o vocabulário do contrato.
//
// É a lacuna 13 do plano vivendo no dado: o v1 gravou o tipo como RÓTULO em
// português ("Data", "Seleção", "Texto"), e comparar com "date"/"select" nunca
// casava — todo campo caía no default e ia para o Kommo como texto cru. Era por
// isso que campo de data tomava 400 InvalidDateFormat e campo de opção nunca
// preenchia. Compara sem caixa e sem acento, aceitando os dois vocabulários.
func tipoCanonicoCampo(bruto string) string {
	switch semAcento(strings.ToLower(strings.TrimSpace(bruto))) {
	case "number", "numeric", "numero":
		return "number"
	case "select", "selecao":
		return "select"
	case "multiselect", "multiselection", "multisselecao", "multiplaselecao", "multipla selecao", "selecao multipla":
		return "multiselect"
	case "date", "data":
		return "date"
	case "datetime", "date_time", "data e hora", "datahora", "data/hora":
		return "datetime"
	default:
		return "text"
	}
}

// semAcento reduz os acentuados do português ao ASCII, para que "Seleção" e
// "selecao" sejam o mesmo tipo.
func semAcento(s string) string {
	troca := map[rune]rune{
		'á': 'a', 'à': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a',
		'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e',
		'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i',
		'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o',
		'ú': 'u', 'ù': 'u', 'û': 'u', 'ü': 'u',
		'ç': 'c', 'ñ': 'n',
	}
	var b strings.Builder
	for _, r := range s {
		if novo, ok := troca[r]; ok {
			b.WriteRune(novo)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// dataISO devolve a data no formato que o Kommo exige para campo de data:
// ISO-8601 com o deslocamento do fuso (2026-08-10T14:00:00-03:00). Data sem hora
// vira meio-dia no fuso da conta — não meia-noite, que em fuso negativo
// escorregaria para o dia anterior ao converter.
func dataISO(s string, local *time.Location) (string, bool) {
	if local == nil {
		local = time.UTC
	}
	t, comHora, ok := parseData(s, local)
	if !ok {
		return "", false
	}
	if !comHora {
		t = time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, local)
	}
	return t.Format("2006-01-02T15:04:05-07:00"), true
}

// parseData lê as formas mais comuns de data no fuso da conta e diz se veio com
// hora. O prompt pede ISO, mas o modelo às vezes escorrega para o formato BR ou
// solta a hora — aceitamos o leque para não perder o campo por um "/" no lugar
// de "-". A ordem importa: os formatos COM hora vêm primeiro, senão "2026-03-15
// 14:30" casaria com o formato só-data e a hora se perderia.
func parseData(s string, local *time.Location) (t time.Time, comHora, ok bool) {
	if local == nil {
		local = time.UTC
	}
	s = strings.TrimSpace(s)

	// Com fuso explícito: respeita o que veio.
	for _, f := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(f, s); err == nil {
			return t, true, true
		}
	}
	comHoraFmts := []string{
		"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04",
		"02/01/2006 15:04:05", "02/01/2006 15:04", "2/1/2006 15:04",
	}
	for _, f := range comHoraFmts {
		if t, err := time.ParseInLocation(f, s, local); err == nil {
			return t, true, true
		}
	}
	soDataFmts := []string{"2006-01-02", "2006/01/02", "02/01/2006", "2/1/2006", "02-01-2006"}
	for _, f := range soDataFmts {
		if t, err := time.ParseInLocation(f, s, local); err == nil {
			return t, false, true
		}
	}
	return time.Time{}, false, false
}

// casarOpcao acha a opção do select que corresponde ao texto do modelo. O Enums
// do v1 é um array de strings ou de {value} (ver opcoesDeCampo). Casa exato
// (ignorando caixa) primeiro; se não achar, tenta um casamento por conteúdo,
// mas SÓ quando é inequívoco — uma única opção "dentro" do texto (ex.: modelo
// diz "notebook gamer", opção "Notebook") — para nunca gravar a opção errada.
func casarOpcao(raw json.RawMessage, valor string) (string, bool) {
	alvo := semAcento(strings.ToLower(strings.TrimSpace(valor)))
	if alvo == "" {
		return "", false
	}
	ops := opcoesDeCampo(raw)
	for _, op := range ops {
		if semAcento(strings.ToLower(strings.TrimSpace(op.Value))) == alvo {
			return op.Value, true
		}
	}
	// Fallback conservador, por PALAVRAS e não por substring: a opção casa quando
	// todas as palavras dela aparecem no texto do modelo — "manutenção de
	// notebook" casa "Manutenção Notebook", que o casamento por substring perdia
	// por causa do "de" no meio. Comparar palavra inteira também evita o acidente
	// clássico do substring, "Sim" dentro de "assim". Só vale se for a ÚNICA
	// opção compatível: na dúvida não grava, porque opção errada no CRM é pior
	// que campo vazio.
	// Reusa o casamento por palavras distintivas da multisseleção; a diferença da
	// seleção ÚNICA é o veredito: mais de uma servindo, não grava nada.
	if casadas := casarOpcoes(raw, valor); len(casadas) == 1 {
		return casadas[0], true
	}
	return "", false
}

// palavrasDe quebra o texto em palavras significativas (3+ letras), descartando
// as de ligação que casariam com qualquer coisa.
func palavrasDe(s string) map[string]bool {
	// "de/da/do…" casariam com qualquer coisa; siglas curtas de verdade ("TV",
	// "PC") precisam entrar, então o corte é por lista, não por tamanho.
	ligacao := map[string]bool{
		"de": true, "da": true, "do": true, "em": true, "no": true, "na": true,
		"os": true, "as": true, "um": true, "uma": true, "para": true, "com": true,
		"ou": true, "the": true,
	}
	out := map[string]bool{}
	separador := func(r rune) bool {
		letra := r >= 'a' && r <= 'z'
		digito := r >= '0' && r <= '9'
		return !letra && !digito
	}
	for _, p := range strings.FieldsFunc(s, separador) {
		if len(p) >= 2 && !ligacao[p] {
			out[p] = true
		}
	}
	return out
}

func contidoEm(menor, maior map[string]bool) bool {
	for p := range menor {
		if !maior[p] {
			return false
		}
	}
	return true
}

// promptDeExtracao monta a instrução de sistema: os campos (com tipo, instrução
// e opções) e, na variante com etapa, as etapas possíveis. O tipo e as opções no
// prompt são o que fazem o modelo devolver algo gravável — data em ISO, select
// numa das opções — em vez de texto que o Kommo recusa.
func promptDeExtracao(campos []dbv1.CustomField, etapasLib []etapaLiberada, comEtapa bool, hoje string) string {
	var b strings.Builder
	b.WriteString("Você extrai dados estruturados de uma conversa de WhatsApp entre uma empresa e um lead.\n")
	b.WriteString("Responda SOMENTE um JSON no formato {\"campos\": {\"<id>\": {\"valor\": \"<valor>\", \"trecho\": \"<citação>\"}}")
	if comEtapa {
		b.WriteString(", \"etapa_id\": \"<id da etapa>\"")
	}
	b.WriteString("}.\n")
	// A prova é a defesa contra alucinação: sem exigir a citação, o modelo grava
	// origem "Google" numa conversa que nunca cita Google. E a citação é
	// CONFERIDA contra a conversa depois — dizer que existe não basta.
	b.WriteString("REGRA MAIS IMPORTANTE: para cada campo, \"trecho\" deve ser um pedaço COPIADO LITERALMENTE ")
	b.WriteString("da conversa, palavra por palavra, que prove o valor. Não parafraseie, não resuma, não traduza. ")
	b.WriteString("Se você não consegue copiar um trecho que prove o valor, o campo fica FORA do JSON.\n")
	b.WriteString("Preencha os campos que a conversa permita inferir com segurança; ")
	b.WriteString("campo sem informação na conversa fica FORA do JSON — nunca invente nem chute. ")
	b.WriteString("A lista de opções de um campo é o que ele ACEITA, não uma obrigação de escolher: ")
	b.WriteString("se a conversa não diz, deixe o campo de fora.\n")
	b.WriteString("Datas: só extraia data que apareça na conversa. Nunca deduza uma data do nada, ")
	b.WriteString("e nunca use data anterior ao início desta conversa.\n")
	b.WriteString("Datas: devolva SEMPRE no formato AAAA-MM-DD. Campos de opção: devolva EXATAMENTE uma das opções listadas (copie o texto da opção).\n\nCampos:\n")
	for _, c := range campos {
		b.WriteString("- id " + c.ID.String() + ": " + c.Name + " (" + rotuloTipo(c.FieldType) + ")")
		if c.AiFillInstruction != "" {
			b.WriteString(" — " + c.AiFillInstruction)
		}
		// tipoCanonicoCampo aqui pelo mesmo motivo da formatação: com o tipo
		// gravado como "Seleção", a comparação crua falhava e as OPÇÕES nunca
		// chegavam ao modelo — ele respondia texto livre, que depois era
		// descartado por não casar com opção nenhuma. O campo nunca preenchia.
		if t := tipoCanonicoCampo(c.FieldType); t == "select" || t == "multiselect" {
			if ops := opcoesDeCampo(c.Enums); len(ops) > 0 {
				nomes := make([]string, 0, len(ops))
				for _, o := range ops {
					nomes = append(nomes, o.Value)
				}
				b.WriteString(" [opções: " + strings.Join(nomes, "; ") + "]")
			}
		}
		b.WriteString("\n")
	}
	if comEtapa {
		if len(etapasLib) == 0 {
			// Nenhuma etapa liberada: não ofereça movimento nenhum ao modelo.
			b.WriteString("\nNÃO proponha etapa_id: nenhuma etapa está liberada para mover o card.\n")
		} else {
			b.WriteString("\nEtapas para as quais VOCÊ PODE mover o card. Só mova quando o critério for claramente atendido; na dúvida, OMITA etapa_id (é melhor não mover que mover errado):\n")
			for _, e := range etapasLib {
				b.WriteString("- id " + e.ID.String() + ": " + e.Nome)
				if strings.TrimSpace(e.Nota) != "" {
					b.WriteString(" — mova quando: " + e.Nota)
				}
				b.WriteString("\n")
			}
		}
	}
	// A data fecha o prompt, e não abre.
	//
	// Ela mudava a cada minuto na SEGUNDA linha, e o cache de prompt da OpenAI
	// casa o maior prefixo idêntico — com a data ali, o prefixo cacheável eram
	// as ~20 palavras da primeira linha, e todo o resto (campos, etapas,
	// instruções) era cobrado cheio em toda chamada. Esta extração roda no
	// modelo forte, ~17x o preço por token do mini: é onde o cache mais paga.
	//
	// A ordem das linhas não muda o que o modelo entende — a informação
	// continua no mesmo prompt do sistema, e a estrutura de mensagens fica
	// intacta, que é o que já quebrou esta extração uma vez.
	if hoje != "" {
		b.WriteString("\n" + hoje + "\n")
	}
	return b.String()
}

// rotuloTipo dá um nome curto do tipo para o prompt entender o que devolver.
func rotuloTipo(t string) string {
	switch tipoCanonicoCampo(t) {
	case "date":
		return "data AAAA-MM-DD"
	case "datetime":
		return "data e hora AAAA-MM-DD HH:MM"
	case "select", "multiselect":
		return "opção"
	case "number":
		return "número"
	default:
		return "texto"
	}
}

// jsonDaResposta tolera o modelo embrulhar o JSON em cerca de código ou prosa:
// pega do primeiro { ao último }.
func jsonDaResposta(texto string) string {
	inicio := strings.IndexByte(texto, '{')
	fim := strings.LastIndexByte(texto, '}')
	if inicio < 0 || fim <= inicio {
		return texto
	}
	return texto[inicio : fim+1]
}
