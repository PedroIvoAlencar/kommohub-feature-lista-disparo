package handlers

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Gestão de acessos ao painel: criar/listar/alterar/remover quem entra numa
// conta. Quem gerencia: o SUPER ADMIN (a agência) em qualquer conta, OU o admin
// da própria conta do cliente — restrito a ELA. Sem tocar no schema: users +
// account_members. O acesso nasce com senha DEFINIDA pelo admin, que a repassa
// ao usuário; a senha nunca volta ao navegador.

// exigirGerenciarAcessos autoriza a gestão de acessos DESTA conta: super admin
// em qualquer uma, ou admin da própria. Devolve os claims — algumas travas
// dependem de saber se quem age é super admin (só super admin mexe num super
// admin). Não-membro cai em 404 (não vaza a existência da conta).
func (s *Servidor) exigirGerenciarAcessos(ctx context.Context, contaID uuid.UUID) (*authClaims, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}
	if claims.IsSuperAdmin {
		if _, err := s.q().BuscarNomeContaV1(ctx, contaID); err != nil {
			return nil, transport.NotFound("Conta não encontrada.")
		}
		return claims, nil
	}
	if err := s.contas.AutorizarAdmin(ctx, claims.UserID, contaID); err != nil {
		return nil, erroDeConta(err)
	}
	return claims, nil
}

// soSuperAdminMexeEmSuperAdmin barra o admin de uma conta de alterar/remover o
// acesso de um super admin — só a própria agência mexe nos seus.
func soSuperAdminMexeEmSuperAdmin(claims *authClaims, alvoSuperAdmin bool) error {
	if alvoSuperAdmin && !claims.IsSuperAdmin {
		return transport.Forbidden("Só a administração da plataforma gerencia o acesso de um super admin.")
	}
	return nil
}

// ListMembers devolve quem tem acesso à conta.
func (s *Servidor) ListMembers(ctx context.Context, req gen.ListMembersRequestObject) (gen.ListMembersResponseObject, error) {
	if _, err := s.exigirGerenciarAcessos(ctx, req.AccountID); err != nil {
		return nil, err
	}
	linhas, err := s.q().ListarMembrosV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	out := make([]gen.AccountMember, 0, len(linhas))
	for _, l := range linhas {
		out = append(out, gen.AccountMember{
			UserID: l.UserID, Name: l.Name, Email: openapiEmail(l.Email),
			Role: gen.Role(l.Role), IsSuperAdmin: l.IsSuperAdmin, CreatedAt: quandoContrato(l.CreatedAt),
		})
	}
	return gen.ListMembers200JSONResponse(out), nil
}

// AddMember cria o acesso: acha o usuário pelo e-mail (reusa) ou cria um novo, e
// vincula à conta com o papel pedido.
func (s *Servidor) AddMember(ctx context.Context, req gen.AddMemberRequestObject) (gen.AddMemberResponseObject, error) {
	claims, err := s.exigirGerenciarAcessos(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o e-mail e o papel do novo acesso.")
	}
	if err := validarPapel(req.Body.Role); err != nil {
		return nil, err
	}
	email := strings.TrimSpace(string(req.Body.Email))
	if email == "" {
		return nil, transport.BadRequest("Informe o e-mail do novo acesso.")
	}

	// Usuário já existe (por e-mail) → só vincula, sem recriar nem trocar a senha.
	usuario, errBusca := s.q().BuscarUsuarioPorEmailV1(ctx, email)
	novo := errBusca != nil
	if !novo {
		if err := s.loginSobSuaAdministracao(ctx, claims, usuario.ID, usuario.IsSuperAdmin,
			"Este e-mail já tem login no KommoHub com acesso a contas que você não administra. Peça à administração da plataforma para liberar o acesso dele aqui."); err != nil {
			return nil, err
		}
	}
	if novo {
		senha := ""
		if req.Body.Password != nil {
			senha = *req.Body.Password
		}
		if len(senha) < 8 {
			return nil, transport.BadRequest("Defina uma senha inicial com pelo menos 8 caracteres para o novo usuário.")
		}
		hash, err := auth.HashPassword(senha)
		if err != nil {
			return nil, transport.Interno(err)
		}
		nome := strings.TrimSpace(deref(req.Body.Name))
		if nome == "" {
			nome = email
		}
		usuario, err = s.q().CriarUsuarioV1(ctx, dbv1.CriarUsuarioV1Params{Email: email, Name: nome, PasswordHash: hash})
		if err != nil {
			return nil, transport.Interno(err)
		}
	}

	if ja, _ := s.q().ExisteMembroV1(ctx, dbv1.ExisteMembroV1Params{AccountID: req.AccountID, UserID: usuario.ID}); ja {
		return nil, transport.Conflict("ja_tem_acesso", "Este usuário já tem acesso a esta conta.")
	}
	if err := s.q().AdicionarMembroV1(ctx, dbv1.AdicionarMembroV1Params{
		AccountID: req.AccountID, UserID: usuario.ID, Role: string(req.Body.Role),
	}); err != nil {
		return nil, transport.Interno(err)
	}

	m, err := s.membroDoContrato(ctx, req.AccountID, usuario.ID)
	if err != nil {
		return nil, err
	}
	return gen.AddMember201JSONResponse(m), nil
}

