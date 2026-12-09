package agent

import (
	"context"
	"encoding/json"
)

// CatalogoRemoto é o catálogo de produtos servido por um sistema EXTERNO à
// conta — um ERP, um site, uma planilha viva — falando MCP (Model Context
// Protocol) por HTTP. É o que as ferramentas buscar_produtos e
// detalhes_do_produto do agente usam.
//
// A interface mora no domínio e o protocolo mora no adapter, pela mesma razão
// do WhatsApp e do Kommo: o agente não conhece MCP, conhece "buscar produtos".
type CatalogoRemoto interface {
	// Descrever diz o que o catálogo aceita: os parâmetros da busca e, quando
	// o servidor tiver, os da consulta de detalhe de um item.
	//
	// Os tipos vêm do PRÓPRIO servidor. Um catálogo que declara categoria,
	// tamanho ou faixa de preço como filtro tipado quer recebê-los assim — e o
	// modelo, sem saber que eles existem, escrevia "box baú casal" em texto
	// livre para o servidor adivinhar o tipo do outro lado.
	Descrever(ctx context.Context) (DescricaoDoCatalogo, error)

	// Buscar consulta o catálogo com os argumentos que o modelo montou sobre
	// os parâmetros de Descrever, e devolve o resultado em texto, pronto para
	// o contexto do modelo. Argumento que o esquema do servidor não aceita
	// (valor fora da lista, tipo errado, nome desconhecido) fica fora da
	// chamada e volta em descartados — mandar seria ter a busca inteira
	// recusada. {"consulta": "…"} continua valendo como texto livre.
	Buscar(ctx context.Context, argumentos json.RawMessage) (resultado string, descartados []string, err error)

	// Detalhar traz um item específico pela ferramenta de detalhe do servidor.
	// Erro quando o servidor não tem uma (Descrever diz antes).
	Detalhar(ctx context.Context, argumentos json.RawMessage) (resultado string, descartados []string, err error)

	// Ferramentas lista o que o servidor anuncia e qual ferramenta seria usada
	// para buscar — é o botão "Testar" das configurações.
	Ferramentas(ctx context.Context) (todas []string, escolhida string, err error)
}

// DescricaoDoCatalogo é o que o servidor declara sobre as ferramentas que o
// agente usa.
type DescricaoDoCatalogo struct {
	Busca FerramentaDoCatalogo
	// Detalhe é nil quando o servidor não oferece consulta de um item.
	Detalhe *FerramentaDoCatalogo
}

// FerramentaDoCatalogo é uma ferramenta do servidor vista pelo modelo.
type FerramentaDoCatalogo struct {
	Nome      string
	Descricao string
	// Esquema é o esquema JSON (objeto) do que o MODELO pode preencher: o
	// do servidor, sem os campos de controle que o sistema preenche sozinho.
	// Vazio quando o servidor não declara nada aproveitável.
	Esquema json.RawMessage
}
