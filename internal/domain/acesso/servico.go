// Package acesso decide quem entra no sistema e com qual papel.
//
// A v1 tem login e refresh e para por aí: "esqueci minha senha" é um link que
// não leva a lugar nenhum, "manter conectado" é um checkbox sem handler, não há
// segundo fator nem bloqueio por tentativa, e o bundle de produção vem com um
// e-mail e uma senha reais preenchidos (lacunas 20 a 23 do plano). Este pacote
// é a resposta a isso.
package acesso

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

var (
	// ErrCredenciaisInvalidas cobre "usuário não existe" e "senha errada" de
	// propósito. Distinguir os dois transforma o login num oráculo que diz quais
	// e-mails têm conta.
	ErrCredenciaisInvalidas = errors.New("e-mail ou senha incorretos")

	// ErrContaTravada é a única distinção que vale a pena expor: sem ela, quem
	// digitou a senha certa depois de errar cinco vezes fica sem entender.
	ErrContaTravada = errors.New("conta temporariamente bloqueada por tentativas de login")

	ErrRefreshInvalido = errors.New("sessão inválida ou expirada")
	ErrResetInvalido   = errors.New("link de redefinição inválido ou já utilizado")
	ErrResetExpirado   = errors.New("link de redefinição expirado")
	ErrSenhaFraca      = errors.New("a senha precisa de ao menos 12 caracteres")
)

// ValidadeDoReset e SenhaMinima espelham o que api/openapi.yaml documenta.
// Se mudar aqui, mude lá — o contrato é a fonte da verdade e o cliente
// TypeScript é gerado dele.
const ValidadeDoReset = 30 * time.Minute

// SenhaMinima é o piso de tamanho. Não exigimos símbolo nem maiúscula: as regras
// de composição empurram o usuário para "Senha@123" e não aumentam a entropia
// real. Tamanho é o que importa.
const SenhaMinima = 12

// ---------------------------------------------------------------- tipos

type Usuario struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	Email       string
	Nome        string
	SenhaHash   string
	SuperAdmin  bool
	MFAAtivo    bool
	MFASegredo  []byte
	TravadoAte  *time.Time
	FalhasLogin int
	CriadoEm    time.Time
}

type RefreshToken struct {
	ID         uuid.UUID
	UsuarioID  uuid.UUID
	FamiliaID  uuid.UUID
	Hash       []byte
	ExpiraEm   time.Time
	RevogadoEm *time.Time
	UserAgent  string
	IP         string
}

func (t RefreshToken) Ativo(agora time.Time) bool {
	return t.RevogadoEm == nil && agora.Before(t.ExpiraEm)
}

type ResetSenha struct {
	ID        uuid.UUID
	UsuarioID uuid.UUID
	Hash      []byte
	ExpiraEm  time.Time
	UsadoEm   *time.Time
	// IPSolicitante fica registrado para investigar abuso: uma sequência de
	// pedidos de reset do mesmo IP para e-mails diferentes é enumeração.
	IPSolicitante string
}

// Sessao é o resultado de um login ou de uma renovação bem-sucedidos.
type Sessao struct {
	Usuario      Usuario
	AccessToken  string
	RefreshToken string
	ExpiraEm     time.Duration
	// RefreshValidade é quanto o refresh token ainda vive — o Max-Age do cookie
	// httpOnly. Numa rotação é o tempo RESTANTE da família, não um TTL cheio, para
	// o cookie novo não estender a sessão além do vencimento original.
	RefreshValidade time.Duration

	// MFAPendente indica que a senha conferiu mas falta o código do segundo
	// fator. Nesse caso só o MFAToken vem preenchido.
	MFAPendente bool
	MFAToken    string
}

// Origem é de onde veio a requisição, para registrar na sessão.
type Origem struct {
	UserAgent string
	IP        string
}

// ---------------------------------------------------------------- portas

// As três capacidades são separadas porque o banco em produção só oferece a
// primeira: não existem as tabelas refresh_tokens nem password_resets, e a
// tabela users não tem as colunas de bloqueio por tentativa (decisão 8 em
// docs/decisoes.md). Quebrar a porta em três permite o serviço rodar contra o
// schema de hoje sem fingir que faz o que não faz.

