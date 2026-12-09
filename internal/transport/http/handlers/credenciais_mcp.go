package handlers

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// O catálogo de produtos externo do agente: um servidor MCP por conta. A URL e
// o token são cifrados como qualquer credencial — endereço de MCP hospedado às
// vezes carrega a chave no próprio caminho, então a URL também é segredo. Ao
// painel volta só o esquema+host, o suficiente para o operador saber qual
// servidor está conectado.

// SetMcpProdutos grava o servidor MCP da conta. URL omitida mantém a gravada
// (é o que deixa o painel mexer só no token ou na consulta obrigatória); URL
// vazia desconecta o catálogo.
func (s *Servidor) SetMcpProdutos(ctx context.Context, req gen.SetMcpProdutosRequestObject) (gen.SetMcpProdutosResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que gravar: endereço, token ou consulta obrigatória.")
	}

	resp := gen.McpProdutosResponse{}

	if req.Body.URL != nil && strings.TrimSpace(*req.Body.URL) == "" {
		// Desconectar é remover as duas credenciais — sem URL, token órfão é lixo.
		if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoMCPProdutosURL); err != nil {
			return nil, transport.Interno(err)
		}
		if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoMCPProdutosToken); err != nil {
			return nil, transport.Interno(err)
		}
		return gen.SetMcpProdutos200JSONResponse(resp), nil
	}

	if req.Body.URL != nil {
		endereco := strings.TrimSpace(*req.Body.URL)
		u, err := url.Parse(endereco)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, transport.BadRequest("O endereço do servidor MCP precisa ser uma URL http(s) completa.")
		}
		if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoMCPProdutosURL, endereco); err != nil {
			return nil, transport.Interno(err)
		}
		exibicao := u.Scheme + "://" + u.Host
		resp.URL = &exibicao
		resp.Configured = true
	} else {
		// Sem URL no corpo, o alvo é o que já está gravado — e precisa existir.
		dados, err := s.credenciais.MCPProdutos(ctx, req.AccountID)
		if err != nil || dados.URL == "" {
			return nil, transport.BadRequest("Conecte o servidor MCP primeiro — informe o endereço.")
		}
		if u, err := url.Parse(dados.URL); err == nil && u.Host != "" {
			exibicao := u.Scheme + "://" + u.Host
			resp.URL = &exibicao
		}
		resp.Configured = true
	}

	if req.Body.Token != nil {
		token := strings.TrimSpace(*req.Body.Token)
		if token == "" {
			if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoMCPProdutosToken); err != nil {
				return nil, transport.Interno(err)
			}
		} else if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoMCPProdutosToken, token); err != nil {
			return nil, transport.Interno(err)
		}
	}

	if req.Body.ConsultaObrigatoria != nil {
		// O agente pode ainda não existir (conta recém-criada) — garante a linha
		// antes de gravar a preferência nela.
		if _, err := s.q().GarantirAgenteV1(ctx, req.AccountID); err != nil {
			return nil, transport.Interno(err)
		}
		if err := s.q().DefinirConsultaObrigatoriaMCPV1(ctx, dbv1.DefinirConsultaObrigatoriaMCPV1Params{
			AccountID: req.AccountID, Valor: *req.Body.ConsultaObrigatoria,
		}); err != nil {
			return nil, transport.Interno(err)
		}
	}
	if agente, err := s.q().BuscarAgenteV1(ctx, req.AccountID); err == nil {
		resp.ConsultaObrigatoria = &agente.McpConsultaObrigatoria
	}

	return gen.SetMcpProdutos200JSONResponse(resp), nil
}

// TestMcpProdutos conecta no servidor gravado e lista o que ele oferece — a
// mesma negociação que o agente faz na conversa, com resultado legível.
func (s *Servidor) TestMcpProdutos(ctx context.Context, req gen.TestMcpProdutosRequestObject) (gen.TestMcpProdutosResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	catalogo := s.catalogoRemotoDaConta(ctx, req.AccountID)
	if catalogo == nil {
		return nil, transport.Conflict("mcp_produtos_missing",
			"Conecte o servidor MCP de produtos antes de testar — o endereço entra em Configurações.")
	}

	ctx, cancelar := context.WithTimeout(ctx, 20*time.Second)
	defer cancelar()

	todas, escolhida, err := catalogo.Ferramentas(ctx)
	if err != nil {
		detalhe := err.Error()
		return gen.TestMcpProdutos200JSONResponse(gen.McpProdutosTestResponse{Ok: false, Detail: &detalhe}), nil
	}

	resp := gen.McpProdutosTestResponse{Ok: escolhida != "", Tools: todas}
	if escolhida != "" {
		resp.ChosenTool = &escolhida
		detalhe := "Conectado. A IA usará a ferramenta \"" + escolhida + "\" para buscar produtos."
		resp.Detail = &detalhe
	} else {
		detalhe := "O servidor respondeu, mas nenhuma ferramenta anunciada serve para buscar produtos."
		resp.Detail = &detalhe
	}
	return gen.TestMcpProdutos200JSONResponse(resp), nil
}
