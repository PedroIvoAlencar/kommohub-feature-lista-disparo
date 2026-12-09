package conta

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// ---------------------------------------------------------------- dublês

type repoFalso struct {
	contas   map[uuid.UUID]Conta
	papeis   map[string]auth.Role
	criadas  []NovaConta
	cifrados [][]byte
	apagadas []uuid.UUID
	vinculos []Vinculo
}

func novoRepo() *repoFalso {
	return &repoFalso{contas: map[uuid.UUID]Conta{}, papeis: map[string]auth.Role{}}
}

func chave(u, c uuid.UUID) string { return u.String() + ":" + c.String() }

func (r *repoFalso) ListarDoUsuario(context.Context, uuid.UUID) ([]Conta, error) {
	out := make([]Conta, 0, len(r.contas))
	for _, c := range r.contas {
		out = append(out, c)
	}
	return out, nil
}

func (r *repoFalso) Buscar(_ context.Context, id uuid.UUID) (Conta, error) {
	c, ok := r.contas[id]
	if !ok {
		return Conta{}, ErrNaoEncontrada
	}
	return c, nil
}

func (r *repoFalso) PapelDoUsuario(_ context.Context, u, c uuid.UUID) (auth.Role, error) {
	p, ok := r.papeis[chave(u, c)]
	if !ok {
		return "", ErrNaoEncontrada
	}
	return p, nil
}

func (r *repoFalso) PapeisDoUsuario(context.Context, uuid.UUID) ([]Vinculo, error) {
	return r.vinculos, nil
}

func (r *repoFalso) CriarComAdmin(_ context.Context, orgID, criadorID uuid.UUID, n NovaConta, cifrado []byte, hint string) (Conta, error) {
	r.criadas = append(r.criadas, n)
	r.cifrados = append(r.cifrados, cifrado)

	c := Conta{
		ID: uuid.New(), OrgID: orgID, Nome: n.Nome, Modo: n.Modo,
		Subdominio: n.Subdominio, Cor: n.Cor, Iniciais: n.Iniciais, TokenHint: hint,
	}
	r.contas[c.ID] = c
	r.papeis[chave(criadorID, c.ID)] = auth.RoleAdmin
	return c, nil
}

func (r *repoFalso) Vincular(_ context.Context, u, c uuid.UUID, p auth.Role) error {
	r.papeis[chave(u, c)] = p
	return nil
}

func (r *repoFalso) Apagar(_ context.Context, id uuid.UUID) error {
	r.apagadas = append(r.apagadas, id)
	delete(r.contas, id)
	return nil
}

type cofreFalso struct{ selados []string }

func (c *cofreFalso) Selar(texto []byte, aad string) ([]byte, error) {
	c.selados = append(c.selados, aad)
	// Devolve algo que NÃO é o texto puro, para o teste conseguir afirmar isso.
	return append([]byte("selado:"), texto...), nil
}
func (c *cofreFalso) Dica(s string) string {
	if len(s) <= 4 {
		return "····"
	}
	return "····" + s[len(s)-4:]
}

type kommoFalso struct {
	retrato  account.Retrato
	err      error
	chamadas int
}

func (k *kommoFalso) Testar(context.Context, string, string) (account.Retrato, error) {
	k.chamadas++
	return k.retrato, k.err
}

func montar() (*Servico, *repoFalso, *cofreFalso, *kommoFalso) {
	repo, cofre := novoRepo(), &cofreFalso{}
	kommo := &kommoFalso{retrato: account.Retrato{Nome: "Clínica Teste", Usuarios: 4, Leads: 120}}
	return NovoServico(repo, cofre, kommo), repo, cofre, kommo
}

// ---------------------------------------------------------------- subdomínio

