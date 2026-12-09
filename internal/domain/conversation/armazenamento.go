package conversation

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Armazenamento guarda a mídia que o agente envia — foto de produto, vídeo de
// demonstração, tabela em PDF.
//
// Duas regras moram nesta interface, e as duas existem por causa de vazamento
// entre contas:
//
//  1. A chave do objeto é DERIVADA da conta, aqui dentro. Quem chama passa o
//     account_id e o nome original do arquivo; nunca a chave. Chave que vem de
//     fora é chave que um cliente pode apontar para a pasta de outro.
//
//  2. Nada é público. O objeto é privado no bucket, e o que sai daqui para o
//     provedor de WhatsApp é uma URL ASSINADA de vida curta, válida para UM
//     objeto. Bucket público com nome aleatório é segredo por obscuridade: basta
//     uma URL vazar num log, num print ou no histórico do WhatsApp de um lead
//     para o arquivo ficar acessível para sempre.
type Armazenamento interface {
	// Guardar grava o arquivo na área da conta e devolve a chave interna. A
	// chave é opaca para quem chama: só serve para pedir a URL depois.
	Guardar(ctx context.Context, contaID uuid.UUID, nomeOriginal, tipoConteudo string, dados []byte) (string, error)

	// URLTemporaria devolve um link assinado para UM objeto, válido pela
	// duração pedida. É o que vai para o provedor no momento do envio.
	//
	// contaID entra de novo, e não por comodidade: a implementação CONFERE que a
	// chave pertence àquela conta antes de assinar. Sem essa conferência, um id
	// de produto trocado numa requisição daria a uma conta o arquivo de outra.
	URLTemporaria(ctx context.Context, contaID uuid.UUID, chave string, validade time.Duration) (string, error)

	// GuardarAudio grava o áudio de uma conversa — a nota de voz que o lead
	// mandou, ou a que o atendente gravou no painel.
	//
	// Fica numa pasta própria, separada da mídia de produto, porque a vida dos
	// dois é diferente: catálogo é acervo, e a varredura de órfãos passa por lá
	// procurando arquivo sem produto apontando; áudio de conversa nasce preso a
	// uma mensagem e morre com ela, no expurgo da LGPD. Varrer os dois com a
	// mesma régua apagaria áudio de conversa viva.
	GuardarAudio(ctx context.Context, contaID uuid.UUID, mimeType string, dados []byte) (string, error)

	// GuardarAnexo grava a imagem, o vídeo ou o documento de uma conversa — o
	// que a equipe mandou pelo painel ou o que o lead mandou. Mesma vida do
	// áudio (nasce preso a uma mensagem, morre com ela na LGPD), por isso fora
	// da pasta de produtos e da varredura de órfãos. O nome original viaja com
	// o objeto: é com ele que o arquivo é baixado.
	GuardarAnexo(ctx context.Context, contaID uuid.UUID, nomeOriginal, tipoConteudo string, dados []byte) (string, error)

	// Apagar remove o objeto. Mesma conferência de dono.
	Apagar(ctx context.Context, contaID uuid.UUID, chave string) error
}

// Varredor acha e marca a mídia órfã — objeto no bucket sem produto apontando
// para ele. É uma interface à parte, e não mais um método em Armazenamento,
// porque exige LISTAR o bucket: a permissão que a aplicação não tem e não deve
// ter. Quem varre roda com papel próprio, fora do caminho que atende
// requisição.
type Varredor interface {
	// Listar devolve as chaves sob o prefixo de produtos e quando cada uma foi
	// criada — a idade decide o que ainda é upload recente e o que é sobra.
	Listar(ctx context.Context) ([]ObjetoDeMidia, error)

	// MarcarOrfao põe a etiqueta que o ciclo de vida do bucket usa para expirar.
	// Marcar não apaga: quem apaga é a regra dos 90 dias, e é assim que um erro
	// de varredura vira 90 dias para ser notado em vez de arquivo perdido.
	MarcarOrfao(ctx context.Context, chave string) error
}

// ObjetoDeMidia é o que a varredura vê do bucket.
type ObjetoDeMidia struct {
	Chave    string
	Tamanho  int64
	CriadoEm time.Time
}