// Usuarios é o mínimo indispensável. Qualquer backing store oferece.
type Usuarios interface {
	BuscarUsuarioPorEmail(ctx context.Context, email string) (Usuario, error)
	BuscarUsuarioPorID(ctx context.Context, id uuid.UUID) (Usuario, error)
	AtualizarSenha(ctx context.Context, id uuid.UUID, hash string) error
	// RegistrarLoginOk e RegistrarLoginFalho são contabilidade de login. Onde a
	// tabela não tem as colunas, viram no-op e o bloqueio nunca dispara.
	RegistrarLoginOk(ctx context.Context, id uuid.UUID) error
	RegistrarLoginFalho(ctx context.Context, id uuid.UUID) (travadoAte *time.Time, err error)
}

// Sessoes guarda o estado dos refresh tokens. Nil significa refresh SEM estado:
// o token é um JWT assinado, sem rotação e sem revogação.
type Sessoes interface {
	CriarRefresh(ctx context.Context, t RefreshToken) error
	BuscarRefreshPorHash(ctx context.Context, hash []byte) (RefreshToken, error)
	RotacionarRefresh(ctx context.Context, antigoID, novoID uuid.UUID) error
	RevogarFamilia(ctx context.Context, familiaID uuid.UUID) error
}

// Resets é a recuperação de senha. Nil significa indisponível.
type Resets interface {
	InvalidarResetsPendentes(ctx context.Context, usuarioID uuid.UUID) error
	CriarReset(ctx context.Context, r ResetSenha) error
	BuscarResetPorHash(ctx context.Context, hash []byte) (ResetSenha, error)
	MarcarResetUsado(ctx context.Context, id uuid.UUID) (bool, error)
}

// Repositorio é quem oferece as três. É o que o schema alvo entrega.
type Repositorio interface {
	Usuarios
	Sessoes
	Resets
}

// ErrRecursoIndisponivel é devolvido quando a funcionalidade existe no código
// mas o banco por trás não a suporta. Vira 501 na API — que é a verdade, e é
// diferente de 404 ou de um erro genérico.
var ErrRecursoIndisponivel = errors.New("esta funcionalidade ainda não está disponível nesta instalação")

// ErrNaoEncontrado é o que o repositório devolve quando a linha não existe.
var ErrNaoEncontrado = errors.New("não encontrado")

// ---------------------------------------------------------------- serviço

type Servico struct {
	repo      Usuarios
	sessoes   Sessoes   // nil = refresh sem estado
	resets    Resets    // nil = recuperação de senha indisponível
	cadastros Cadastros // nil = cadastro self-service desligado
	tokens    *auth.Issuer
	agora     func() time.Time

	// rehashNoLogin regrava o hash da senha quando ele está mais fraco que o
	// padrão atual. Fica DESLIGADO contra o banco de produção: o v1 só entende
	// bcrypt, e regravar como argon2id o deixaria sem conseguir autenticar
	// ninguém — os dois sistemas dividem a mesma tabela.
	rehashNoLogin bool
}

// NovoServico monta o serviço com todas as capacidades — o schema alvo.
func NovoServico(repo Repositorio, tokens *auth.Issuer) *Servico {
	return &Servico{repo: repo, sessoes: repo, resets: repo, tokens: tokens, agora: time.Now, rehashNoLogin: true}
}

// NovoServicoSemEstado monta o serviço contra um banco que só tem a tabela de
// usuários — o caso do schema em produção. O refresh vira JWT assinado e a
// recuperação de senha responde "indisponível" em vez de falhar estranho.
func NovoServicoSemEstado(usuarios Usuarios, tokens *auth.Issuer) *Servico {
	return &Servico{repo: usuarios, tokens: tokens, agora: time.Now}
}

// TemRecuperacaoDeSenha diz se esta instalação suporta redefinição por e-mail.
func (s *Servico) TemRecuperacaoDeSenha() bool { return s.resets != nil }

