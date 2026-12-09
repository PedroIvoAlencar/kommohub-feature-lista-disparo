package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// ListAccounts devolve as contas do usuário, com os agregados que a tela mostra.
func (s *Servidor) ListAccounts(ctx context.Context, _ gen.ListAccountsRequestObject) (gen.ListAccountsResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	contas, err := s.contas.Listar(ctx, claims.UserID)
	if err != nil {
		return nil, transport.Interno(err)
	}

	out := make([]gen.Account, 0, len(contas))
	for _, c := range contas {
		out = append(out, paraContaDoContrato(c))
	}
	return gen.ListAccounts200JSONResponse(out), nil
}

// GetAccount detalha uma conta.
func (s *Servidor) GetAccount(ctx context.Context, req gen.GetAccountRequestObject) (gen.GetAccountResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	c, err := s.contas.Buscar(ctx, claims.UserID, req.AccountID)
	if err != nil {
		return nil, erroDeConta(err)
	}
	return gen.GetAccount200JSONResponse(paraContaDoContrato(c)), nil
}

// TestKommoConnection confere subdomínio e token antes de o usuário criar a conta.
//
// Devolve 200 com `ok: false` quando o Kommo recusa: não é erro do nosso lado,
// é resposta legítima que o wizard exibe em linha.
func (s *Servidor) TestKommoConnection(ctx context.Context, req gen.TestKommoConnectionRequestObject) (gen.TestKommoConnectionResponseObject, error) {
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o subdomínio e o token do Kommo.")
	}

	retrato, err := s.contas.TestarKommo(ctx, req.Body.Subdomain, req.Body.Token)
	if err != nil {
		motivo := err.Error()
		// A recusa do CRM é resposta legítima, não erro nosso: o wizard exibe em linha.
		return gen.TestKommoConnection200JSONResponse{Ok: false, Error: &motivo}, nil //nolint:nilerr
	}

	nome, usuarios, leads := retrato.Nome, retrato.Usuarios, retrato.Leads
	return gen.TestKommoConnection200JSONResponse{
		Ok:      true,
		Account: &nome,
		Users:   &usuarios,
		Leads:   &leads,
	}, nil
}

// CreateAccount abre uma conta e vincula quem criou como administrador.
func (s *Servidor) CreateAccount(ctx context.Context, req gen.CreateAccountRequestObject) (gen.CreateAccountResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe os dados da conta.")
	}

	// Conectar conta é decisão de quem responde pela agência: cria custo de
	// plataforma e de consumo de IA. Até aqui bastava estar autenticado — um
	// viewer criava conta. A tela já esconde o botão de quem não pode, mas a
	// tranca é esta: esconder botão não é autorização.
	vinculos, err := s.contas.Permissoes(ctx, claims.UserID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	if !conta.PodeCriarConta(claims.IsSuperAdmin, vinculos) {
		return nil, transport.Forbidden("Só um administrador pode conectar uma conta nova. Peça a quem administra a agência.")
	}

	nova := conta.NovaConta{
		Nome:       req.Body.Name,
		Modo:       conta.Modo(req.Body.Mode),
		Subdominio: valorOuVazio(req.Body.Subdomain),
		Token:      valorOuVazio(req.Body.KommoToken),
		Cor:        valorOuVazio(req.Body.Color),
		Iniciais:   valorOuVazio(req.Body.Initials),
	}

	c, err := s.contas.Criar(ctx, claims.UserID, claims.OrgID, nova)
	if err != nil {
		return nil, erroDeConta(err)
	}

	// No schema de produção o repositório grava a conta mas não o token (as
	// credenciais moram na tabela `credentials`, noutro esquema de cifra). Sem
	// este passo, uma conta Kommo recém-criada nasceria "conectada" no wizard e
	// sem token nas leituras — leads, sync e automações responderiam "Kommo não
	// conectado" até alguém salvar o token de novo em Configurações.
	if nova.Modo == conta.ModoKommo && nova.Token != "" && s.credenciais != nil {
		if err := s.credenciais.Definir(ctx, c.ID, credencial.TipoKommoToken, nova.Token); err != nil {
			return nil, transport.Interno(err)
		}
		// O token acabou de ser gravado: a resposta do wizard diz a verdade em
		// vez do "não configurado" que o repositório cravou antes da gravação.
		c.StatusKommo = "connected"
	}

	return gen.CreateAccount201JSONResponse(paraContaDoContrato(c)), nil
}

