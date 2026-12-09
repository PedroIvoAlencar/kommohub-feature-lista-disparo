package agent

import (
	"errors"
	"testing"
)

func TestProvedorDoModelo(t *testing.T) {
	casos := map[string]Provedor{
		"deepseek-flash":     ProvedorDeepSeek,
		"deepseek-v4-pro":    ProvedorDeepSeek,
		"gpt-4o-mini":        ProvedorOpenAI,
		"o3":                 ProvedorOpenAI,
		"":                   ProvedorOpenAI, // agente sem modelo gravado: o de sempre
		"meu-deepseek":       ProvedorOpenAI, // só o prefixo conta
		"hermes/qwen3.6-35b": ProvedorHermes,
		"hermes/deepseek-r1": ProvedorHermes, // o prefixo da casa vem antes do apelido
		"hermes-3":           ProvedorOpenAI, // sem a barra, não é nosso prefixo
	}
	for modelo, esperado := range casos {
		if veio := ProvedorDoModelo(modelo); veio != esperado {
			t.Errorf("ProvedorDoModelo(%q) = %q, queria %q", modelo, veio, esperado)
		}
	}
}

func TestDialetoDeRaciocinio(t *testing.T) {
	casos := map[string]bool{
		"o1": true, "o1-mini": true, "o3": true, "o3-mini": true, "o4-mini": true,
		"gpt-5": true, "gpt-5-mini": true, "gpt-5.4-mini": true, "gpt-5.6-luna": true, "gpt-5.5": true,
		"gpt-5-chat-latest": false, // o de conversa, sem raciocínio: aceita temperature
		"gpt-4o":            false, "gpt-4o-mini": false, "gpt-4.1": false, "chatgpt-4o-latest": false,
		"deepseek-flash": false,
	}
	for modelo, esperado := range casos {
		if veio := UsaDialetoDeRaciocinio(modelo); veio != esperado {
			t.Errorf("UsaDialetoDeRaciocinio(%q) = %v, queria %v", modelo, veio, esperado)
		}
	}
}

// Quem já trata "sem chave" continua tratando — e a mensagem nomeia a DeepSeek.
func TestErrosDeChaveDaDeepSeekSaoSemChave(t *testing.T) {
	for _, err := range []error{ErrSemChaveDeepSeek, ErrChaveDeepSeekRecusada} {
		if !errors.Is(err, ErrSemChave) {
			t.Errorf("%v deveria casar com ErrSemChave", err)
		}
		if errors.Is(ErrSemChave, err) {
			t.Errorf("ErrSemChave (da OpenAI) não pode casar com %v", err)
		}
	}
	if errors.Is(ErrSemChaveDeepSeek, ErrChaveDeepSeekRecusada) {
		t.Error("sem chave e chave recusada são situações diferentes")
	}
}
