package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// Quem responde por cada tarefa de IA de uma conta.
//
// A conta escolhe UM modelo — o do agente — e isso decide o provedor de tudo
// que usa IA nela: a conversa, a mensagem das automações, a ficha, o resumo,
// o digest e a intenção. Não dá para escolher provedor por tarefa, de
// propósito: quem optou pela DeepSeek optou por mandar os dados das conversas
// para ela, e uma tarefa escondida na OpenAI (ou o contrário) desmentiria a
// escolha. A exceção é a transcrição de áudio, que segue a sua própria ordem
// (ver transcrever): o Whisper da ZielHub para quem alcança o Hermes, e a
// OpenAI para o resto, porque a DeepSeek não transcreve.
//
// Quem ficou na OpenAI não passa por nada novo aqui: a coluna da OpenAI da
// tabela são as constantes de sempre, e o caminho do chat direto
// (chamarChatOpenAI) é o mesmo.

// tarefaIA é o tipo de trabalho, que decide o modelo dentro do provedor.
type tarefaIA string

const (
	tarefaConversa tarefaIA = "conversa" // turno, playground, mensagem IA das automações: o modelo do agente
	tarefaExtracao tarefaIA = "extracao" // ficha: precisa de acurácia, o valor vai para o CRM
	tarefaMecanica tarefaIA = "mecanica" // resumo, reauditoria, digest
	tarefaIntencao tarefaIA = "intencao" // SIM/NAO da condição de intenção
)

// Os modelos da DeepSeek por tarefa. A extração fica no modelo maior pela
// mesma razão que a OpenAI usa o gpt-4o ali: o valor vai direto para o CRM, e
// foi a troca para o modelo pequeno que derrubou a precisão da ficha em
// agosto. Provisório até a trilha B da banca medir contra o gabarito humano.
const (
	modeloDeExtracaoDeepSeek = "deepseek-v4-pro"
	modeloDeTarefasDeepSeek  = "deepseek-flash"
)

// modeloDaTarefa é a tabela inteira num lugar só. No Hermes, a ficha fica no
// modelo do agente (acurácia, como acima) e o resto vai para o modelo rápido
// da instalação, quando ela tem um: o modelo local é um só para todas as
// contas, e um resumo não precisa ocupar o grande.
func modeloDaTarefa(p agent.Provedor, t tarefaIA, modeloDoAgente, modeloRapidoHermes string) string {
	deepseek := p == agent.ProvedorDeepSeek
	switch {
	case t == tarefaConversa:
		return modeloDoAgente
	case p == agent.ProvedorHermes:
		if t == tarefaExtracao || modeloRapidoHermes == "" {
			return modeloDoAgente
		}
		return agent.PrefixoHermes + strings.TrimPrefix(modeloRapidoHermes, agent.PrefixoHermes)
	}
	switch t {
	case tarefaExtracao:
		if deepseek {
			return modeloDeExtracaoDeepSeek
		}
		return modeloDeExtracao
	case tarefaIntencao:
		if deepseek {
			return modeloDeTarefasDeepSeek
		}
		return modeloDeIntencao
	default:
		if deepseek {
			return modeloDeTarefasDeepSeek
		}
		return modeloDeTarefas
	}
}

// rotaIA é o que uma tarefa precisa para falar com o modelo.
type rotaIA struct {
	Provedor     agent.Provedor
	Modelo       string
	Chave        string
	DaPlataforma bool
	// LLM é nil quando o processo não tem a fábrica do provedor. Para a
	// OpenAI isso só importa a quem usa o adapter — o chat direto não usa.
	LLM agent.LLM
}

// nomeDoProvedor é como o provedor aparece para quem lê a mensagem.
func (r rotaIA) nomeDoProvedor() string {
	switch r.Provedor {
	case agent.ProvedorDeepSeek:
		return "DeepSeek"
	case agent.ProvedorHermes:
		return "Hermes"
	}
	return "OpenAI"
}

