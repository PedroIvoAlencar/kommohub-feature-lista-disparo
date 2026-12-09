package handlers

import (
	"context"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// Por que uma ferramenta LIGADA não chega ao modelo.
//
// A chave que o operador liga é `enabled`; o que o modelo enxerga passa antes
// por exigências próprias de cada ferramenta — `preencher_campo` precisa de
// campo com preenchimento por IA, `mover_card` precisa de etapa liberada, e
// nenhuma ferramenta de card existe sem Kommo na conta.
//
// Até aqui essas exigências eram um `continue` mudo no meio da montagem do
// turno. Do lado de fora ficava idêntico a "o modelo decidiu não usar a
// ferramenta": o painel mostrava a chave verde, o operador esperava a IA mover
// o card, e nada acontecia. Numa das contas foram semanas assim, e o diagnóstico
// só saiu indo ao banco contar quantos campos tinham ai_fill.
//
// Este arquivo é a resposta a essa pergunta, num lugar só, para o turno e o
// painel concordarem sempre.

// motivoIndisponivel devolve por que a ferramenta não é oferecida, ou "" quando
// ela está de pé. Só faz sentido para ferramenta com `enabled` verdadeiro —
// desligada é decisão do operador, não impedimento.
func motivoIndisponivel(nome string, temKommo, temCatalogoMCP bool, camposComIA, etapasLiberadas, produtosAtivos int, temDetalheMCP bool) string {
	if ferramentaExigeKommo(nome) && !temKommo {
		return "Esta conta não tem Kommo configurado; tags, notas e tarefas ainda escrevem no card de lá."
	}
	switch nome {
	case "preencher_campo":
		if camposComIA == 0 {
			return "Nenhum campo desta conta tem preenchimento por IA ligado. Marque ao menos um em Campos para a IA poder preencher a ficha."
		}
	case "mover_card":
		if etapasLiberadas == 0 {
			return "Nenhuma etapa foi liberada para a IA mover o card. Libere ao menos uma na aba Ferramentas do agente."
		}
	case "enviar_produto":
		if produtosAtivos == 0 {
			return "Nenhum produto ativo no catálogo. Cadastre ao menos um em Produtos para a IA poder enviar foto, vídeo ou arquivo."
		}
	case "buscar_produtos":
		if !temCatalogoMCP {
			return "Nenhum catálogo externo conectado. Informe o servidor MCP de produtos em Configurações, ou ligue os anúncios como catálogo em Integrações, para a IA poder consultar."
		}
	case "detalhes_do_produto":
		if !temCatalogoMCP {
			return "Nenhum catálogo externo conectado. Informe o servidor MCP de produtos em Configurações, ou ligue os anúncios como catálogo em Integrações, para a IA poder consultar."
		}
		if !temDetalheMCP {
			return "O catálogo conectado não oferece consulta de detalhe de um item — a IA segue só com a busca."
		}
	}
	return ""
}

// exigenciasDaConta lê de uma vez o que decide a disponibilidade das
// ferramentas: se há Kommo, quantos campos têm preenchimento por IA e quantas
// etapas estão liberadas para mover.
func (s *Servidor) exigenciasDaConta(ctx context.Context, contaID uuid.UUID) (temKommo, temCatalogoMCP bool, camposComIA, etapasLiberadas, produtosAtivos int) {
	if kc, err := s.clienteKommo(ctx, contaID); err == nil && kc != nil {
		temKommo = true
	}
	// A MESMA consulta que o turno usa para montar a ferramenta. Contar de outro
	// jeito abriria espaço para o painel dizer "disponível" e o turno discordar —
	// ela já exige ai_fill_enabled e external_id preenchido.
	if campos, err := s.q().ListarCamposAiFillV1(ctx, contaID); err == nil {
		camposComIA = len(campos)
	}
	etapasLiberadas = len(s.etapasLiberadasDaConta(ctx, contaID))
	if produtos, err := s.q().ListarProdutosAtivosV1(ctx, contaID); err == nil {
		produtosAtivos = len(produtos)
	}
	temCatalogoMCP = s.catalogoRemotoDaConta(ctx, contaID) != nil
	return
}

// anotarDisponibilidade preenche `offered` e `unavailable_reason` na listagem
// que o painel lê. Ferramenta desligada não ganha motivo: ela não está
// impedida, está desligada.
func (s *Servidor) anotarDisponibilidade(ctx context.Context, contaID uuid.UUID, tools []gen.AgentTool) []gen.AgentTool {
	temKommo, temMCP, camposComIA, etapasLib, produtos := s.exigenciasDaConta(ctx, contaID)
	temDetalhe := temMCP && s.catalogoTemDetalhe(ctx, contaID)
	for i := range tools {
		if !tools[i].Enabled {
			oferecida := false
			tools[i].Offered = &oferecida
			continue
		}
		motivo := motivoIndisponivel(tools[i].Name, temKommo, temMCP, camposComIA, etapasLib, produtos, temDetalhe)
		oferecida := motivo == ""
		tools[i].Offered = &oferecida
		if motivo != "" {
			m := motivo
			tools[i].UnavailableReason = &m
		}
	}
	return tools
}
