package olx

import "github.com/agenciabs7/kommohub/internal/integracao/protocolo"

// Slug do serviço no núcleo.
const Slug = "olx"

// ThreadChat é o chat de um anúncio com um comprador.
const ThreadChat = "chat"

// Manifesto é o que o serviço diz de si. O chat da OLX é privado e aceita
// várias respostas; a empresa não inicia (o chat nasce do comprador no
// anúncio), e automação entra depois que ele falou. Limite de caracteres e
// janela de resposta a OLX não documenta — ver docs/plano-integracao-olx.md.
var Manifesto = protocolo.Manifesto{
	Slug:      Slug,
	Nome:      "OLX",
	Descricao: "Chat dos anúncios, leads e status dos anúncios.",
	Versao:    "1",
	Capacidades: protocolo.Capacidades{
		Canal: &protocolo.Canal{Threads: []protocolo.TipoDeThread{
			{Tipo: ThreadChat, Automacoes: true},
		}},
		Leads: true,
	},
}