// DeleteAccount apaga a conta. Exige admin e o nome exato digitado.
func (s *Servidor) DeleteAccount(ctx context.Context, req gen.DeleteAccountRequestObject) (gen.DeleteAccountResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	confirmacao := ""
	if req.Body != nil {
		confirmacao = req.Body.Confirm
	}

	if err := s.contas.Apagar(ctx, claims.UserID, req.AccountID, confirmacao); err != nil {
		return nil, erroDeConta(err)
	}
	return gen.DeleteAccount204Response{}, nil
}

// GetMyPermissions diz o que o usuário pode fazer em cada conta.
//
// É o que permite a interface esconder o que o perfil não alcança, em vez de
// oferecer o botão e tratar o 403 depois (lacuna 24).
func (s *Servidor) GetMyPermissions(ctx context.Context, _ gen.GetMyPermissionsRequestObject) (gen.GetMyPermissionsResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	vinculos, err := s.contas.Permissoes(ctx, claims.UserID)
	if err != nil {
		return nil, transport.Interno(err)
	}

	lista := make([]gen.AccountPermissions, 0, len(vinculos))
	for _, v := range vinculos {
		nome := v.Nome
		lista = append(lista, gen.AccountPermissions{
			AccountID:   v.ContaID,
			AccountName: &nome,
			Role:        gen.Role(v.Papel),
			Permissions: conta.PermissoesDoPapel(v.Papel),
		})
	}

	// O menu do usuário exibe nome e e-mail, e o token não os carrega.
	usuario, err := s.q().BuscarUsuarioPorIDV1(ctx, claims.UserID)
	if err != nil {
		return nil, transport.Interno(fmt.Errorf("buscando usuário autenticado: %w", err))
	}

	orgPerms := conta.PermissoesDaOrg(claims.IsSuperAdmin, vinculos)
	return gen.GetMyPermissions200JSONResponse{
		UserID:         claims.UserID,
		Name:           usuario.Name,
		Email:          openapi_types.Email(usuario.Email),
		IsSuperAdmin:   claims.IsSuperAdmin,
		Accounts:       lista,
		OrgPermissions: orgPerms,
	}, nil
}

// ---------------------------------------------------------------- auxiliares

func exigirClaims(ctx context.Context) (*authClaims, error) {
	c, ok := transport.ClaimsDo(ctx)
	if !ok {
		return nil, &transport.ErroAPI{
			Status: http.StatusUnauthorized,
			Code:   "unauthorized",
			Msg:    "Faça login para continuar.",
		}
	}
	return c, nil
}

// erroDeConta traduz os erros do domínio para o status certo.
//
// Acesso negado e conta inexistente respondem os dois 404, de propósito: um 403
// numa conta de outra org confirmaria que ela existe.
func erroDeConta(err error) error {
	switch {
	case errors.Is(err, conta.ErrNaoEncontrada), errors.Is(err, conta.ErrSemAcesso):
		return transport.NotFound("Conta não encontrada.")

	case errors.Is(err, conta.ErrSoAdmin):
		return transport.Forbidden(conta.ErrSoAdmin.Error())

	case errors.Is(err, conta.ErrSomenteLeitura):
		return transport.Forbidden(conta.ErrSomenteLeitura.Error())

	case errors.Is(err, conta.ErrConfirmacaoNaoConfere):
		return transport.BadRequest(conta.ErrConfirmacaoNaoConfere.Error())

	case errors.Is(err, conta.ErrNomeObrigatorio):
		return transport.Invalido(map[string]string{"name": err.Error()})

	case errors.Is(err, conta.ErrSubdominioObrigatorio), errors.Is(err, conta.ErrSubdominioInvalido):
		return transport.Invalido(map[string]string{"subdomain": err.Error()})

	case errors.Is(err, conta.ErrTokenObrigatorio), errors.Is(err, conta.ErrTokenRecusado):
		return transport.Invalido(map[string]string{"kommo_token": err.Error()})

	default:
		return transport.Interno(err)
	}
}

func paraContaDoContrato(c conta.Conta) gen.Account {
	cor, iniciais := c.Cor, c.Iniciais
	agente, conversas := c.AgenteAtivo, c.ConversasHoje
	zap := StatusWhatsAppDoContrato(c.StatusZap)

	a := gen.Account{
		ID:                 c.ID,
		Name:               c.Nome,
		Mode:               gen.AccountMode(c.Modo),
		KommoStatus:        StatusKommoDoContrato(c.StatusKommo),
		WhatsappStatus:     &zap,
		Color:              &cor,
		Initials:           &iniciais,
		Role:               gen.Role(c.Papel),
		AgentActive:        &agente,
		ConversationsCount: &conversas,
		CreatedAt:          c.CriadaEm,
		LastSyncAt:         c.UltimoSync,
	}
	if c.Subdominio != "" {
		sub := c.Subdominio
		a.Subdomain = &sub
	}
	return a
}

func valorOuVazio(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
