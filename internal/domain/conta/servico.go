// Package conta gerencia as contas de cliente da agência e quem pode o quê
// dentro de cada uma.
package conta

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

var (
	ErrNaoEncontrada  = errors.New("conta não encontrada")
	ErrSemAcesso      = errors.New("você não tem acesso a esta conta")
	ErrSoAdmin        = errors.New("só um administrador da conta pode fazer isso")
	ErrSomenteLeitura = errors.New("seu perfil é somente leitura nesta conta")

	// ErrConfirmacaoNaoConfere protege a exclusão: o usuário digita o nome
	// exato da conta. É a mesma salvaguarda da v1, e vale mantê-la — apagar uma
	// conta leva junto conversas, resumos e credenciais.
	ErrConfirmacaoNaoConfere = errors.New("o nome digitado não confere — nada foi apagado")

	ErrSubdominioObrigatorio = errors.New("informe o subdomínio do Kommo")
	ErrTokenObrigatorio      = errors.New("informe o token de integração do Kommo")
	ErrNomeObrigatorio       = errors.New("dê um nome para a conta")
	ErrSubdominioInvalido    = errors.New("o subdomínio tem só o nome da conta, sem .kommo.com")
	ErrTokenRecusado         = errors.New("o Kommo recusou este token — gere um novo em Configurações → Integrações")
)

// Modo distingue a conta que tem CRM da que só tem WhatsApp.
type Modo string

const (
	ModoKommo Modo = "kommo"
	ModoSolo  Modo = "solo"
)

// Conta é o cliente atendido pela agência.
type Conta struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	Nome        string
	Modo        Modo
	Subdominio  string
	Cor         string
	Iniciais    string
	StatusKommo string
	StatusZap   string
	TokenHint   string
	UltimoSync  *time.Time
	CriadaEm    time.Time

	// Papel é o papel de quem consultou, não um atributo da conta.
	Papel auth.Role
	// AgenteAtivo e ConversasHoje são agregados que a tela de contas mostra.
	// A v1 exibe traço nessas colunas (lacuna 05).
	AgenteAtivo   bool
	ConversasHoje int
}

// Vinculo é a participação de um usuário numa conta.
type Vinculo struct {
	UsuarioID uuid.UUID
	ContaID   uuid.UUID
	Papel     auth.Role
	Nome      string
	Email     string
}

// NovaConta são os dados de criação.
type NovaConta struct {
	Nome       string
	Modo       Modo
	Subdominio string
	Token      string
	Cor        string
	Iniciais   string
}

// ---------------------------------------------------------------- portas

type Repositorio interface {
	ListarDoUsuario(ctx context.Context, usuarioID uuid.UUID) ([]Conta, error)
	Buscar(ctx context.Context, id uuid.UUID) (Conta, error)
	PapelDoUsuario(ctx context.Context, usuarioID, contaID uuid.UUID) (auth.Role, error)
	PapeisDoUsuario(ctx context.Context, usuarioID uuid.UUID) ([]Vinculo, error)
	// CriarComAdmin grava a conta e o vínculo do criador na MESMA transação.
	//
	// Separados, uma falha no vínculo deixa a conta órfã: sem dono, invisível
	// para todo mundo, e ainda segurando o subdomínio no índice único — o
	// usuário não consegue criar de novo e não enxerga o motivo.
	CriarComAdmin(ctx context.Context, orgID, criadorID uuid.UUID, n NovaConta, tokenCifrado []byte, hint string) (Conta, error)
	Vincular(ctx context.Context, usuarioID, contaID uuid.UUID, papel auth.Role) error
	Apagar(ctx context.Context, id uuid.UUID) error
}

// Cofre cifra os segredos de tenant. É a porta para platform/crypto, declarada
// aqui para o domínio não depender da implementação.
type Cofre interface {
	Selar(texto []byte, aad string) ([]byte, error)
	Dica(segredo string) string
}

// TestadorKommo confere um token contra o CRM antes de gravá-lo.
//
// Existe como porta separada porque o teste acontece ANTES de a conta existir —
// não há conta para instanciar um KommoClient contra.
type TestadorKommo interface {
	Testar(ctx context.Context, subdominio, token string) (account.Retrato, error)
}

// ---------------------------------------------------------------- serviço

type Servico struct {
	repo  Repositorio
	cofre Cofre
	kommo TestadorKommo
}

func NovoServico(repo Repositorio, cofre Cofre, kommo TestadorKommo) *Servico {
	return &Servico{repo: repo, cofre: cofre, kommo: kommo}
}

// Listar devolve as contas que o usuário enxerga.
func (s *Servico) Listar(ctx context.Context, usuarioID uuid.UUID) ([]Conta, error) {
	contas, err := s.repo.ListarDoUsuario(ctx, usuarioID)
	if err != nil {
		return nil, fmt.Errorf("listando contas do usuário: %w", err)
	}
	return contas, nil
}

