package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// O que o agente sabe sobre o lead antes de abrir a boca.
//
// Até aqui o modelo recebia duas linhas de contexto: a data e a origem do
// lead. Nome, etapa do funil, o que já está na ficha, o que falta, o resumo
// da conversa anterior e quem responde pelo lead — nada disso chegava, embora
// tudo estivesse no banco. O resultado não é uma IA que escreve mal: é uma IA
// que pergunta o nome de quem acabou de se apresentar e oferece o que já foi
// orçado. O robô que o cliente percebe é esse.
//
// Tudo vai para o ContextoFinal, NUNCA para o prompt do sistema: o sistema é o
// prefixo que todas as conversas da conta compartilham, e dado por conversa lá
// dentro joga fora o cache da conta inteira (ver agent.Requisicao).

// contextoDoLead é o que se sabe. Campo vazio significa "não sei", e não vira
// linha nenhuma — ver blocoDeContexto.
type contextoDoLead struct {
	Nome        string
	Empresa     string
	Funil       string
	Etapa       string
	Preenchidos []string
	Pendentes   []string
	Responsavel string
	Resumo      string
	// LinksRecebidos é o espelho de saída de Preenchidos: o que o lead JÁ
	// recebeu de nós, do mais antigo para o mais novo. Ver linksJaEnviados.
	LinksRecebidos []string
}

// blocoDeContexto escreve o que o modelo precisa saber, em texto corrido.
//
// Devolve string vazia quando não há nada a dizer. Um esqueleto ("Etapa: ",
// "Responsável: ") seria pior do que silêncio: ensina o modelo a falar de
// campos em branco, e gasta token por nada em toda conversa nova.
func blocoDeContexto(c contextoDoLead) string {
	var linhas []string

	if c.Nome != "" {
		linhas = append(linhas, "Você está falando com "+c.Nome+".")
	}
	if c.Empresa != "" {
		linhas = append(linhas, "Você atende pela "+c.Empresa+".")
	}
	switch {
	case c.Funil != "" && c.Etapa != "":
		linhas = append(linhas, "O lead está na etapa \""+c.Etapa+"\" do funil \""+c.Funil+"\".")
	case c.Etapa != "":
		linhas = append(linhas, "O lead está na etapa \""+c.Etapa+"\".")
	}
	if c.Responsavel != "" {
		// Evita a IA prometer que "alguém" vai chamar sem saber quem — e
		// permite dizer o nome, que é o que uma pessoa faria.
		linhas = append(linhas, "Quem responde por este lead na equipe: "+c.Responsavel+".")
	}
	if len(c.Preenchidos) > 0 {
		// O "já" é o que impede a pergunta repetida: sem ele o modelo lê a
		// ficha como pauta, não como coisa resolvida.
		linhas = append(linhas, "O lead JÁ informou: "+strings.Join(c.Preenchidos, "; ")+
			". Não pergunte de novo o que está aqui.")
	}
	if len(c.Pendentes) > 0 {
		linhas = append(linhas, "Ainda falta descobrir: "+strings.Join(c.Pendentes, "; ")+".")
	}
	if c.Resumo != "" {
		linhas = append(linhas, "Resumo do que já aconteceu nesta conversa: "+c.Resumo)
	}
	if len(c.LinksRecebidos) > 0 {
		// Sem esta linha, a única voz sobre links no turno era a nota do
		// catálogo — consultado à força em todo turno quando a conta liga a
		// consulta obrigatória —, e o modelo reenviava a mesma página a cada
		// pergunta sobre o item: 41% dos links de uma conta eram repetição.
		// O "JÁ" faz aqui o que faz nos campos da ficha. A saída "se pedir de
		// novo" existe porque link que não abriu é motivo legítimo.
		links := c.LinksRecebidos
		if len(links) > tetoDeLinksNoContexto {
			links = links[len(links)-tetoDeLinksNoContexto:]
		}
		linhas = append(linhas, "O lead JÁ recebeu estes links nesta conversa:\n- "+strings.Join(links, "\n- ")+
			"\nNão mande nenhum deles de novo: ao falar desses itens, responda o que foi perguntado sem repetir o endereço. "+
			"Reenvie só se o lead pedir o link outra vez ou disser que não conseguiu abrir. "+
			"Link que não está nesta lista segue a regra normal.")
	}

	if len(linhas) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(linhas, "\n")
}