func TestNormalizarSubdominio(t *testing.T) {
	casos := []struct{ entrada, esperado string }{
		{"minhaempresa", "minhaempresa"},
		{"MinhaEmpresa", "minhaempresa"},
		{"  minhaempresa  ", "minhaempresa"},
		{"minhaempresa.kommo.com", "minhaempresa"},
		{"https://minhaempresa.kommo.com", "minhaempresa"},
		{"https://minhaempresa.kommo.com/", "minhaempresa"},
		{"http://minhaempresa.amocrm.com", "minhaempresa"},
		{"clinica-sorriso", "clinica-sorriso"},
	}
	for _, c := range casos {
		got, err := NormalizarSubdominio(c.entrada)
		if err != nil {
			t.Errorf("NormalizarSubdominio(%q) devolveu erro: %v", c.entrada, err)
			continue
		}
		if got != c.esperado {
			t.Errorf("NormalizarSubdominio(%q) = %q, esperava %q", c.entrada, got, c.esperado)
		}
	}
}

func TestNormalizarSubdominioRecusaLixo(t *testing.T) {
	for _, entrada := range []string{"", "  ", ".kommo.com", "a", "-abc", "abc-", "com espaço", "tem_underscore"} {
		if got, err := NormalizarSubdominio(entrada); err == nil {
			t.Errorf("aceitou subdomínio inválido %q → %q", entrada, got)
		}
	}
}

func TestIniciais(t *testing.T) {
	casos := map[string]string{
		"Clínica Sorriso Prime": "CS",
		"Vetor":                 "V",
		"agência vetor digital": "AV",
		"  ":                    "?",
		"3M Brasil":             "3B",
	}
	for nome, esperado := range casos {
		if got := Iniciais(nome); got != esperado {
			t.Errorf("Iniciais(%q) = %q, esperava %q", nome, got, esperado)
		}
	}
}

// ---------------------------------------------------------------- criação

func TestCriarContaKommoTestaOTokenAntesDeGravar(t *testing.T) {
	s, repo, _, kommo := montar()
	criador, org := uuid.New(), uuid.New()

	c, err := s.Criar(context.Background(), criador, org, NovaConta{
		Nome: "Clínica Sorriso", Modo: ModoKommo,
		Subdominio: "https://sorriso.kommo.com/", Token: "tok-de-longa-duracao",
	})
	if err != nil {
		t.Fatalf("Criar: %v", err)
	}

	if kommo.chamadas != 1 {
		t.Errorf("o token foi testado %d vezes, esperava 1", kommo.chamadas)
	}
	if c.Subdominio != "sorriso" {
		t.Errorf("subdomínio gravado = %q, esperava normalizado", c.Subdominio)
	}
	if c.Iniciais != "CS" {
		t.Errorf("iniciais = %q", c.Iniciais)
	}
	if repo.papeis[chave(criador, c.ID)] != auth.RoleAdmin {
		t.Error("quem criou a conta não virou admin dela")
	}
}

// Se o Kommo recusa o token, nada pode ser gravado. Guardar uma conta com token
// inválido é a falha silenciosa da v1: as escritas param e ninguém é avisado.
func TestCriarContaNaoGravaComTokenRecusado(t *testing.T) {
	s, repo, _, kommo := montar()
	kommo.err = account.ErrTokenRecusado

	_, err := s.Criar(context.Background(), uuid.New(), uuid.New(), NovaConta{
		Nome: "Clínica Sorriso", Modo: ModoKommo, Subdominio: "sorriso", Token: "tok-ruim",
	})
	if !errors.Is(err, ErrTokenRecusado) {
		t.Fatalf("devolveu %v, esperava ErrTokenRecusado", err)
	}
	if len(repo.criadas) != 0 {
		t.Fatal("gravou a conta apesar de o Kommo ter recusado o token")
	}
}

// O token nunca pode chegar em claro ao repositório.
func TestCriarContaCifraOToken(t *testing.T) {
	s, repo, cofre, _ := montar()

	const token = "tok-secreto-de-longa-duracao"
	c, err := s.Criar(context.Background(), uuid.New(), uuid.New(), NovaConta{
		Nome: "Clínica", Modo: ModoKommo, Subdominio: "clinica", Token: token,
	})
	if err != nil {
		t.Fatalf("Criar: %v", err)
	}

	if len(cofre.selados) != 1 {
		t.Fatalf("o cofre foi usado %d vezes", len(cofre.selados))
	}
	if cofre.selados[0] != "kommo:clinica" {
		t.Errorf("aad = %q — precisa amarrar o segredo ao dono", cofre.selados[0])
	}
	if string(repo.cifrados[0]) == token {
		t.Fatal("o token foi para o repositório em claro")
	}
	if c.TokenHint == token {
		t.Fatal("a dica é o token inteiro")
	}
}