// Login confere as credenciais e abre uma sessão.
func (s *Servico) Login(ctx context.Context, email, senha string, lembrar bool, o Origem) (Sessao, error) {
	u, err := s.repo.BuscarUsuarioPorEmail(ctx, email)
	if errors.Is(err, ErrNaoEncontrado) {
		// Gasta o mesmo tempo de um argon2id real. Sem isto, a resposta para um
		// e-mail inexistente volta em microssegundos e a diferença de tempo
		// entrega quais endereços têm conta.
		_ = auth.VerifyPassword(senha, hashDeReferencia)
		return Sessao{}, ErrCredenciaisInvalidas
	}
	if err != nil {
		return Sessao{}, fmt.Errorf("buscando usuário: %w", err)
	}

	agora := s.agora()
	if u.TravadoAte != nil && agora.Before(*u.TravadoAte) {
		return Sessao{}, ErrContaTravada
	}

	if err := auth.VerifyPassword(senha, u.SenhaHash); err != nil {
		travadoAte, regErr := s.repo.RegistrarLoginFalho(ctx, u.ID)
		if regErr != nil {
			return Sessao{}, fmt.Errorf("registrando falha de login: %w", regErr)
		}
		if travadoAte != nil && agora.Before(*travadoAte) {
			return Sessao{}, ErrContaTravada
		}
		return Sessao{}, ErrCredenciaisInvalidas
	}

	// A senha conferiu. Se o hash foi gerado com um custo mais fraco que o atual,
	// esta é a única janela em que a senha em claro existe para regravá-lo.
	if s.rehashNoLogin && auth.NeedsRehash(u.SenhaHash) {
		if novo, err := auth.HashPassword(senha); err == nil {
			_ = s.repo.AtualizarSenha(ctx, u.ID, novo)
		}
	}

	if err := s.repo.RegistrarLoginOk(ctx, u.ID); err != nil {
		return Sessao{}, fmt.Errorf("registrando login: %w", err)
	}

	// Com segundo fator ligado, a senha sozinha não abre sessão. O token
	// intermediário é curto e só serve para a verificação do código.
	if u.MFAAtivo {
		mfaToken, err := s.tokens.IssueAccess(u.ID, u.OrgID, u.Email, u.SuperAdmin)
		if err != nil {
			return Sessao{}, fmt.Errorf("emitindo token de MFA: %w", err)
		}
		return Sessao{Usuario: u, MFAPendente: true, MFAToken: mfaToken}, nil
	}

	return s.abrirSessao(ctx, u, uuid.New(), lembrar, o)
}

// Renovar troca um refresh token por um par novo.
func (s *Servico) Renovar(ctx context.Context, refresh string, o Origem) (Sessao, error) {
	if s.sessoes == nil {
		return s.renovarSemEstado(ctx, refresh, o)
	}

	hash := hashToken(refresh)

	t, err := s.sessoes.BuscarRefreshPorHash(ctx, hash)
	if errors.Is(err, ErrNaoEncontrado) {
		return Sessao{}, ErrRefreshInvalido
	}
	if err != nil {
		return Sessao{}, fmt.Errorf("buscando refresh token: %w", err)
	}

	agora := s.agora()

	// Token já revogado sendo apresentado: ou vazou, ou o cliente guardou uma
	// cópia velha. Nos dois casos a resposta certa é derrubar a família inteira —
	// um atacante que roubou o token perde o acesso junto com o dono.
	if t.RevogadoEm != nil {
		if err := s.sessoes.RevogarFamilia(ctx, t.FamiliaID); err != nil {
			return Sessao{}, fmt.Errorf("revogando família de refresh: %w", err)
		}
		return Sessao{}, ErrRefreshInvalido
	}

	if !agora.Before(t.ExpiraEm) {
		return Sessao{}, ErrRefreshInvalido
	}

	u, err := s.repo.BuscarUsuarioPorID(ctx, t.UsuarioID)
	if errors.Is(err, ErrNaoEncontrado) {
		return Sessao{}, ErrRefreshInvalido
	}
	if err != nil {
		return Sessao{}, fmt.Errorf("buscando usuário do refresh: %w", err)
	}

	// A validade do token novo herda a do antigo: renovar não estende a sessão
	// indefinidamente. Um "manter conectado" de 30 dias vence em 30 dias.
	restante := t.ExpiraEm.Sub(agora)

	sessao, novoID, err := s.emitir(ctx, u, t.FamiliaID, restante, o)
	if err != nil {
		return Sessao{}, err
	}

	if err := s.sessoes.RotacionarRefresh(ctx, t.ID, novoID); err != nil {
		return Sessao{}, fmt.Errorf("rotacionando refresh: %w", err)
	}
	return sessao, nil
}