// Buscar devolve uma conta, conferindo o acesso antes.
func (s *Servico) Buscar(ctx context.Context, usuarioID, contaID uuid.UUID) (Conta, error) {
	papel, err := s.Autorizar(ctx, usuarioID, contaID)
	if err != nil {
		return Conta{}, err
	}

	c, err := s.repo.Buscar(ctx, contaID)
	if err != nil {
		return Conta{}, err
	}
	c.Papel = papel
	return c, nil
}

// Autorizar resolve o papel do usuário na conta.
//
// É o portão de toda rota com escopo de conta. Devolver ErrSemAcesso e não
// ErrNaoEncontrada seria vazar a existência da conta; por isso os dois casos
// respondem a mesma coisa mais acima.
func (s *Servico) Autorizar(ctx context.Context, usuarioID, contaID uuid.UUID) (auth.Role, error) {
	papel, err := s.repo.PapelDoUsuario(ctx, usuarioID, contaID)
	if errors.Is(err, ErrNaoEncontrada) {
		return "", ErrSemAcesso
	}
	if err != nil {
		return "", fmt.Errorf("resolvendo papel na conta: %w", err)
	}
	return papel, nil
}

// AutorizarEscrita exige um papel que altera dados.
func (s *Servico) AutorizarEscrita(ctx context.Context, usuarioID, contaID uuid.UUID) error {
	papel, err := s.Autorizar(ctx, usuarioID, contaID)
	if err != nil {
		return err
	}
	if !papel.PodeEscrever() {
		return ErrSomenteLeitura
	}
	return nil
}

// AutorizarAdmin exige papel de administrador.
func (s *Servico) AutorizarAdmin(ctx context.Context, usuarioID, contaID uuid.UUID) error {
	papel, err := s.Autorizar(ctx, usuarioID, contaID)
	if err != nil {
		return err
	}
	if !papel.EhAdmin() {
		return ErrSoAdmin
	}
	return nil
}

// Permissoes lista o que o usuário pode fazer em cada conta.
//
// A v1 só descobre isso levando 403 da API (lacuna 24). Aqui a interface
// recebe a lista e esconde o que não cabe antes de o usuário clicar.
func (s *Servico) Permissoes(ctx context.Context, usuarioID uuid.UUID) ([]Vinculo, error) {
	v, err := s.repo.PapeisDoUsuario(ctx, usuarioID)
	if err != nil {
		return nil, fmt.Errorf("listando papéis do usuário: %w", err)
	}
	return v, nil
}

// TestarKommo confere subdomínio e token contra o CRM.
func (s *Servico) TestarKommo(ctx context.Context, subdominio, token string) (account.Retrato, error) {
	sub, err := NormalizarSubdominio(subdominio)
	if err != nil {
		return account.Retrato{}, err
	}
	if strings.TrimSpace(token) == "" {
		return account.Retrato{}, ErrTokenObrigatorio
	}

	r, err := s.kommo.Testar(ctx, sub, token)
	if errors.Is(err, account.ErrTokenRecusado) {
		return account.Retrato{}, ErrTokenRecusado
	}
	if err != nil {
		return account.Retrato{}, err
	}
	return r, nil
}

// Criar abre uma conta nova e vincula quem criou como administrador.
//
// No modo Kommo o token é testado contra o CRM ANTES de qualquer escrita. É o
// comportamento da v1 e está certo: guardar um token que o Kommo recusa produz
// exatamente a falha silenciosa que o plano descreve — as escritas param, os
// seletores esvaziam e ninguém é avisado.
func (s *Servico) Criar(ctx context.Context, criadorID, orgID uuid.UUID, n NovaConta) (Conta, error) {
	n.Nome = strings.TrimSpace(n.Nome)
	if n.Nome == "" {
		return Conta{}, ErrNomeObrigatorio
	}
	if n.Iniciais == "" {
		n.Iniciais = Iniciais(n.Nome)
	}
	if n.Cor == "" {
		n.Cor = "#2563EB"
	}

	var cifrado []byte
	var hint string

	if n.Modo == ModoKommo {
		sub, err := NormalizarSubdominio(n.Subdominio)
		if err != nil {
			return Conta{}, err
		}
		n.Subdominio = sub

		if strings.TrimSpace(n.Token) == "" {
			return Conta{}, ErrTokenObrigatorio
		}
		if _, err := s.TestarKommo(ctx, sub, n.Token); err != nil {
			return Conta{}, err
		}

		// O aad amarra o segredo ao dono. Como a conta ainda não tem id, usamos
		// o subdomínio: é único por org e não muda depois de criada.
		cifrado, err = s.cofre.Selar([]byte(n.Token), "kommo:"+sub)
		if err != nil {
			return Conta{}, fmt.Errorf("cifrando token do Kommo: %w", err)
		}
		hint = s.cofre.Dica(n.Token)
	}

	c, err := s.repo.CriarComAdmin(ctx, orgID, criadorID, n, cifrado, hint)
	if err != nil {
		return Conta{}, fmt.Errorf("criando conta: %w", err)
	}
	c.Papel = auth.RoleAdmin
	return c, nil
}