// Conta só de WhatsApp não tem CRM: não pede subdomínio, nem token, nem toca
// no Kommo.
func TestCriarContaSoloNaoTocaNoKommo(t *testing.T) {
	s, repo, cofre, kommo := montar()

	c, err := s.Criar(context.Background(), uuid.New(), uuid.New(), NovaConta{
		Nome: "Studio Nove", Modo: ModoSolo,
	})
	if err != nil {
		t.Fatalf("Criar: %v", err)
	}
	if kommo.chamadas != 0 {
		t.Error("testou o Kommo numa conta sem CRM")
	}
	if len(cofre.selados) != 0 {
		t.Error("cifrou algo numa conta sem token")
	}
	if c.Modo != ModoSolo || repo.cifrados[0] != nil {
		t.Error("conta solo gravou token")
	}
}

func TestCriarContaExigeNome(t *testing.T) {
	s, _, _, _ := montar()
	if _, err := s.Criar(context.Background(), uuid.New(), uuid.New(), NovaConta{Nome: "   ", Modo: ModoSolo}); !errors.Is(err, ErrNomeObrigatorio) {
		t.Fatalf("devolveu %v", err)
	}
}

func TestCriarContaKommoExigeToken(t *testing.T) {
	s, _, _, _ := montar()
	_, err := s.Criar(context.Background(), uuid.New(), uuid.New(), NovaConta{
		Nome: "X", Modo: ModoKommo, Subdominio: "x-empresa",
	})
	if !errors.Is(err, ErrTokenObrigatorio) {
		t.Fatalf("devolveu %v", err)
	}
}

// ---------------------------------------------------------------- autorização

func TestAutorizacaoPorPapel(t *testing.T) {
	s, repo, _, _ := montar()
	ctx := context.Background()
	conta := uuid.New()

	admin, operador, leitor, estranho := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	repo.papeis[chave(admin, conta)] = auth.RoleAdmin
	repo.papeis[chave(operador, conta)] = auth.RoleOperator
	repo.papeis[chave(leitor, conta)] = auth.RoleViewer

	if err := s.AutorizarEscrita(ctx, admin, conta); err != nil {
		t.Errorf("admin não pode escrever: %v", err)
	}
	if err := s.AutorizarEscrita(ctx, operador, conta); err != nil {
		t.Errorf("operador não pode escrever: %v", err)
	}
	if err := s.AutorizarEscrita(ctx, leitor, conta); !errors.Is(err, ErrSomenteLeitura) {
		t.Errorf("leitor escreveu: %v", err)
	}
	if err := s.AutorizarAdmin(ctx, operador, conta); !errors.Is(err, ErrSoAdmin) {
		t.Errorf("operador passou como admin: %v", err)
	}
	if _, err := s.Autorizar(ctx, estranho, conta); !errors.Is(err, ErrSemAcesso) {
		t.Errorf("estranho entrou: %v", err)
	}
}

// ---------------------------------------------------------------- exclusão

func TestApagarExigeNomeExato(t *testing.T) {
	s, repo, _, _ := montar()
	ctx := context.Background()

	admin := uuid.New()
	c := Conta{ID: uuid.New(), Nome: "Clínica Sorriso"}
	repo.contas[c.ID] = c
	repo.papeis[chave(admin, c.ID)] = auth.RoleAdmin

	for _, errado := range []string{"", "clínica sorriso", "Clinica Sorriso", "Clínica"} {
		if err := s.Apagar(ctx, admin, c.ID, errado); !errors.Is(err, ErrConfirmacaoNaoConfere) {
			t.Errorf("confirmação %q foi aceita: %v", errado, err)
		}
	}
	if len(repo.apagadas) != 0 {
		t.Fatal("apagou com confirmação errada")
	}

	// Espaço nas pontas é do teclado, não da intenção.
	if err := s.Apagar(ctx, admin, c.ID, "  Clínica Sorriso  "); err != nil {
		t.Fatalf("recusou a confirmação correta: %v", err)
	}
	if len(repo.apagadas) != 1 {
		t.Fatal("não apagou com a confirmação correta")
	}
}

