package acesso

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// Cadastro self-service: a porta de entrada de quem a gente nunca viu.
//
// A regra que sustenta tudo aqui está em docs/desenho-saas.md: quem se cadastra
// vira administrador da PRÓPRIA organização, nunca super admin. Super admin, no
// schema de produção, enxerga a instalação inteira — e um cadastro público que
// emitisse esse papel entregaria os clientes de um pagante a todos os outros.

var (
	// ErrEmailEmUso não deveria vazar para o navegador com este texto. O handler
	// devolve a mesma frase de um cadastro qualquer que falhou, senão a rota
	// pública vira um oráculo que diz quais e-mails têm conta.
	ErrEmailEmUso = errors.New("já existe uma conta com este e-mail")

	ErrNomeVazio     = errors.New("informe seu nome")
	ErrEmpresaVazia  = errors.New("informe o nome da sua empresa")
	ErrEmailInvalido = errors.New("informe um e-mail válido")

	// ErrCadastroIndisponivel aparece onde o serviço subiu sem a porta de
	// cadastro ligada — instalação de agência, por exemplo, que não vende
	// self-service.
	ErrCadastroIndisponivel = errors.New("cadastro self-service não está habilitado nesta instalação")
)

// DuracaoDoTrial é quanto tempo a organização nova tem antes de precisar pagar.
//
// Catorze dias e não sete: o caminho até a primeira conversa passa por conectar
// o Kommo e ler um QR code, e quem se cadastra numa sexta só volta ao assunto na
// segunda. Uma semana viraria trial de três dias úteis.
const DuracaoDoTrial = 14 * 24 * time.Hour

// NovaOrganizacao é o que o cadastro grava.
type NovaOrganizacao struct {
	Empresa   string
	Nome      string
	Email     string
	SenhaHash string
	TrialAte  time.Time
}

// Cadastros grava a organização, o usuário administrador e a primeira conta.
//
// É uma porta só de propósito: as quatro escritas — org, usuário, conta e
// vínculo — precisam cair na mesma transação. Uma organização sem usuário é
// lixo que ninguém consegue acessar; um usuário sem conta entra no painel e
// encontra o vazio.
type Cadastros interface {
	CriarOrganizacao(ctx context.Context, n NovaOrganizacao) (Usuario, error)
	EmailEmUso(ctx context.Context, email string) (bool, error)
}

// ComCadastros liga a porta de cadastro. Sem ela, Cadastrar devolve
// ErrCadastroIndisponivel e a rota responde 501 — em vez de estourar em nil.
func (s *Servico) ComCadastros(c Cadastros) *Servico {
	s.cadastros = c
	return s
}

// Cadastrar cria a organização e já abre a sessão.
//
// Quem acabou de digitar a senha não deveria ter que digitá-la de novo numa tela
// de login: o cadastro devolve o mesmo par de tokens, e o navegador entra
// direto.
func (s *Servico) Cadastrar(ctx context.Context, nome, empresa, email, senha string, o Origem) (Sessao, error) {
	if s.cadastros == nil {
		return Sessao{}, ErrCadastroIndisponivel
	}

	nome = strings.TrimSpace(nome)
	empresa = strings.TrimSpace(empresa)
	// O e-mail é normalizado aqui e não no banco. users.email é único com
	// distinção de maiúsculas, mas a busca do login compara em lower() — sem
	// normalizar na entrada, "Ana@x.com" e "ana@x.com" convivem na tabela e a
	// busca de login passa a devolver duas linhas, quebrando o login DOS DOIS.
	email = strings.ToLower(strings.TrimSpace(email))

	switch {
	case nome == "":
		return Sessao{}, ErrNomeVazio
	case empresa == "":
		return Sessao{}, ErrEmpresaVazia
	case !emailPlausivel(email):
		return Sessao{}, ErrEmailInvalido
	case len([]rune(senha)) < SenhaMinima:
		return Sessao{}, ErrSenhaFraca
	}

	emUso, err := s.cadastros.EmailEmUso(ctx, email)
	if err != nil {
		return Sessao{}, fmt.Errorf("conferindo e-mail: %w", err)
	}
	if emUso {
		return Sessao{}, ErrEmailEmUso
	}

	hash, err := auth.HashPassword(senha)
	if err != nil {
		return Sessao{}, fmt.Errorf("cifrando a senha: %w", err)
	}

	u, err := s.cadastros.CriarOrganizacao(ctx, NovaOrganizacao{
		Empresa:   empresa,
		Nome:      nome,
		Email:     email,
		SenhaHash: hash,
		TrialAte:  s.agora().Add(DuracaoDoTrial),
	})
	if err != nil {
		// A corrida entre a conferência e a gravação existe: dois cadastros
		// simultâneos com o mesmo e-mail passam os dois pela conferência. Quem
		// perde bate na unicidade da tabela, e o repositório traduz para cá.
		if errors.Is(err, ErrEmailEmUso) {
			return Sessao{}, ErrEmailEmUso
		}
		return Sessao{}, fmt.Errorf("criando a organização: %w", err)
	}

	return s.abrirSessao(ctx, u, uuid.New(), false, o)
}

// emailPlausivel não tenta validar e-mail de verdade — isso só o envio faz. Só
// recusa o que claramente não é endereço, para não gravar lixo na tabela.
func emailPlausivel(e string) bool {
	if len(e) < 6 || len(e) > 254 {
		return false
	}
	arroba := strings.IndexByte(e, '@')
	if arroba <= 0 || arroba == len(e)-1 {
		return false
	}
	dominio := e[arroba+1:]
	return strings.Contains(dominio, ".") &&
		!strings.HasPrefix(dominio, ".") &&
		!strings.HasSuffix(dominio, ".") &&
		!strings.Contains(e, " ")
}