// Apagar remove a conta e tudo que pende dela.
//
// Exige papel de admin e o nome exato digitado. A comparação ignora espaços nas
// pontas mas não a caixa: "clínica sorriso" não apaga "Clínica Sorriso".
func (s *Servico) Apagar(ctx context.Context, usuarioID, contaID uuid.UUID, confirmacao string) error {
	if err := s.AutorizarAdmin(ctx, usuarioID, contaID); err != nil {
		return err
	}

	c, err := s.repo.Buscar(ctx, contaID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(confirmacao) != c.Nome {
		return ErrConfirmacaoNaoConfere
	}

	if err := s.repo.Apagar(ctx, contaID); err != nil {
		return fmt.Errorf("apagando conta: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------- auxiliares

var reSubdominio = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

// NormalizarSubdominio aceita o que o usuário costuma colar e devolve só o nome.
//
// Na prática vem de tudo: "minhaempresa", "minhaempresa.kommo.com",
// "https://minhaempresa.kommo.com/". Rejeitar em vez de limpar só gera suporte.
func NormalizarSubdominio(bruto string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(bruto))
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".kommo.com")
	s = strings.TrimSuffix(s, ".amocrm.com")

	if s == "" {
		return "", ErrSubdominioObrigatorio
	}
	if !reSubdominio.MatchString(s) {
		return "", ErrSubdominioInvalido
	}
	return s, nil
}

// Iniciais deriva o avatar textual da conta a partir do nome.
func Iniciais(nome string) string {
	campos := strings.Fields(nome)

	var b strings.Builder
	for _, c := range campos {
		for _, r := range c {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				b.WriteRune(unicode.ToUpper(r))
				break
			}
		}
		if b.Len() >= 2 {
			break
		}
	}

	if b.Len() == 0 {
		return "?"
	}
	return b.String()
}

// PermissoesDoPapel traduz o papel na lista que a interface usa para esconder
// controles. Os nomes espelham as operações do contrato.
func PermissoesDoPapel(p auth.Role) []string {
	leitura := []string{
		"account:read", "conversation:read", "automation:read",
		"cadence:read", "summary:read", "settings:read",
	}
	escrita := append(append([]string{}, leitura...),
		"conversation:write", "conversation:takeover",
		"automation:write", "cadence:write", "agent:write",
		"field:write", "pipeline:write", "sync:run",
		// Importar planilha é escrita em massa nos leads, mas é operação do
		// dia a dia (a lista da feira, a base do cliente) — operador importa.
		"lead:import",
	)
	admin := append(append([]string{}, escrita...),
		"account:delete", "account:replicate", "settings:write",
		"member:manage", "conversation:delete", "data:export",
	)

	switch p {
	case auth.RoleAdmin:
		return admin
	case auth.RoleOperator:
		return escrita
	default:
		return leitura
	}
}

// AutorizarLeitura confere que o usuário enxerga a conta. É o que o inbox e as
// demais telas de escopo de conta chamam antes de qualquer leitura.
func (s *Servico) AutorizarLeitura(ctx context.Context, usuarioID, contaID uuid.UUID) error {
	_, err := s.Autorizar(ctx, usuarioID, contaID)
	return err
}

// PermissoesDaOrg é o que o usuário pode fazer FORA de uma conta específica.
//
// Existe porque conectar uma conta nova não tem conta onde conferir papel: a
// permissão precisa vir da organização. Enquanto o modelo era só por conta, o
// handler não tinha o que consultar e acabava deixando qualquer autenticado
// criar — incluindo viewer.
//
// A régua: super admin, ou admin em ao menos uma conta. Operador e viewer ficam
// de fora porque conectar cliente novo cria custo — de plataforma e de consumo
// de IA — e isso é decisão de quem responde pela agência, não da operação do dia
// a dia.
func PermissoesDaOrg(superAdmin bool, vinculos []Vinculo) []string {
	if podeCriarConta(superAdmin, vinculos) {
		return []string{"account:create"}
	}
	return []string{}
}

// PodeCriarConta é a mesma régua, para o handler barrar. Handler e listagem de
// permissões leem daqui: se divergirem, a tela esconde o botão que a API aceita,
// ou pior, mostra o que ela recusa.
func PodeCriarConta(superAdmin bool, vinculos []Vinculo) bool {
	return podeCriarConta(superAdmin, vinculos)
}

func podeCriarConta(superAdmin bool, vinculos []Vinculo) bool {
	if superAdmin {
		return true
	}
	for _, v := range vinculos {
		if v.Papel == auth.RoleAdmin {
			return true
		}
	}
	return false
}