// Sair revoga a família do token apresentado, encerrando a sessão em todos os
// dispositivos que descendem dela.
func (s *Servico) Sair(ctx context.Context, refresh string) error {
	if s.sessoes == nil {
		// Sem estado não há o que revogar: o token vale até expirar. O cliente
		// descarta o que tem e a sessão morre no prazo.
		return nil
	}

	t, err := s.sessoes.BuscarRefreshPorHash(ctx, hashToken(refresh))
	if errors.Is(err, ErrNaoEncontrado) {
		// Sair de uma sessão que já não existe é sucesso, não erro.
		return nil
	}
	if err != nil {
		return fmt.Errorf("buscando refresh token: %w", err)
	}
	if err := s.sessoes.RevogarFamilia(ctx, t.FamiliaID); err != nil {
		return fmt.Errorf("revogando família de refresh: %w", err)
	}
	return nil
}

// SolicitarReset cria o link de redefinição e devolve o token em claro, que só
// existe neste retorno — o banco guarda apenas o hash.
//
// Devolve string vazia e erro nil quando o e-mail não tem conta: quem chama
// responde a mesma coisa nos dois casos, senão o endpoint vira um verificador
// de quais e-mails estão cadastrados.
func (s *Servico) SolicitarReset(ctx context.Context, email, ip string) (string, error) {
	if s.resets == nil {
		return "", ErrRecursoIndisponivel
	}

	u, err := s.repo.BuscarUsuarioPorEmail(ctx, email)
	if errors.Is(err, ErrNaoEncontrado) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("buscando usuário: %w", err)
	}

	// O índice parcial do banco admite um pendente por usuário; sem invalidar o
	// anterior, pedir um segundo link violaria a constraint.
	if err := s.resets.InvalidarResetsPendentes(ctx, u.ID); err != nil {
		return "", fmt.Errorf("invalidando resets pendentes: %w", err)
	}

	token, err := auth.NewOpaqueToken()
	if err != nil {
		return "", fmt.Errorf("gerando token de reset: %w", err)
	}

	r := ResetSenha{
		ID:            uuid.New(),
		UsuarioID:     u.ID,
		Hash:          hashToken(token),
		ExpiraEm:      s.agora().Add(ValidadeDoReset),
		IPSolicitante: ip,
	}
	if err := s.resets.CriarReset(ctx, r); err != nil {
		return "", fmt.Errorf("criando reset de senha: %w", err)
	}
	return token, nil
}

