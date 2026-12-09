package agent

import (
	"context"
	"strings"
)

// Quem atende a conta: o provedor do modelo de linguagem.
//
// A escolha mora no NOME do modelo, e não numa coluna própria, de propósito:
// ai_agents.model já é o que o painel grava e o que o turno lê, e um provedor
// separado abriria o estado impossível "modelo da OpenAI com provedor
// DeepSeek". O prefixo "deepseek-" é da própria DeepSeek, e nenhum modelo da
// OpenAI começa assim — então toda conta que já existia continua exatamente
// onde estava.

// Provedor identifica a API que responde por um modelo.
type Provedor string

const (
	ProvedorOpenAI   Provedor = "openai"
	ProvedorDeepSeek Provedor = "deepseek"
	// ProvedorHermes são os modelos da própria ZielHub, servidos pelo LiteLLM
	// do ambiente zielhub (o "Hermes" da página de integrações).
	ProvedorHermes Provedor = "hermes"
)

// PrefixoHermes marca um modelo do Hermes no nome gravado. Os apelidos do
// LiteLLM são livres ("qwen3.6-35b"), sem um prefixo da casa como o
// "deepseek-": é o nosso prefixo que separa o provedor — e o adaptador o
// tira antes de chamar o LiteLLM.
const PrefixoHermes = "hermes/"

// ProvedorDoModelo diz qual API atende o modelo. Tudo que não é DeepSeek nem
// Hermes é OpenAI — é o que era antes dos dois existirem.
func ProvedorDoModelo(modelo string) Provedor {
	m := strings.TrimSpace(modelo)
	switch {
	case strings.HasPrefix(m, "deepseek-"):
		return ProvedorDeepSeek
	case strings.HasPrefix(m, PrefixoHermes):
		return ProvedorHermes
	}
	return ProvedorOpenAI
}

// UsaDialetoDeRaciocinio diz se o modelo da OpenAI fala o dialeto dos modelos
// de raciocínio: RECUSA temperature diferente do padrão e usa
// max_completion_tokens no lugar de max_tokens. Mandar do jeito antigo derruba
// a resposta inteira com 400.
//
// A série o sempre foi assim. A família gpt-5 também é — e aparecia no seletor
// (a lista ao vivo da chave deixa passar todo "gpt-") tomando 400 em todo
// turno. O gpt-5-chat é a exceção: é o modelo de conversa sem raciocínio, que
// aceita temperature como os GPT-4.
//
// Era uma função duplicada no adapter e no playground; duas cópias de uma regra
// de protocolo divergem na primeira família nova.
func UsaDialetoDeRaciocinio(modelo string) bool {
	m := strings.TrimSpace(modelo)
	switch {
	case strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"), strings.HasPrefix(m, "o5"):
		return true
	case strings.HasPrefix(m, "gpt-5"):
		return !strings.Contains(m, "-chat")
	default:
		return false
	}
}

// erroDeChave é o "sem chave" de um provedor que não a OpenAI. Continua sendo
// ErrSemChave para quem pergunta com errors.Is — todo chamador que já trata a
// falta de chave (pular o turno, orientar no painel) segue funcionando — mas a
// mensagem diz de QUAL chave se trata. "Configure a chave da OpenAI" para uma
// conta na DeepSeek manda o cliente consertar a coisa errada.
type erroDeChave struct{ msg string }

func (e erroDeChave) Error() string      { return e.msg }
func (e erroDeChave) Is(alvo error) bool { return alvo == ErrSemChave }

var (
	// ErrSemChaveDeepSeek: nem a conta tem a sua, nem a plataforma tem uma.
	ErrSemChaveDeepSeek error = erroDeChave{"conta sem chave da DeepSeek configurada"}
	// ErrChaveDeepSeekRecusada: a DeepSeek respondeu 401/403 à chave usada.
	ErrChaveDeepSeekRecusada error = erroDeChave{"a DeepSeek recusou a chave desta conta"}
	// ErrSemChaveHermes: nem a conta tem chave do Hermes, nem a instalação.
	ErrSemChaveHermes error = erroDeChave{"conta sem chave do Hermes configurada"}
	// ErrChaveHermesRecusada: o LiteLLM do Hermes respondeu 401/403 à chave.
	ErrChaveHermesRecusada error = erroDeChave{"o Hermes recusou a chave desta conta"}
)

// GeradorDeChaves cria e apaga as chaves virtuais das contas no LiteLLM do
// Hermes. Com ele, cada conta que liga o Hermes ganha uma chave só dela, sem
// ninguém colar nada — e o LiteLLM mede o consumo de cada cliente à parte.
type GeradorDeChaves interface {
	// GerarChave cria uma chave que só chama modelos (nunca administra o
	// LiteLLM), com o apelido dado.
	GerarChave(ctx context.Context, apelido string, metadados map[string]string) (string, error)
	// ApagarChave apaga a chave do apelido. Apelido sem chave não é erro.
	ApagarChave(ctx context.Context, apelido string) error
}