// UpdateMember troca o papel de um acesso — barrando o rebaixamento do último
// admin (deixaria a conta sem quem administra).
func (s *Servidor) UpdateMember(ctx context.Context, req gen.UpdateMemberRequestObject) (gen.UpdateMemberResponseObject, error) {
	claims, err := s.exigirGerenciarAcessos(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o novo papel.")
	}
	if err := validarPapel(req.Body.Role); err != nil {
		return nil, err
	}
	atual, err := s.q().BuscarMembroV1(ctx, dbv1.BuscarMembroV1Params{AccountID: req.AccountID, UserID: req.UserID})
	if err != nil {
		return nil, transport.NotFound("Este usuário não tem acesso a esta conta.")
	}
	if err := soSuperAdminMexeEmSuperAdmin(claims, atual.IsSuperAdmin); err != nil {
		return nil, err
	}
	if atual.Role == string(auth.RoleAdmin) && req.Body.Role != gen.RoleAdmin && s.ultimoAdmin(ctx, req.AccountID) {
		return nil, transport.Conflict("ultimo_admin", "Este é o último admin da conta. Promova outro admin antes de rebaixar este.")
	}
	if _, err := s.q().AtualizarPapelMembroV1(ctx, dbv1.AtualizarPapelMembroV1Params{
		AccountID: req.AccountID, UserID: req.UserID, Role: string(req.Body.Role),
	}); err != nil {
		return nil, transport.Interno(err)
	}
	m, err := s.membroDoContrato(ctx, req.AccountID, req.UserID)
	if err != nil {
		return nil, err
	}
	return gen.UpdateMember200JSONResponse(m), nil
}