// marcadorDeIntervalo traduz o tempo desde a fala anterior — e só quando ele
// muda o sentido da conversa.
//
// O histórico descartava created_at, então "vou pensar" de trinta segundos
// atrás e "vou pensar" de três dias atrás chegavam iguais ao modelo, que
// respondia aos dois como se fossem a frase seguinte. É o defeito de ritmo
// mais visível do produto: a IA retoma como se nada tivesse passado.
//
// Carimbar as 40 mensagens custaria 40 marcadores por nada — só a pausa que
// uma pessoa comentaria vira linha.
func marcadorDeIntervalo(minutos int) string {
	switch {
	case minutos < intervaloQueMereceMarcador:
		return ""
	case minutos < 60*24:
		return "[" + plural(minutos/60, "hora", "horas") + " depois]"
	case minutos < 60*24*7:
		return "[" + plural(minutos/(60*24), "dia", "dias") + " depois]"
	default:
		return "[" + plural(minutos/(60*24*7), "semana", "semanas") + " depois]"
	}
}

// intervaloQueMereceMarcador: abaixo de uma hora ainda é a mesma conversa, e
// ninguém comenta "quinze minutos depois" numa troca de mensagens.
const intervaloQueMereceMarcador = 60

func plural(n int, singular, plural string) string {
	if n <= 1 {
		return "1 " + singular
	}
	return itoa(n) + " " + plural
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}

// coletarContextoDoLead lê do banco o que o bloco precisa.
//
// Nenhuma chamada ao CRM aqui: a ficha LOCAL basta, porque gravarCampoNaFicha
// escreve nela sempre, com ou sem Kommo. Ir ao Kommo custaria uma viagem HTTP
// no exato momento em que o lead está esperando resposta.
//
// ate corta o que foi gravado depois de um instante (zero não corta) — ver
// momentoDoTurno. A etapa do funil não tem histórico e fica a atual.
func (s *Servidor) coletarContextoDoLead(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, campos []dbv1.CustomField, ate time.Time) contextoDoLead {
	c := contextoDoLead{
		Nome:    primeiroNomeLegivel(conv.Name),
		Empresa: s.nomeDaConta(ctx, contaID),
		Funil:   conv.Funnel,
		Etapa:   conv.Stage,
	}

	preenchidos := map[uuid.UUID]bool{}
	valores, _ := s.q().ListarValoresDaConversaV1(ctx, dbv1.ListarValoresDaConversaV1Params{
		AccountID: contaID, ConversationID: conv.ID,
	})
	for _, v := range valores {
		if strings.TrimSpace(v.Value) == "" {
			continue
		}
		if depoisDe(v.UpdatedAt, ate) {
			continue // o lead ainda não tinha dito isto
		}
		preenchidos[v.FieldID] = true
		if len(c.Preenchidos) < tetoDeCamposNoContexto {
			c.Preenchidos = append(c.Preenchidos, v.Name+": "+encurtar(v.Value, 80))
		}
	}
	for _, campo := range campos {
		if preenchidos[campo.ID] {
			continue
		}
		if len(c.Pendentes) >= tetoDeCamposNoContexto {
			break
		}
		c.Pendentes = append(c.Pendentes, campo.Name)
	}

	if conv.AssigneeUserID.Valid {
		if u, err := s.q().BuscarUsuarioPorIDV1(ctx, conv.AssigneeUserID.Bytes); err == nil {
			c.Responsavel = primeiroNomeLegivel(u.Name)
		}
	}

	// O resumo é memória episódica pronta: existe desde sempre em summaries e
	// nunca voltava para o turno — servia só ao painel e ao digest do gestor.
	if r, err := s.q().UltimoResumoDaConversaV1(ctx, dbv1.UltimoResumoDaConversaV1Params{
		AccountID: contaID, ConversationID: pgUUID(conv.ID),
	}); err == nil && !depoisDe(r.CreatedAt, ate) {
		c.Resumo = encurtar(resumoParaTexto(r), 400)
	}

	c.LinksRecebidos = s.linksJaEnviados(ctx, contaID, conv.ID, ate)
	return c
}

