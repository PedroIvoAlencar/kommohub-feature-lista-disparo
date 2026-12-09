// Package integracao fala com os serviços de integração pela rede interna,
// com cada chamada assinada pelo protocolo. Não guarda estado: o serviço é a
// fonte do que é da plataforma, e o núcleo pergunta quando precisa.
package integracao

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	dominio "github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// Cliente implementa dominio.Servico sobre HTTP.
type Cliente struct {
	slug string
	base string
	cli  *protocolo.Cliente
}

var _ dominio.Servico = (*Cliente)(nil)

// Novo: base é o endereço interno do serviço ("http://integracao-mercadolivre:8081").
// O timeout é curto de propósito: estas chamadas estão no caminho de uma
// tela do painel ou de uma resposta ao lead, e o serviço está na mesma rede.
func Novo(slug, base string, segredo []byte) *Cliente {
	return &Cliente{
		slug: slug,
		base: strings.TrimRight(base, "/"),
		cli:  protocolo.NovoCliente(base, segredo, &http.Client{Timeout: 10 * time.Second}),
	}
}

func (c *Cliente) Slug() string { return c.slug }

func (c *Cliente) Manifesto(ctx context.Context) (protocolo.Manifesto, error) {
	var m protocolo.Manifesto
	err := c.cli.Fazer(ctx, http.MethodGet, protocolo.RotaManifesto, nil, &m)
	return m, err
}

func (c *Cliente) App(ctx context.Context, conta uuid.UUID) (protocolo.App, error) {
	var a protocolo.App
	err := c.cli.Fazer(ctx, http.MethodGet, protocolo.Rota(protocolo.RotaApp, conta), nil, &a)
	return a, err
}

func (c *Cliente) DefinirApp(ctx context.Context, conta uuid.UUID, app protocolo.AppEntrada) (protocolo.App, error) {
	var a protocolo.App
	err := c.cli.Fazer(ctx, http.MethodPut, protocolo.Rota(protocolo.RotaApp, conta), app, &a)
	return a, err
}

func (c *Cliente) URLDeConexao(ctx context.Context, conta uuid.UUID) (string, error) {
	var u protocolo.URLDeConexao
	err := c.cli.Fazer(ctx, http.MethodPost, protocolo.Rota(protocolo.RotaConectar, conta), nil, &u)
	return u.URL, err
}

func (c *Cliente) Conexoes(ctx context.Context, conta uuid.UUID) ([]protocolo.ConexaoDoServico, error) {
	var out []protocolo.ConexaoDoServico
	err := c.cli.Fazer(ctx, http.MethodGet, protocolo.Rota(protocolo.RotaConexoes, conta), nil, &out)
	return out, err
}

func (c *Cliente) Desconectar(ctx context.Context, conta uuid.UUID, contaExterna string) error {
	return c.cli.Fazer(ctx, http.MethodDelete, protocolo.Rota(protocolo.RotaConexao, conta, contaExterna), nil, nil)
}

func (c *Cliente) Remover(ctx context.Context, conta uuid.UUID) error {
	return c.cli.Fazer(ctx, http.MethodDelete, protocolo.Rota(protocolo.RotaConta, conta), nil, nil)
}

func (c *Cliente) Sincronizar(ctx context.Context, conta uuid.UUID, contaExterna string) error {
	return c.cli.Fazer(ctx, http.MethodPost, protocolo.Rota(protocolo.RotaSincronizar, conta, contaExterna), nil, nil)
}

func (c *Cliente) Enviar(ctx context.Context, conta uuid.UUID, pedido protocolo.PedidoDeEnvio) (protocolo.RespostaDeEnvio, error) {
	var r protocolo.RespostaDeEnvio
	err := c.cli.Fazer(ctx, http.MethodPost, protocolo.Rota(protocolo.RotaEnviar, conta), pedido, &r)
	return r, err
}

func (c *Cliente) Catalogo(ctx context.Context, conta uuid.UUID, contasExternas []string) (protocolo.URLDoCatalogo, error) {
	var u protocolo.URLDoCatalogo
	err := c.cli.Fazer(ctx, http.MethodPost, protocolo.Rota(protocolo.RotaCatalogo, conta),
		protocolo.PedidoDeCatalogo{ContasExternas: contasExternas}, &u)
	// O serviço não sabe por qual endereço o núcleo o alcança: a URL relativa
	// é dele, sobre a mesma base das rotas internas.
	if err == nil && strings.HasPrefix(u.URL, "/") {
		u.URL = c.base + u.URL
	}
	return u, err
}
