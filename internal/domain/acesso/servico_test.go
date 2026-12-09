package acesso

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// ---------------------------------------------------------------- repo falso

type repoFalso struct {
	usuarios  map[string]Usuario
	porID     map[uuid.UUID]Usuario
	refresh   map[string]RefreshToken // chave: hash em hex
	resets    map[string]ResetSenha
	travaAte  *time.Time
	falhas    int
	loginsOk  int
	senhasSet map[uuid.UUID]string
}

func novoRepo() *repoFalso {
	return &repoFalso{
		usuarios:  map[string]Usuario{},
		porID:     map[uuid.UUID]Usuario{},
		refresh:   map[string]RefreshToken{},
		resets:    map[string]ResetSenha{},
		senhasSet: map[uuid.UUID]string{},
	}
}

func (r *repoFalso) add(u Usuario) Usuario {
	r.usuarios[u.Email] = u
	r.porID[u.ID] = u
	return u
}

func chave(h []byte) string { return string(h) }

func (r *repoFalso) BuscarUsuarioPorEmail(_ context.Context, email string) (Usuario, error) {
	u, ok := r.usuarios[email]
	if !ok {
		return Usuario{}, ErrNaoEncontrado
	}
	u.TravadoAte = r.travaAte
	return u, nil
}

func (r *repoFalso) BuscarUsuarioPorID(_ context.Context, id uuid.UUID) (Usuario, error) {
	u, ok := r.porID[id]
	if !ok {
		return Usuario{}, ErrNaoEncontrado
	}
	return u, nil
}

func (r *repoFalso) RegistrarLoginOk(_ context.Context, _ uuid.UUID) error {
	r.loginsOk++
	r.falhas = 0
	return nil
}

func (r *repoFalso) RegistrarLoginFalho(_ context.Context, _ uuid.UUID) (*time.Time, error) {
	r.falhas++
	if r.falhas >= 5 {
		t := time.Now().Add(time.Minute)
		r.travaAte = &t
		return &t, nil
	}
	return nil, nil
}

func (r *repoFalso) AtualizarSenha(_ context.Context, id uuid.UUID, hash string) error {
	r.senhasSet[id] = hash
	u := r.porID[id]
	u.SenhaHash = hash
	r.porID[id] = u
	r.usuarios[u.Email] = u
	return nil
}

func (r *repoFalso) CriarRefresh(_ context.Context, t RefreshToken) error {
	r.refresh[chave(t.Hash)] = t
	return nil
}

func (r *repoFalso) BuscarRefreshPorHash(_ context.Context, h []byte) (RefreshToken, error) {
	t, ok := r.refresh[chave(h)]
	if !ok {
		return RefreshToken{}, ErrNaoEncontrado
	}
	return t, nil
}

func (r *repoFalso) RotacionarRefresh(_ context.Context, antigoID, _ uuid.UUID) error {
	for k, t := range r.refresh {
		if t.ID == antigoID {
			agora := time.Now()
			t.RevogadoEm = &agora
			r.refresh[k] = t
			return nil
		}
	}
	return ErrNaoEncontrado
}

func (r *repoFalso) RevogarFamilia(_ context.Context, familia uuid.UUID) error {
	agora := time.Now()
	for k, t := range r.refresh {
		if t.FamiliaID == familia && t.RevogadoEm == nil {
			t.RevogadoEm = &agora
			r.refresh[k] = t
		}
	}
	return nil
}

func (r *repoFalso) InvalidarResetsPendentes(_ context.Context, uid uuid.UUID) error {
	agora := time.Now()
	for k, x := range r.resets {
		if x.UsuarioID == uid && x.UsadoEm == nil {
			x.UsadoEm = &agora
			r.resets[k] = x
		}
	}
	return nil
}

func (r *repoFalso) CriarReset(_ context.Context, x ResetSenha) error {
	r.resets[chave(x.Hash)] = x
	return nil
}

func (r *repoFalso) BuscarResetPorHash(_ context.Context, h []byte) (ResetSenha, error) {
	x, ok := r.resets[chave(h)]
	if !ok {
		return ResetSenha{}, ErrNaoEncontrado
	}
	return x, nil
}

func (r *repoFalso) MarcarResetUsado(_ context.Context, id uuid.UUID) (bool, error) {
	for k, x := range r.resets {
		if x.ID == id {
			if x.UsadoEm != nil {
				return false, nil
			}
			agora := time.Now()
			x.UsadoEm = &agora
			r.resets[k] = x
			return true, nil
		}
	}
	return false, nil
}

// ---------------------------------------------------------------- helpers