// linksJaEnviados lê o que o lead recebeu de nós nesta conversa — da TABELA de
// mensagens, não do histórico que vai ao modelo. O histórico é uma janela (40
// mensagens, cada uma cortada em 600 caracteres): o link no fim de uma
// mensagem longa sai truncado dele, e as conversas longas, onde a repetição
// mais acontece, são justamente as que a janela não cobre.
//
// ate corta no instante do momento reencenado pela banca (zero não corta), e
// o corte é estrito, diferente de depoisDe: a resposta gravada naquele
// instante é a que está sendo reencenada, e o link dela não pode aparecer
// como já recebido.
func (s *Servidor) linksJaEnviados(ctx context.Context, contaID, convID uuid.UUID, ate time.Time) []string {
	params := dbv1.ListarCorposEnviadosV1Params{
		ConversationID: convID, AccountID: contaID, Lim: janelaDeLinksEnviados,
	}
	if !ate.IsZero() {
		params.FiltrarAntes = true
		params.Antes = pgtype.Timestamptz{Time: ate, Valid: true}
	}
	corpos, err := s.q().ListarCorposEnviadosV1(ctx, params)
	if err != nil {
		return nil
	}
	return linksDistintos(corpos)
}

// avisarLinkRepetido registra quando a resposta reenvia um link que o lead já
// recebeu — e só registra. Cortar o link do texto deixaria "Link e detalhes: "
// pendurado, e não distingue o reenvio legítimo ("me manda de novo, não
// abriu"). O remédio é o contexto (blocoDeContexto); esta linha é a medida de
// quanto ele funciona, por conta, provedor e modelo.
//
// Chame ANTES de enviar: o envio grava cada bolha primeiro, e depois disso
// todo link da resposta já constaria como recebido. A lista é relida aqui, não
// reaproveitada do pedido, porque um enviar_produto do próprio turno conta.
func (s *Servidor) avisarLinkRepetido(ctx context.Context, contaID, convID uuid.UUID, tarefa string, rota rotaIA, resposta string) {
	if len(agent.ExtrairLinks(resposta)) == 0 {
		return // o caso comum não custa consulta
	}
	repetidos := agent.LinksRepetidos(resposta, s.linksJaEnviados(ctx, contaID, convID, time.Time{}))
	if len(repetidos) == 0 {
		return
	}
	s.log.InfoContext(ctx, "resposta repetiu link que o lead já recebeu",
		"tarefa", tarefa, "conta", contaID, "conversa", convID,
		"provedor", rota.Provedor, "modelo", rota.Modelo, "links", repetidos)
}

// linksDistintos recebe os textos do mais novo para o mais velho (a ordem da
// query) e devolve cada endereço uma vez, na ordem em que foi enviado pela
// primeira vez. Distinto pelo normalizado: "https://www.loja.com/p/" e
// "loja.com/p" são a mesma página para o lead.
func linksDistintos(corposDoMaisNovo []string) []string {
	var out []string
	visto := map[string]bool{}
	for i := len(corposDoMaisNovo) - 1; i >= 0; i-- {
		for _, l := range agent.ExtrairLinks(corposDoMaisNovo[i]) {
			n := agent.NormalizarLink(l)
			if visto[n] {
				continue
			}
			visto[n] = true
			out = append(out, l)
		}
	}
	return out
}

// depoisDe diz se o carimbo é posterior ao corte. Sem corte, nada é posterior.
func depoisDe(carimbo pgtype.Timestamptz, ate time.Time) bool {
	return !ate.IsZero() && carimbo.Valid && carimbo.Time.After(ate)
}

// tetoDeLinksNoContexto: são os mais recentes que ficam — o lead ainda tem os
// de agora à mão na tela, e é deles que o modelo tende a se repetir. Cada link
// custa ~20 tokens em todo turno, duas vezes quando a consulta é forçada.
const tetoDeLinksNoContexto = 15

// janelaDeLinksEnviados: quantas mensagens enviadas olhar para trás. 99% das
// conversas da produção têm menos de 55; a mais longa, mil — e um link de mil
// mensagens atrás o lead já não tem à vista.
const janelaDeLinksEnviados = 200

// tetoDeCamposNoContexto: conta com dezenas de campos personalizados
// despejaria dezenas de linhas em TODO turno. Os primeiros são os que o sort
// do operador diz importar mais.
const tetoDeCamposNoContexto = 8