// orientacaoSemChave é a mensagem que o operador lê quando falta a chave: diz
// ONDE resolver, e que chave — "configure a chave da OpenAI" numa conta que
// está na DeepSeek manda consertar a coisa errada.
func (r rotaIA) orientacaoSemChave() string {
	switch r.Provedor {
	case agent.ProvedorDeepSeek:
		return "Configure a chave da DeepSeek desta conta em Configurações › Inteligência artificial, ou volte o agente para um modelo da OpenAI."
	case agent.ProvedorHermes:
		return "Cole a chave do Hermes desta conta em Integrações › Hermes (ou peça à ZielHub a chave da instalação), ou volte o agente para um modelo da OpenAI."
	}
	return "Configure a chave da OpenAI desta conta em Configurações › Inteligência artificial para usar a IA."
}

// motivoSemChave é a linha do log do turno mudo.
func (r rotaIA) motivoSemChave() string {
	return "sem chave de " + r.nomeDoProvedor() + ": nem a conta tem a sua, nem a plataforma tem uma configurada"
}

// rotaDoModelo resolve provedor, chave e cliente para um modelo. Erro que
// casa com agent.ErrSemChave é falta de chave (da conta e da plataforma);
// outro erro é falha de leitura da credencial.
func (s *Servidor) rotaDoModelo(ctx context.Context, contaID uuid.UUID, modelo string) (rotaIA, error) {
	r := rotaIA{Provedor: agent.ProvedorDoModelo(modelo), Modelo: modelo}
	var err error
	if r.Provedor == agent.ProvedorHermes {
		r.Chave, r.DaPlataforma, err = s.chaveHermes(ctx, contaID)
		if err == nil && s.novoLLMHermes != nil {
			r.LLM = s.novoLLMHermes(r.Chave)
		}
		return r, err
	}
	if r.Provedor == agent.ProvedorDeepSeek {
		r.Chave, r.DaPlataforma, err = s.chaveDeepSeek(ctx, contaID)
		if err == nil && s.novoLLMDeepSeek != nil {
			r.LLM = s.novoLLMDeepSeek(r.Chave)
		}
		return r, err
	}
	r.Chave, r.DaPlataforma, err = s.chaveOpenAI(ctx, contaID)
	if err == nil && s.novoLLM != nil {
		r.LLM = s.novoLLM(r.Chave)
	}
	return r, err
}

// rotaDaConta resolve a rota de uma tarefa pelo modelo que a conta escolheu
// para o agente. Conta sem agente fica na OpenAI — é o que ela sempre foi.
func (s *Servidor) rotaDaConta(ctx context.Context, contaID uuid.UUID, t tarefaIA) (rotaIA, error) {
	modeloDoAgente := ""
	if a, err := s.q().BuscarAgenteV1(ctx, contaID); err == nil {
		modeloDoAgente = a.Model
	}
	p := agent.ProvedorDoModelo(modeloDoAgente)
	return s.rotaDoModelo(ctx, contaID, modeloDaTarefa(p, t, modeloDoAgente, s.modeloRapidoHermes))
}

