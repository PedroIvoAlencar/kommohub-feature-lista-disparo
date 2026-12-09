package mercadolivre

import "github.com/agenciabs7/kommohub/internal/integracao/protocolo"

// Slug do serviço no núcleo.
const Slug = "mercadolivre"

// Tipos de thread de uma conversa do Mercado Livre.
const (
	ThreadPergunta = "pergunta"
	ThreadPosVenda = "pos_venda"
)

// Manifesto é o que o serviço diz de si. As regras das threads são as do
// Mercado Livre e é por elas que o núcleo decide como responder:
//
//   - pergunta: pública, uma resposta só e definitiva; automação não responde
//     (o cliente decidiu assim: no anúncio, só a IA ligada ou uma pessoa).
//   - pós-venda: até 350 caracteres, só Latin-1, uma mensagem por vez (o
//     agente que o Mercado Livre põe no meio recusa a segunda), e só depois
//     que o comprador escreveu — o vendedor não inicia conversa.
var Manifesto = protocolo.Manifesto{
	Slug:      Slug,
	Nome:      "Mercado Livre",
	Descricao: "Perguntas dos anúncios, mensagens pós-venda, pedidos e anúncios como catálogo.",
	Versao:    "1",
	Capacidades: protocolo.Capacidades{
		Canal: &protocolo.Canal{Threads: []protocolo.TipoDeThread{
			{Tipo: ThreadPergunta, Publica: true, RespostaUnica: true, MaxCaracteres: 2000},
			{Tipo: ThreadPosVenda, UmaMensagemPorVez: true, MaxCaracteres: 350, SoLatin1: true, Automacoes: true},
		}},
		Leads:    true,
		Catalogo: true,
	},
}
