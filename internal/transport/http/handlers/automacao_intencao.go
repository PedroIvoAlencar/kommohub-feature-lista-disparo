package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// A condição "intencao": a regra reage ao que o lead ACABOU de dizer.
//
// Existe porque as condições resumo_* dependem de a IA já ter resumido a
// conversa, e o resumo é sob demanda desde que o scheduler saiu do ar. Numa
// conta que nunca pediu resumo elas não casam nunca — uma regra de "avise a
// equipe quando o lead falar em fechar" ficava ativa e muda para sempre, sem
// nada no histórico, porque a condição reprovava antes de qualquer ação.
//
// Aqui o veredito sai da mensagem da rodada. Custa uma chamada curta por
// mensagem avaliada, e só quando alguma regra ativa pergunta.

// modeloDeIntencao é o modelo da classificação. Fixo e pequeno de propósito: a
// pergunta é binária e o volume é uma por mensagem recebida — usar o modelo do
// agente (que pode ser o maior da conta) sairia caro para responder "sim".
const modeloDeIntencao = "gpt-4o-mini"

// tetoDeTokensDaIntencao: a resposta é uma palavra. O teto existe para o caso de
// o modelo resolver explicar-se.
const tetoDeTokensDaIntencao = 5

// tetoDeTokensDaIntencaoHermes: o Qwen do Hermes pode pensar antes de
// responder (<think>…</think>, que o adapter tira). Com 5 tokens o raciocínio
// comeria a resposta e a condição nunca casaria.
const tetoDeTokensDaIntencaoHermes = 512

// classificarIntencoes pergunta à IA, para cada intenção pedida, se a mensagem a
// expressa. Devolve o mapa para o contexto da avaliação.
//
// Falha NUNCA vira "não expressa": a chave fica de fora do mapa, e
// comparaIntencao trata ausência como não-casa nos dois operadores. Uma conta
// sem chave da OpenAI não pode ver "intenção diferente de fechamento" disparar
// em toda mensagem.
func (s *Servidor) classificarIntencoes(ctx context.Context, contaID uuid.UUID, mensagem string, pedidas []string) map[string]bool {
	if len(pedidas) == 0 {
		return nil
	}
	mensagem = strings.TrimSpace(mensagem)
	if mensagem == "" {
		return nil // sem texto não há o que classificar (áudio sem transcrição, mídia)
	}
	if s.credenciais == nil {
		return nil
	}
	rota, err := s.rotaDaConta(ctx, contaID, tarefaIntencao)
	if err != nil {
		if !errors.Is(err, agent.ErrSemChave) {
			s.log.WarnContext(ctx, "não li a chave da "+rota.nomeDoProvedor()+" para classificar intenção", "conta", contaID, "err", err)
			return nil
		}
		s.log.InfoContext(ctx, "regra de intenção sem chave da "+rota.nomeDoProvedor()+"; a condição não vai casar",
			"conta", contaID, "intencoes", pedidas)
		return nil
	}

	out := make(map[string]bool, len(pedidas))
	teto := tetoDeTokensDaIntencao
	if rota.Provedor == agent.ProvedorHermes {
		teto = tetoDeTokensDaIntencaoHermes
	}
	for _, intencao := range pedidas {
		resp, err := s.pedirTexto(ctx, rota,
			promptDeIntencao(intencao), mensagem, teto, "intencao")
		if err != nil {
			s.log.WarnContext(ctx, "classificação de intenção falhou; a condição não vai casar",
				"conta", contaID, "intencao", intencao, "err", err)
			continue
		}
		out[intencao] = respostaEhSim(resp)
	}
	return out
}

// promptDeIntencao monta a pergunta. O modelo recebe a intenção que a REGRA
// descreveu — não uma lista fechada nossa — porque cada negócio chama a mesma
// coisa por um nome: "fechamento de venda" numa loja é "quer contratar" num
// serviço.
func promptDeIntencao(intencao string) string {
	return "Você classifica mensagens de clientes no WhatsApp.\n\n" +
		"A mensagem do cliente expressa esta intenção: \"" + intencao + "\"?\n\n" +
		"Responda APENAS com SIM ou NAO, sem pontuação e sem explicar.\n" +
		"Considere só o que a mensagem diz. Na dúvida, responda NAO — " +
		"um alarme falso custa mais do que um alarme a menos."
}

// respostaEhSim lê o veredito tolerando o que os modelos costumam acrescentar:
// pontuação, acento e uma frase inteira quando ignoram a instrução.
func respostaEhSim(r string) bool {
	r = strings.ToLower(strings.TrimSpace(r))
	r = strings.Trim(r, ".!,;:\"'`*")
	return r == "sim" || strings.HasPrefix(r, "sim ")
}

// intencoesPendentes tira da lista o que já foi classificado nesta avaliação.
// Sem isso, a segunda regra que pergunta a mesma coisa paga a mesma chamada.
func intencoesPendentes(pedidas []string, jaFeitas map[string]bool) []string {
	var faltam []string
	for _, i := range pedidas {
		if _, ok := jaFeitas[i]; !ok {
			faltam = append(faltam, i)
		}
	}
	return faltam
}

// somenteDigitos limpa o telefone que veio digitado na regra. O painel aceita
// "(83) 99942-3020" e o provedor quer dígitos — recusar o número por causa do
// parêntese seria transformar um erro de digitação em alerta que nunca sai.
func somenteDigitos(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