// chaveDeepSeek espelha chaveOpenAI e chaveElevenLabs: a da conta, e na falta
// a da plataforma. Falha de decifra NÃO cai na plataforma — esconderia um
// problema de cifra atrás de uma conta que "funciona", com a cobrança indo
// para a agência.
func (s *Servidor) chaveDeepSeek(ctx context.Context, contaID uuid.UUID) (chave string, daPlataforma bool, err error) {
	if s.credenciais == nil {
		if s.chaveDeepSeekDaPlataforma != "" {
			return s.chaveDeepSeekDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChaveDeepSeek
	}
	chave, err = s.credenciais.DeepSeek(ctx, contaID)
	switch {
	case err == nil && chave != "":
		return chave, false, nil
	case errors.Is(err, credencial.ErrNaoConfigurada) || (err == nil && chave == ""):
		if s.chaveDeepSeekDaPlataforma != "" {
			return s.chaveDeepSeekDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChaveDeepSeek
	default:
		return "", false, err
	}
}

// tetoDoChatDiretoDeepSeek iguala a DeepSeek ao chat direto da OpenAI (30 s,
// ver clientePlayground). O adapter permite três tentativas de um minuto — e
// a intenção roda no meio da avaliação da mensagem, com o lead esperando.
const tetoDoChatDiretoDeepSeek = 30 * time.Second

// tetoDoChatDiretoHermes é o dobro: o modelo local atende todas as contas
// numa GPU só, e um resumo na fila dele demora mais que na DeepSeek.
const tetoDoChatDiretoHermes = 60 * time.Second

// chaveHermes é chaveDeepSeek para o Hermes: a da conta, e na falta a da
// instalação. Mesma regra para a falha de decifra.
func (s *Servidor) chaveHermes(ctx context.Context, contaID uuid.UUID) (chave string, daPlataforma bool, err error) {
	if s.credenciais == nil {
		if s.chaveHermesDaPlataforma != "" {
			return s.chaveHermesDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChaveHermes
	}
	chave, err = s.credenciais.Hermes(ctx, contaID)
	switch {
	case err == nil && chave != "":
		return chave, false, nil
	case errors.Is(err, credencial.ErrNaoConfigurada) || (err == nil && chave == ""):
		// Conta com o Hermes ligado e sem chave: a instalação que gera chaves
		// cria a dela agora — é o caso de quem ligou antes da geração existir,
		// ou de uma geração que falhou ao ligar.
		if s.geradorHermes != nil {
			gerada, errGerar := s.gerarChaveHermes(ctx, contaID, false)
			if errGerar == nil {
				return gerada, false, nil
			}
			if !errors.Is(errGerar, errHermesDesligadoNaConta) {
				s.log.WarnContext(ctx, "chave do Hermes não gerada; tento a da instalação", "conta", contaID, "err", errGerar)
			}
		}
		if s.chaveHermesDaPlataforma != "" {
			return s.chaveHermesDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChaveHermes
	default:
		return "", false, err
	}
}

// completarDireto é o chat direto (resumo, auditoria, digest, intenção,
// playground) para a DeepSeek: pelo adapter, com o teto do chat direto.
func completarDireto(ctx context.Context, r rotaIA, temperatura float64, maxTokens int, sistema string, falas []agent.Fala) (agent.Resposta, error) {
	if r.LLM == nil {
		return agent.Resposta{}, errors.New(r.nomeDoProvedor() + " indisponível neste processo")
	}
	teto := tetoDoChatDiretoDeepSeek
	if r.Provedor == agent.ProvedorHermes {
		teto = tetoDoChatDiretoHermes
	}
	ctx, cancelar := context.WithTimeout(ctx, teto)
	defer cancelar()
	return r.LLM.Completar(ctx, agent.Requisicao{
		Modelo: r.Modelo, Temperatura: temperatura, MaxTokens: maxTokens,
		Sistema: sistema, Historico: falas,
	})
}

// chatDireto é o chat de uma volta, sem ferramentas: playground, resumo,
// auditoria, digest e intenção. A OpenAI segue por chamarChatOpenAI, exatamente
// como antes — é o golden do caminho B que garante isso; a DeepSeek vai pelo
// adapter, que sabe desligar o raciocínio.
func (s *Servidor) chatDireto(ctx context.Context, r rotaIA, temperatura float64, maxTokens int, msgs []chatMsg) (respostaChat, error) {
	// "Não é OpenAI" é a pergunta: "não é DeepSeek" mandaria o resumo de uma
	// conta no Hermes para a OpenAI, com a chave do Hermes.
	if r.Provedor == agent.ProvedorOpenAI {
		return chamarChatOpenAI(ctx, s.openaiBaseURL, r.Chave, r.Modelo, temperatura, maxTokens, msgs)
	}
	var sistema string
	falas := make([]agent.Fala, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "system":
			if sistema == "" {
				sistema = m.Content
				continue
			}
			falas = append(falas, agent.Fala{Papel: agent.PapelSistema, Texto: m.Content})
		case "assistant":
			falas = append(falas, agent.Fala{Papel: agent.PapelAgente, Texto: m.Content})
		default:
			falas = append(falas, agent.Fala{Papel: agent.PapelLead, Texto: m.Content})
		}
	}
	resp, err := completarDireto(ctx, r, temperatura, maxTokens, sistema, falas)
	if err != nil {
		return respostaChat{}, err
	}
	return respostaChat{reply: resp.Texto, tokensIn: resp.Uso.TokensEntrada, tokensOut: resp.Uso.TokensSaida}, nil
}
