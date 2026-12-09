package agent

import "context"

// Voz transforma o texto da resposta do agente em fala — a nota de voz que
// espelha o áudio que o lead mandou.
//
// A interface mora no domínio e o protocolo mora no adapter, pela mesma razão
// do catálogo remoto: o turno não conhece ElevenLabs, conhece "falar".
type Voz interface {
	// Sintetizar converte o texto em áudio na voz pedida. vozID vazio usa a
	// voz padrão em português do adapter. Devolve os bytes e o MIME real do
	// que foi gerado — é o que o provedor de WhatsApp e a thread precisam.
	Sintetizar(ctx context.Context, texto, vozID string) (audio []byte, mimeType string, err error)

	// Verificar valida a chave contando as vozes visíveis com ela — é o botão
	// "Testar" das configurações, a mesma régua do contarModelosOpenAI.
	Verificar(ctx context.Context) (vozes int, err error)
}