// RemoveMember revoga o acesso à conta (não apaga o usuário — pode ter acesso a
// outras). Barra a remoção do último admin.
func (s *Servidor) RemoveMember(ctx context.Context, req gen.RemoveMemberRequestObject) (gen.RemoveMemberResponseObject, error) {
	claims, err := s.exigirGerenciarAcessos(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	atual, err := s.q().BuscarMembroV1(ctx, dbv1.BuscarMembroV1Params{AccountID: req.AccountID, UserID: req.UserID})
	if err != nil {
		return nil, transport.NotFound("Este usuário não tem acesso a esta conta.")
	}
	if err := soSuperAdminMexeEmSuperAdmin(claims, atual.IsSuperAdmin); err != nil {
		return nil, err
	}
	if atual.Role == string(auth.RoleAdmin) && s.ultimoAdmin(ctx, req.AccountID) {
		return nil, transport.Conflict("ultimo_admin", "Este é o último admin da conta. Promova outro admin antes de revogar este acesso.")
	}
	if _, err := s.q().RemoverMembroV1(ctx, dbv1.RemoverMembroV1Params{AccountID: req.AccountID, UserID: req.UserID}); err != nil {
		return nil, transport.Interno(err)
	}
	return gen.RemoveMember204Response{}, nil
}

// ResetMemberPassword define uma nova senha para o usuário (que a troca depois).
// A senha nunca volta ao navegador.
func (s *Servidor) ResetMemberPassword(ctx context.Context, req gen.ResetMemberPasswordRequestObject) (gen.ResetMemberPasswordResponseObject, error) {
	claims, err := s.exigirGerenciarAcessos(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || len(req.Body.Password) < 8 {
		return nil, transport.BadRequest("Defina uma nova senha com pelo menos 8 caracteres.")
	}
	// Só redefine a senha de quem realmente acessa esta conta.
	alvo, err := s.q().BuscarMembroV1(ctx, dbv1.BuscarMembroV1Params{AccountID: req.AccountID, UserID: req.UserID})
	if err != nil {
		return nil, transport.NotFound("Este usuário não tem acesso a esta conta.")
	}
	if err := s.loginSobSuaAdministracao(ctx, claims, req.UserID, alvo.IsSuperAdmin,
		"Este login também acessa contas que você não administra, então a senha só pode ser trocada pela própria pessoa ou pela administração da plataforma."); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(req.Body.Password)
	if err != nil {
		return nil, transport.Interno(err)
	}
	if err := s.q().AtualizarSenhaV1(ctx, dbv1.AtualizarSenhaV1Params{ID: req.UserID, PasswordHash: hash}); err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ResetMemberPassword204Response{}, nil
}

// ---------------------------------------------------------------- auxiliares

// loginSobSuaAdministracao barra quem administra uma conta de mexer num login
// que vai além dela. O login é global: vincular um e-mail existente e depois
// trocar a senha "do membro" entregava ao admin de QUALQUER conta — inclusive
// uma recém-criada pelo cadastro aberto — o login de qualquer usuário, com
// todas as contas dele. Só passa quem administra todas as contas do alvo; a
// administração da plataforma passa sempre.
func (s *Servidor) loginSobSuaAdministracao(ctx context.Context, claims *authClaims, alvo uuid.UUID, alvoSuperAdmin bool, recusa string) error {
	if claims.IsSuperAdmin {
		return nil
	}
	if err := soSuperAdminMexeEmSuperAdmin(claims, alvoSuperAdmin); err != nil {
		return err
	}
	fora, err := s.q().AcessosForaDaAdministracaoV1(ctx, dbv1.AcessosForaDaAdministracaoV1Params{Alvo: alvo, Quem: claims.UserID})
	if err != nil {
		return transport.Interno(err)
	}
	if fora > 0 {
		return transport.Forbidden(recusa)
	}
	return nil
}

func (s *Servidor) ultimoAdmin(ctx context.Context, contaID uuid.UUID) bool {
	n, err := s.q().ContarAdminsV1(ctx, contaID)
	return err == nil && n <= 1
}

func (s *Servidor) membroDoContrato(ctx context.Context, contaID, userID uuid.UUID) (gen.AccountMember, error) {
	m, err := s.q().BuscarMembroV1(ctx, dbv1.BuscarMembroV1Params{AccountID: contaID, UserID: userID})
	if err != nil {
		return gen.AccountMember{}, transport.Interno(err)
	}
	return gen.AccountMember{
		UserID: m.UserID, Name: m.Name, Email: openapiEmail(m.Email),
		Role: gen.Role(m.Role), IsSuperAdmin: m.IsSuperAdmin, CreatedAt: quandoContrato(m.CreatedAt),
	}, nil
}

func validarPapel(p gen.Role) error {
	switch p {
	case gen.RoleAdmin, gen.RoleOperator, gen.RoleViewer:
		return nil
	default:
		return transport.BadRequest("Papel inválido. Use admin, operator ou viewer.")
	}
}