func TestApagarSoAdmin(t *testing.T) {
	s, repo, _, _ := montar()

	operador := uuid.New()
	c := Conta{ID: uuid.New(), Nome: "Clínica"}
	repo.contas[c.ID] = c
	repo.papeis[chave(operador, c.ID)] = auth.RoleOperator

	if err := s.Apagar(context.Background(), operador, c.ID, "Clínica"); !errors.Is(err, ErrSoAdmin) {
		t.Fatalf("devolveu %v", err)
	}
	if len(repo.apagadas) != 0 {
		t.Fatal("operador apagou a conta")
	}
}

// ---------------------------------------------------------------- permissões

func TestPermissoesCrescemComOPapel(t *testing.T) {
	leitor := PermissoesDoPapel(auth.RoleViewer)
	operador := PermissoesDoPapel(auth.RoleOperator)
	admin := PermissoesDoPapel(auth.RoleAdmin)

	if len(leitor) >= len(operador) || len(operador) >= len(admin) {
		t.Fatalf("as permissões não são cumulativas: %d, %d, %d", len(leitor), len(operador), len(admin))
	}

	contem := func(lista []string, p string) bool {
		for _, x := range lista {
			if x == p {
				return true
			}
		}
		return false
	}

	if contem(leitor, "conversation:write") {
		t.Error("leitor pode escrever conversa")
	}
	if contem(operador, "account:delete") {
		t.Error("operador pode apagar conta")
	}
	if !contem(admin, "account:delete") {
		t.Error("admin não pode apagar conta")
	}
	// Toda permissão de leitura sobrevive nos papéis maiores.
	for _, p := range leitor {
		if !contem(operador, p) || !contem(admin, p) {
			t.Errorf("a permissão %q some num papel maior", p)
		}
	}
}

// Conectar conta nova é ação de ORGANIZAÇÃO: não existe conta onde conferir
// papel. Enquanto o modelo era só por conta, o handler não tinha o que
// consultar e aceitava qualquer autenticado — inclusive viewer.
func TestQuemPodeConectarContaNova(t *testing.T) {
	admin := []Vinculo{{Papel: auth.RoleAdmin}}
	operador := []Vinculo{{Papel: auth.RoleOperator}}
	viewer := []Vinculo{{Papel: auth.RoleViewer}}
	varios := []Vinculo{{Papel: auth.RoleViewer}, {Papel: auth.RoleOperator}, {Papel: auth.RoleAdmin}}

	casos := []struct {
		nome     string
		super    bool
		vinculos []Vinculo
		pode     bool
	}{
		{"super admin sem vínculo nenhum", true, nil, true},
		{"admin em uma conta", false, admin, true},
		{"admin em uma de várias", false, varios, true},
		{"operador do dia a dia", false, operador, false},
		{"viewer", false, viewer, false},
		{"usuário sem vínculo", false, nil, false},
	}
	for _, c := range casos {
		if got := PodeCriarConta(c.super, c.vinculos); got != c.pode {
			t.Errorf("%s: pode=%v, queria %v", c.nome, got, c.pode)
		}
		// A listagem que a tela lê precisa concordar com a tranca do handler —
		// divergir esconde botão que a API aceita, ou mostra o que ela recusa.
		perms := PermissoesDaOrg(c.super, c.vinculos)
		temCriar := false
		for _, p := range perms {
			if p == "account:create" {
				temCriar = true
			}
		}
		if temCriar != c.pode {
			t.Errorf("%s: a permissão da org discorda da tranca do handler", c.nome)
		}
	}
}