func montar(t *testing.T) (*Servico, *repoFalso, Usuario, string) {
	t.Helper()

	const senha = "senha-de-teste-boa"
	hash, err := auth.HashPassword(senha)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	repo := novoRepo()
	u := repo.add(Usuario{
		ID:        uuid.New(),
		OrgID:     uuid.New(),
		Email:     "ana@empresa.com.br",
		Nome:      "Ana",
		SenhaHash: hash,
	})

	s := NovoServico(repo, auth.NewIssuer("segredo-de-teste-com-tamanho-bom", 15*time.Minute, 168*time.Hour))
	return s, repo, u, senha
}

// ---------------------------------------------------------------- login

func TestLoginComSenhaCorreta(t *testing.T) {
	s, repo, u, senha := montar(t)

	sessao, err := s.Login(context.Background(), u.Email, senha, false, Origem{IP: "1.2.3.4"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if sessao.AccessToken == "" || sessao.RefreshToken == "" {
		t.Fatal("sessão veio sem tokens")
	}
	if repo.loginsOk != 1 {
		t.Errorf("logins registrados = %d, esperava 1", repo.loginsOk)
	}
}

// A mensagem para e-mail inexistente e para senha errada precisa ser a mesma:
// distinguir as duas transforma o login num verificador de quais e-mails têm conta.
func TestLoginNaoDistingueEmailInexistenteDeSenhaErrada(t *testing.T) {
	s, _, u, _ := montar(t)
	ctx := context.Background()

	_, errSenha := s.Login(ctx, u.Email, "senha-errada-mas-longa", false, Origem{})
	_, errEmail := s.Login(ctx, "ninguem@lugar.nenhum", "senha-errada-mas-longa", false, Origem{})

	if !errors.Is(errSenha, ErrCredenciaisInvalidas) {
		t.Errorf("senha errada devolveu %v", errSenha)
	}
	if !errors.Is(errEmail, ErrCredenciaisInvalidas) {
		t.Errorf("e-mail inexistente devolveu %v", errEmail)
	}
}

// O hash de referência precisa ser válido: se VerifyPassword desistir cedo por
// não conseguir parseá-lo, o e-mail inexistente responde rápido demais e o
// tempo de resposta entrega quais endereços existem.
func TestHashDeReferenciaGastaTempoComparavel(t *testing.T) {
	real, err := auth.HashPassword("qualquer coisa")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	t0 := time.Now()
	_ = auth.VerifyPassword("tentativa", hashDeReferencia)
	dRef := time.Since(t0)

	t1 := time.Now()
	_ = auth.VerifyPassword("tentativa", real)
	dReal := time.Since(t1)

	if dRef < dReal/4 {
		t.Fatalf("o hash de referência é rápido demais (%v contra %v) — provavelmente não parseia, "+
			"e o tempo de resposta vira um oráculo de e-mails cadastrados", dRef, dReal)
	}
}

func TestLoginTravaDepoisDeCincoFalhas(t *testing.T) {
	s, _, u, senha := montar(t)
	ctx := context.Background()

	for i := range 4 {
		if _, err := s.Login(ctx, u.Email, "errada-mas-longa", false, Origem{}); !errors.Is(err, ErrCredenciaisInvalidas) {
			t.Fatalf("tentativa %d devolveu %v", i+1, err)
		}
	}

	if _, err := s.Login(ctx, u.Email, "errada-mas-longa", false, Origem{}); !errors.Is(err, ErrContaTravada) {
		t.Fatalf("quinta falha devolveu %v, esperava ErrContaTravada", err)
	}

	// Travada, nem a senha certa entra.
	if _, err := s.Login(ctx, u.Email, senha, false, Origem{}); !errors.Is(err, ErrContaTravada) {
		t.Fatalf("com a conta travada, a senha certa devolveu %v", err)
	}
}

func TestLoginComMFAPendenteNaoAbreSessao(t *testing.T) {
	s, repo, u, senha := montar(t)
	u.MFAAtivo = true
	repo.add(u)

	sessao, err := s.Login(context.Background(), u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !sessao.MFAPendente {
		t.Fatal("esperava MFAPendente")
	}
	if sessao.RefreshToken != "" {
		t.Fatal("a sessão foi aberta sem o segundo fator")
	}
	if sessao.MFAToken == "" {
		t.Fatal("faltou o token intermediário de MFA")
	}
}

func TestLembrarEstendeAValidade(t *testing.T) {
	s, repo, u, senha := montar(t)
	ctx := context.Background()

	if _, err := s.Login(ctx, u.Email, senha, false, Origem{}); err != nil {
		t.Fatalf("login curto: %v", err)
	}
	var curto time.Time
	for _, tk := range repo.refresh {
		curto = tk.ExpiraEm
	}

	repo.refresh = map[string]RefreshToken{}
	if _, err := s.Login(ctx, u.Email, senha, true, Origem{}); err != nil {
		t.Fatalf("login com lembrar: %v", err)
	}
	var longo time.Time
	for _, tk := range repo.refresh {
		longo = tk.ExpiraEm
	}

	if !longo.After(curto.Add(7 * 24 * time.Hour)) {
		t.Fatalf("'manter conectado' não estendeu a validade: curto=%v longo=%v", curto, longo)
	}
}

// ---------------------------------------------------------------- refresh

func TestRenovarRotacionaOToken(t *testing.T) {
	s, _, u, senha := montar(t)
	ctx := context.Background()

	inicial, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	renovada, err := s.Renovar(ctx, inicial.RefreshToken, Origem{})
	if err != nil {
		t.Fatalf("Renovar: %v", err)
	}
	if renovada.RefreshToken == inicial.RefreshToken {
		t.Fatal("o refresh token não foi rotacionado")
	}
	if renovada.AccessToken == "" {
		t.Fatal("renovação veio sem access token")
	}
}

// Esta é a defesa que importa: apresentar um token já rotacionado significa que
// ele vazou ou que há uma cópia velha em circulação. A resposta certa é derrubar
// a família inteira, inclusive o token novo que estava legitimamente em uso.
func TestReusoDeTokenDerrubaAFamiliaInteira(t *testing.T) {
	s, _, u, senha := montar(t)
	ctx := context.Background()

	inicial, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	renovada, err := s.Renovar(ctx, inicial.RefreshToken, Origem{})
	if err != nil {
		t.Fatalf("Renovar: %v", err)
	}

	// O atacante usa o token antigo.
	if _, err := s.Renovar(ctx, inicial.RefreshToken, Origem{}); !errors.Is(err, ErrRefreshInvalido) {
		t.Fatalf("reuso devolveu %v, esperava ErrRefreshInvalido", err)
	}

	// E o token legítimo também morre — é o preço de detectar o vazamento.
	if _, err := s.Renovar(ctx, renovada.RefreshToken, Origem{}); !errors.Is(err, ErrRefreshInvalido) {
		t.Fatalf("o token legítimo sobreviveu ao reuso da família: %v", err)
	}
}

func TestRenovarRecusaTokenDesconhecido(t *testing.T) {
	s, _, _, _ := montar(t)
	if _, err := s.Renovar(context.Background(), "nao-existe", Origem{}); !errors.Is(err, ErrRefreshInvalido) {
		t.Fatalf("devolveu %v", err)
	}
}

// Renovar não pode empurrar a expiração para frente indefinidamente: uma sessão
// de 7 dias tem que morrer em 7 dias, mesmo renovada de hora em hora.
func TestRenovarNaoEstendeAValidadeOriginal(t *testing.T) {
	s, repo, u, senha := montar(t)
	ctx := context.Background()

	inicial, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	var original time.Time
	for _, tk := range repo.refresh {
		original = tk.ExpiraEm
	}

	if _, err := s.Renovar(ctx, inicial.RefreshToken, Origem{}); err != nil {
		t.Fatalf("Renovar: %v", err)
	}

	var maisNovo time.Time
	for _, tk := range repo.refresh {
		if tk.RevogadoEm == nil && tk.ExpiraEm.After(maisNovo) {
			maisNovo = tk.ExpiraEm
		}
	}
	if maisNovo.After(original.Add(time.Minute)) {
		t.Fatalf("a renovação estendeu a sessão: original=%v novo=%v", original, maisNovo)
	}
}

func TestSairRevogaASessao(t *testing.T) {
	s, _, u, senha := montar(t)
	ctx := context.Background()

	sessao, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := s.Sair(ctx, sessao.RefreshToken); err != nil {
		t.Fatalf("Sair: %v", err)
	}
	if _, err := s.Renovar(ctx, sessao.RefreshToken, Origem{}); !errors.Is(err, ErrRefreshInvalido) {
		t.Fatalf("o token sobreviveu ao logout: %v", err)
	}
}

func TestSairComTokenDesconhecidoNaoEhErro(t *testing.T) {
	s, _, _, _ := montar(t)
	if err := s.Sair(context.Background(), "qualquer-coisa"); err != nil {
		t.Fatalf("Sair devolveu %v", err)
	}
}

// ---------------------------------------------------------------- reset

func TestFluxoDeRedefinicaoDeSenha(t *testing.T) {
	s, repo, u, _ := montar(t)
	ctx := context.Background()

	token, err := s.SolicitarReset(ctx, u.Email, "1.2.3.4")
	if err != nil {
		t.Fatalf("SolicitarReset: %v", err)
	}
	if token == "" {
		t.Fatal("não veio token de reset")
	}

	const nova = "uma-senha-nova-decente"
	if err := s.RedefinirSenha(ctx, token, nova); err != nil {
		t.Fatalf("RedefinirSenha: %v", err)
	}

	if err := auth.VerifyPassword(nova, repo.porID[u.ID].SenhaHash); err != nil {
		t.Fatalf("a senha nova não confere com o hash gravado: %v", err)
	}

	// O link é de uso único.
	if err := s.RedefinirSenha(ctx, token, "outra-senha-qualquer"); !errors.Is(err, ErrResetInvalido) {
		t.Fatalf("o link foi aceito duas vezes: %v", err)
	}
}

// Pedir reset para um e-mail que não existe não pode revelar isso.
func TestSolicitarResetParaEmailInexistenteNaoVaza(t *testing.T) {
	s, _, _, _ := montar(t)

	token, err := s.SolicitarReset(context.Background(), "ninguem@lugar.nenhum", "1.2.3.4")
	if err != nil {
		t.Fatalf("SolicitarReset devolveu erro: %v", err)
	}
	if token != "" {
		t.Fatal("gerou token para e-mail inexistente")
	}
}

func TestRedefinirRecusaSenhaCurta(t *testing.T) {
	s, _, u, _ := montar(t)
	ctx := context.Background()

	token, err := s.SolicitarReset(ctx, u.Email, "")
	if err != nil {
		t.Fatalf("SolicitarReset: %v", err)
	}
	if err := s.RedefinirSenha(ctx, token, "curta-11car"); !errors.Is(err, ErrSenhaFraca) {
		t.Fatalf("aceitou senha curta: %v", err)
	}
}

func TestRedefinirRecusaLinkExpirado(t *testing.T) {
	s, _, u, _ := montar(t)
	ctx := context.Background()

	token, err := s.SolicitarReset(ctx, u.Email, "")
	if err != nil {
		t.Fatalf("SolicitarReset: %v", err)
	}

	// Avança o relógio do serviço para além da validade de uma hora.
	s.agora = func() time.Time { return time.Now().Add(45 * time.Minute) }

	if err := s.RedefinirSenha(ctx, token, "uma-senha-nova-decente"); !errors.Is(err, ErrResetExpirado) {
		t.Fatalf("aceitou link expirado: %v", err)
	}
}

// Pedir um segundo link precisa invalidar o primeiro — o banco só admite um
// pendente por usuário, e um link antigo em circulação é superfície extra.
func TestSegundoResetInvalidaOPrimeiro(t *testing.T) {
	s, _, u, _ := montar(t)
	ctx := context.Background()

	primeiro, err := s.SolicitarReset(ctx, u.Email, "")
	if err != nil {
		t.Fatalf("primeiro reset: %v", err)
	}
	segundo, err := s.SolicitarReset(ctx, u.Email, "")
	if err != nil {
		t.Fatalf("segundo reset: %v", err)
	}

	if err := s.RedefinirSenha(ctx, primeiro, "uma-senha-nova-decente"); !errors.Is(err, ErrResetInvalido) {
		t.Fatalf("o link antigo continuou valendo: %v", err)
	}
	if err := s.RedefinirSenha(ctx, segundo, "uma-senha-nova-decente"); err != nil {
		t.Fatalf("o link novo não funcionou: %v", err)
	}
}

// O token em claro nunca pode ser reconstruído a partir do que está no banco.
func TestBancoGuardaSoOHashDoToken(t *testing.T) {
	s, repo, u, _ := montar(t)

	token, err := s.SolicitarReset(context.Background(), u.Email, "")
	if err != nil {
		t.Fatalf("SolicitarReset: %v", err)
	}

	for _, r := range repo.resets {
		if strings.Contains(string(r.Hash), token) {
			t.Fatal("o token em claro está guardado no repositório")
		}
	}
}

// ---------------------------------------------------------------- sem estado

// montarSemEstado monta o serviço como ele roda contra o banco de produção:
// só a tabela de usuários, sem refresh_tokens e sem password_resets.
func montarSemEstado(t *testing.T) (*Servico, *repoFalso, Usuario, string) {
	t.Helper()

	const senha = "senha-de-teste-boa"
	hash, err := auth.HashPassword(senha)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	repo := novoRepo()
	u := repo.add(Usuario{
		ID: uuid.New(), Email: "ana@empresa.com.br", Nome: "Ana", SenhaHash: hash,
	})

	s := NovoServicoSemEstado(repo, auth.NewIssuer("segredo-de-teste-com-tamanho-bom", 15*time.Minute, 168*time.Hour))
	return s, repo, u, senha
}

func TestSemEstadoLoginERenovacaoFuncionam(t *testing.T) {
	s, repo, u, senha := montarSemEstado(t)
	ctx := context.Background()

	sessao, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if sessao.AccessToken == "" || sessao.RefreshToken == "" {
		t.Fatal("sessão veio sem tokens")
	}
	// Nada foi gravado: é esse o ponto do modo sem estado.
	if len(repo.refresh) != 0 {
		t.Fatalf("gravou %d refresh tokens num serviço sem estado", len(repo.refresh))
	}

	renovada, err := s.Renovar(ctx, sessao.RefreshToken, Origem{})
	if err != nil {
		t.Fatalf("Renovar: %v", err)
	}
	if renovada.AccessToken == "" {
		t.Fatal("renovação veio sem access token")
	}
}

// O access token não pode servir de refresh: sem essa separação, qualquer
// token vazado renova a sessão para sempre.
func TestSemEstadoRecusaAccessTokenComoRefresh(t *testing.T) {
	s, _, u, senha := montarSemEstado(t)
	ctx := context.Background()

	sessao, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if _, err := s.Renovar(ctx, sessao.AccessToken, Origem{}); !errors.Is(err, ErrRefreshInvalido) {
		t.Fatalf("o access token foi aceito como refresh: %v", err)
	}
}

func TestSemEstadoRecusaRefreshForjado(t *testing.T) {
	s, _, _, _ := montarSemEstado(t)

	for _, tok := range []string{"", "lixo", "a.b.c"} {
		if _, err := s.Renovar(context.Background(), tok, Origem{}); !errors.Is(err, ErrRefreshInvalido) {
			t.Errorf("aceitou refresh inválido %q: %v", tok, err)
		}
	}
}

// A recuperação de senha precisa dizer que não existe, em vez de falhar de
// um jeito que o usuário interprete como "o e-mail não está cadastrado".
func TestSemEstadoRecuperacaoDeSenhaEhIndisponivel(t *testing.T) {
	s, _, u, _ := montarSemEstado(t)
	ctx := context.Background()

	if s.TemRecuperacaoDeSenha() {
		t.Fatal("TemRecuperacaoDeSenha deveria ser falso sem a tabela")
	}
	if _, err := s.SolicitarReset(ctx, u.Email, ""); !errors.Is(err, ErrRecursoIndisponivel) {
		t.Errorf("SolicitarReset devolveu %v", err)
	}
	if err := s.RedefinirSenha(ctx, "qualquer", "uma-senha-nova-decente"); !errors.Is(err, ErrRecursoIndisponivel) {
		t.Errorf("RedefinirSenha devolveu %v", err)
	}
}

// Sair sem estado não pode dar erro: não há o que revogar, e o cliente já
// descartou o token.
func TestSemEstadoSairNaoFalha(t *testing.T) {
	s, _, u, senha := montarSemEstado(t)
	ctx := context.Background()

	sessao, err := s.Login(ctx, u.Email, senha, false, Origem{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := s.Sair(ctx, sessao.RefreshToken); err != nil {
		t.Fatalf("Sair: %v", err)
	}
}

// Regravar um bcrypt como argon2id deixaria o v1 — que só entende bcrypt —
// sem conseguir autenticar o usuário. Enquanto os dois dividem a tabela, o
// rehash tem que ficar desligado.
func TestSemEstadoNaoRegravaOHashDaSenha(t *testing.T) {
	repo := novoRepo()
	hashLegado, err := auth.HashPasswordBcryptParaTeste("senha-de-teste-boa")
	if err != nil {
		t.Fatalf("gerando bcrypt: %v", err)
	}
	u := repo.add(Usuario{ID: uuid.New(), Email: "ana@empresa.com.br", SenhaHash: hashLegado})

	s := NovoServicoSemEstado(repo, auth.NewIssuer("segredo-de-teste-com-tamanho-bom", time.Minute, time.Hour))

	if _, err := s.Login(context.Background(), u.Email, "senha-de-teste-boa", false, Origem{}); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if len(repo.senhasSet) != 0 {
		t.Fatal("regravou o hash da senha — isso trancaria o usuário fora do v1")
	}
}
