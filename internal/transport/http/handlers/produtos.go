package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Catálogo de produtos: o que o agente pode mostrar ao lead.
//
// A mídia mora fora — o operador informa a URL e o provedor busca o arquivo na
// hora do envio. É o que evita um bucket, um ciclo de vida de arquivo e um
// caminho de upload só para isto; o preço é que a URL precisa ser pública e
// estável, e o painel diz isso na tela.

// ListProducts devolve o catálogo da conta, ativos primeiro.
func (s *Servidor) ListProducts(ctx context.Context, req gen.ListProductsRequestObject) (gen.ListProductsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	linhas, err := s.q().ListarProdutosV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.Product, 0, len(linhas))
	for _, l := range linhas {
		itens = append(itens, paraProdutoDoContrato(l))
	}
	return gen.ListProducts200JSONResponse{Items: itens}, nil
}

// CreateProduct acrescenta um produto ao catálogo.
func (s *Servidor) CreateProduct(ctx context.Context, req gen.CreateProductRequestObject) (gen.CreateProductResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe os dados do produto.")
	}
	if err := validarProduto(*req.Body); err != nil {
		return nil, err
	}

	var p dbv1.Product
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		p, err = dbv1.New(tx).CriarProdutoV1(ctx, dbv1.CriarProdutoV1Params{
			AccountID: req.AccountID, Name: strings.TrimSpace(req.Body.Name),
			Description: strings.TrimSpace(req.Body.Description),
			MediaType:   string(req.Body.MediaType),
			MediaUrl:    strings.TrimSpace(deref(req.Body.MediaURL)),
			MediaKey:    strings.TrimSpace(deref(req.Body.MediaKey)),
			MediaName:   strings.TrimSpace(deref(req.Body.MediaName)),
			Caption:     strings.TrimSpace(deref(req.Body.Caption)), FileName: strings.TrimSpace(deref(req.Body.FileName)),
			Active: req.Body.Active == nil || *req.Body.Active,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateProduct201JSONResponse(paraProdutoDoContrato(p)), nil
}

// UpdateProduct substitui o produto inteiro.
func (s *Servidor) UpdateProduct(ctx context.Context, req gen.UpdateProductRequestObject) (gen.UpdateProductResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe os dados do produto.")
	}
	if err := validarProduto(*req.Body); err != nil {
		return nil, err
	}

	var p dbv1.Product
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		p, err = dbv1.New(tx).AtualizarProdutoV1(ctx, dbv1.AtualizarProdutoV1Params{
			ID: req.ProductID, AccountID: req.AccountID,
			Name: strings.TrimSpace(req.Body.Name), Description: strings.TrimSpace(req.Body.Description),
			MediaType: string(req.Body.MediaType),
			MediaUrl:  strings.TrimSpace(deref(req.Body.MediaURL)),
			MediaKey:  strings.TrimSpace(deref(req.Body.MediaKey)),
			MediaName: strings.TrimSpace(deref(req.Body.MediaName)),
			Caption:   strings.TrimSpace(deref(req.Body.Caption)), FileName: strings.TrimSpace(deref(req.Body.FileName)),
			Active: req.Body.Active == nil || *req.Body.Active,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Produto não encontrado nesta conta.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateProduct200JSONResponse(paraProdutoDoContrato(p)), nil
}

// DeleteProduct tira o produto do catálogo.
func (s *Servidor) DeleteProduct(ctx context.Context, req gen.DeleteProductRequestObject) (gen.DeleteProductResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	// Lê antes de apagar para saber se há arquivo nosso a remover. Sem isto o
	// objeto ficaria no bucket para sempre, pagando armazenamento e guardando
	// dado de um cliente que pediu para tirar.
	anterior, errLer := s.q().BuscarProdutoV1(ctx, dbv1.BuscarProdutoV1Params{
		ID: req.ProductID, AccountID: req.AccountID,
	})

	var linhas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).ExcluirProdutoV1(ctx, dbv1.ExcluirProdutoV1Params{
			ID: req.ProductID, AccountID: req.AccountID,
		})
		return err
	})
	if errLer == nil && linhas > 0 && anterior.MediaKey != "" && s.midia != nil {
		// Melhor-esforço: o produto já saiu do catálogo. Objeto órfão custa
		// centavos e é varrível depois; devolver erro aqui faria o operador achar
		// que a exclusão falhou.
		if err := s.midia.Apagar(ctx, req.AccountID, anterior.MediaKey); err != nil {
			s.log.WarnContext(ctx, "produto excluído, mas a mídia ficou no bucket",
				"conta", req.AccountID, "produto", req.ProductID, "err", err)
		}
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Produto não encontrado nesta conta.")
	}
	return gen.DeleteProduct204Response{}, nil
}

// validarProduto recusa o que o provedor não conseguiria enviar. A mensagem diz
// o que fazer: quem lê é quem está cadastrando.
func validarProduto(p gen.ProductInput) error {
	if strings.TrimSpace(p.Name) == "" {
		return transport.BadRequest("Dê um nome ao produto.")
	}
	if strings.TrimSpace(p.Description) == "" {
		return transport.BadRequest("Descreva o produto: é esse texto que a IA lê para saber quando enviá-lo.")
	}
	// Um dos dois: arquivo enviado por aqui (media_key) ou endereço externo.
	// Sem nenhum, o produto existiria sem nada para mostrar — e a IA só
	// descobriria isso na frente do lead.
	url := strings.TrimSpace(deref(p.MediaURL))
	chave := strings.TrimSpace(deref(p.MediaKey))
	if url == "" && chave == "" {
		return transport.BadRequest("Envie o arquivo do produto ou informe o endereço dele.")
	}
	// O provedor busca a URL pela internet: caminho local ou link de pasta
	// compartilhada não chega a lugar nenhum, e o erro só apareceria na hora do
	// envio, para o lead.
	if url != "" && !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return transport.BadRequest("O endereço do arquivo precisa começar com https:// — o WhatsApp busca o arquivo por essa URL.")
	}
	switch p.MediaType {
	case gen.ProductMediaTypeImage, gen.ProductMediaTypeVideo, gen.ProductMediaTypeDocument:
	default:
		return transport.BadRequest("Escolha se o produto é imagem, vídeo ou arquivo.")
	}
	return nil
}