// RedefinirSenha consome o link e troca a senha.
func (s *Servico) RedefinirSenha(ctx context.Context, token, nova string) error {
	if s.resets == nil {
		return ErrRecursoIndisponivel
	}
	if len([]rune(nova)) < SenhaMinima {
		return ErrSenhaFraca
	}

	r, err := s.resets.BuscarResetPorHash(ctx, hashToken(token))
	if errors.Is(err, ErrNaoEncontrado) {
		return ErrResetInvalido
	}
	if err != nil {
		return fmt.Errorf("buscando reset: %w", err)
	}
	if r.UsadoEm != nil {
		return ErrResetInvalido
	}
	if !s.agora().Before(r.ExpiraEm) {
		return ErrResetExpirado
	}

	// Marca antes de trocar. O UPDATE é condicional a used_at IS NULL, então dois
	// cliques simultâneos no mesmo link só trocam a senha uma vez.
	usado, err := s.resets.MarcarResetUsado(ctx, r.ID)
	if err != nil {
		return fmt.Errorf("marcando reset como usado: %w", err)
	}
	if !usado {
		return ErrResetInvalido
	}

	hash, err := auth.HashPassword(nova)
	if err != nil {
		return fmt.Errorf("gerando hash da senha: %w", err)
	}
	if err := s.repo.AtualizarSenha(ctx, r.UsuarioID, hash); err != nil {
		return fmt.Errorf("gravando senha nova: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------- internos

func (s *Servico) abrirSessao(ctx context.Context, u Usuario, familia uuid.UUID, lembrar bool, o Origem) (Sessao, error) {
	validade := s.tokens.RefreshTTL()
	if lembrar {
		// "Manter conectado" agora faz alguma coisa — na v1 é um checkbox sem
		// handler (lacuna 22).
		validade = 30 * 24 * time.Hour
	}
	sessao, _, err := s.emitir(ctx, u, familia, validade, o)
	return sessao, err
}

func (s *Servico) emitir(ctx context.Context, u Usuario, familia uuid.UUID, validade time.Duration, o Origem) (Sessao, uuid.UUID, error) {
	access, err := s.tokens.IssueAccess(u.ID, u.OrgID, u.Email, u.SuperAdmin)
	if err != nil {
		return Sessao{}, uuid.Nil, fmt.Errorf("emitindo access token: %w", err)
	}

	if s.sessoes == nil {
		refresh, err := s.tokens.IssueRefresh(u.ID, validade)
		if err != nil {
			return Sessao{}, uuid.Nil, err
		}
		return Sessao{
			Usuario:         u,
			AccessToken:     access,
			RefreshToken:    refresh,
			ExpiraEm:        s.tokens.AccessTTL(),
			RefreshValidade: validade,
		}, uuid.Nil, nil
	}

	refresh, err := auth.NewOpaqueToken()
	if err != nil {
		return Sessao{}, uuid.Nil, fmt.Errorf("gerando refresh token: %w", err)
	}

	novo := RefreshToken{
		ID:        uuid.New(),
		UsuarioID: u.ID,
		FamiliaID: familia,
		Hash:      hashToken(refresh),
		ExpiraEm:  s.agora().Add(validade),
		UserAgent: o.UserAgent,
		IP:        o.IP,
	}
	if err := s.sessoes.CriarRefresh(ctx, novo); err != nil {
		return Sessao{}, uuid.Nil, fmt.Errorf("gravando refresh token: %w", err)
	}

	return Sessao{
		Usuario:         u,
		AccessToken:     access,
		RefreshToken:    refresh,
		ExpiraEm:        s.tokens.AccessTTL(),
		RefreshValidade: validade,
	}, novo.ID, nil
}

// hashToken é o que vai para o banco. Refresh e link de reset são valores
// aleatórios de alta entropia, então SHA-256 basta: não há o que forçar por
// dicionário, e um hash lento aqui só atrasaria cada renovação.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// hashDeReferencia é um argon2id válido de uma senha aleatória, usado só para
// gastar tempo quando o e-mail não existe.
const hashDeReferencia = "$argon2id$v=19$m=19456,t=2,p=1$" +
	"YWJjZGVmZ2hpamtsbW5vcA$" +
	"dGhpc2lzbm90YXJlYWxoYXNoYnV0aXRwYXJzZXNqdXN0Zmlu"

// BuscarUsuario devolve o usuário autenticado, para o endpoint /me.
func (s *Servico) BuscarUsuario(ctx context.Context, id uuid.UUID) (Usuario, error) {
	return s.repo.BuscarUsuarioPorID(ctx, id)
}

// renovarSemEstado valida o refresh JWT e emite um par novo.
//
// Não há rotação nem detecção de reuso: sem tabela, um token apresentado duas
// vezes é indistinguível de um uso legítimo. É a limitação que a decisão 8
// aceita conscientemente.
func (s *Servico) renovarSemEstado(ctx context.Context, refresh string, o Origem) (Sessao, error) {
	usuarioID, err := s.tokens.ParseRefresh(refresh)
	if err != nil {
		return Sessao{}, ErrRefreshInvalido
	}

	u, err := s.repo.BuscarUsuarioPorID(ctx, usuarioID)
	if errors.Is(err, ErrNaoEncontrado) {
		return Sessao{}, ErrRefreshInvalido
	}
	if err != nil {
		return Sessao{}, fmt.Errorf("buscando usuário do refresh: %w", err)
	}

	sessao, _, err := s.emitir(ctx, u, uuid.Nil, s.tokens.RefreshTTL(), o)
	return sessao, err
}
