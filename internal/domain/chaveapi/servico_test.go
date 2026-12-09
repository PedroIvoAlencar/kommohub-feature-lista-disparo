package chaveapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// repoEmMemoria é o armário das chaves, sem banco. O que se testa é a regra
// (validação, limite, hash, revogação), não o SQL — esse é coberto pela
// aceitação em handlers.
type repoEmMemoria struct {
	chaves        map[uuid.UUID]*linha
	erroDoUso     error
	usos          int
	buscasPorHash int
}

type linha struct {
	Nova
	id       uuid.UUID
	revogada bool
}

func novoRepo() *repoEmMemoria { return &repoEmMemoria{chaves: map[uuid.UUID]*linha{}} }

func (r *repoEmMemoria) Criar(_ context.Context, n Nova) (Chave, error) {
	l := &linha{Nova: n, id: uuid.New()}
	r.chaves[l.id] = l
	return Chave{ID: l.id, ContaID: n.ContaID, Nome: n.Nome, Papel: n.Papel, Dica: n.Dica,
		CriadaPor: n.CriadaPor, CriadaPorNome: "Quem Criou", CriadaEm: time.Now()}, nil
}

func (r *repoEmMemoria) Listar(_ context.Context, contaID uuid.UUID) ([]Chave, error) {
	var out []Chave
	for _, l := range r.chaves {
		if l.ContaID == contaID && !l.revogada {
			out = append(out, Chave{ID: l.id, ContaID: l.ContaID, Nome: l.Nome, Dica: l.Dica})
		}
	}
	return out, nil
}

func (r *repoEmMemoria) ContarAtivas(_ context.Context, contaID uuid.UUID) (int, error) {
	n := 0
	for _, l := range r.chaves {
		if l.ContaID == contaID && !l.revogada {
			n++
		}
	}
	return n, nil
}

func (r *repoEmMemoria) Revogar(_ context.Context, contaID, id uuid.UUID) (bool, error) {
	l, ok := r.chaves[id]
	if !ok || l.ContaID != contaID || l.revogada {
		return false, nil
	}
	l.revogada = true
	return true, nil
}

func (r *repoEmMemoria) BuscarAtivaPorHash(_ context.Context, h []byte) (Identidade, bool, error) {
	r.buscasPorHash++
	for _, l := range r.chaves {
		if bytes.Equal(l.Hash, h) && !l.revogada {
			return Identidade{ChaveID: l.id, ContaID: l.ContaID, CriadaPor: l.CriadaPor, Papel: l.Papel}, true, nil
		}
	}
	return Identidade{}, false, nil
}

func (r *repoEmMemoria) RegistrarUso(context.Context, uuid.UUID, uuid.UUID) error {
	r.usos++
	return r.erroDoUso
}

func TestCriarDevolveOSegredoEGuardaSoOHash(t *testing.T) {
	repo := novoRepo()
	s := NovoServico(repo)
	conta, autor := uuid.New(), uuid.New()

	c, segredo, err := s.Criar(context.Background(), conta, autor, "  Site institucional  ", auth.RoleOperator)
	if err != nil {
		t.Fatalf("criando: %v", err)
	}
	// kh_ + 32 bytes em base64 sem padding = 3 + 43.
	if !strings.HasPrefix(segredo, Prefixo) || len(segredo) != 46 {
		t.Fatalf("segredo fora do formato kh_ + 43: %q (%d)", segredo, len(segredo))
	}
	if c.Nome != "Site institucional" {
		t.Errorf("o nome não foi aparado: %q", c.Nome)
	}
	if c.Dica != "····"+segredo[len(segredo)-4:] {
		t.Errorf("a dica não é o final da chave: %q", c.Dica)
	}
	gravada := repo.chaves[c.ID]
	soma := sha256.Sum256([]byte(segredo))
	if !bytes.Equal(gravada.Hash, soma[:]) {
		t.Error("o que foi gravado não é o sha256 da chave")
	}
	if bytes.Contains(gravada.Hash, []byte(segredo)) {
		t.Error("a chave em claro foi parar no banco")
	}
	if gravada.CriadaPor != autor || gravada.ContaID != conta {
		t.Errorf("autor ou conta errados: %+v", gravada.Nova)
	}

	_, outro, err := s.Criar(context.Background(), conta, autor, "ERP", auth.RoleViewer)
	if err != nil {
		t.Fatalf("criando a segunda: %v", err)
	}
	if outro == segredo {
		t.Fatal("duas chaves saíram iguais")
	}
}

func TestCriarRecusaNomeEPapelInvalidos(t *testing.T) {
	s := NovoServico(novoRepo())
	conta, autor := uuid.New(), uuid.New()
	casos := []struct {
		nome  string
		papel auth.Role
		erro  error
	}{
		{"", auth.RoleOperator, ErrNomeObrigatorio},
		{"   ", auth.RoleOperator, ErrNomeObrigatorio},
		{strings.Repeat("á", tamMaxNome+1), auth.RoleOperator, ErrNomeLongo},
		{"ERP", auth.RoleAdmin, ErrPapelInvalido},
		{"ERP", "", ErrPapelInvalido},
	}
	for _, c := range casos {
		if _, _, err := s.Criar(context.Background(), conta, autor, c.nome, c.papel); !errors.Is(err, c.erro) {
			t.Errorf("nome %q papel %q: queria %v, veio %v", c.nome, c.papel, c.erro, err)
		}
	}
	// Exatamente no limite de caracteres passa: o corte é em runas, não bytes.
	if _, _, err := s.Criar(context.Background(), conta, autor, strings.Repeat("á", tamMaxNome), auth.RoleViewer); err != nil {
		t.Errorf("nome com %d runas foi recusado: %v", tamMaxNome, err)
	}
}

func TestCriarRespeitaOLimitePorConta(t *testing.T) {
	s := NovoServico(novoRepo())
	conta, outra, autor := uuid.New(), uuid.New(), uuid.New()
	for i := 0; i < MaxAtivasPorConta; i++ {
		if _, _, err := s.Criar(context.Background(), conta, autor, "chave", auth.RoleViewer); err != nil {
			t.Fatalf("criando a %dª: %v", i+1, err)
		}
	}
	if _, _, err := s.Criar(context.Background(), conta, autor, "uma a mais", auth.RoleViewer); !errors.Is(err, ErrLimite) {
		t.Fatalf("passou do limite: %v", err)
	}
	// O limite é da conta: a vizinha não é afetada.
	if _, _, err := s.Criar(context.Background(), outra, autor, "na outra conta", auth.RoleViewer); err != nil {
		t.Fatalf("o limite vazou para outra conta: %v", err)
	}
}

func TestAutenticar(t *testing.T) {
	repo := novoRepo()
	s := NovoServico(repo)
	conta, autor := uuid.New(), uuid.New()
	c, segredo, err := s.Criar(context.Background(), conta, autor, "ERP", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}

	id, err := s.Autenticar(context.Background(), segredo)
	if err != nil {
		t.Fatalf("chave válida recusada: %v", err)
	}
	if id.ChaveID != c.ID || id.ContaID != conta || id.CriadaPor != autor || id.Papel != auth.RoleViewer {
		t.Errorf("identidade errada: %+v", id)
	}
	if repo.usos != 1 {
		t.Errorf("o uso não foi registrado: %d", repo.usos)
	}

	// Falhar ao registrar o uso não pode derrubar a integração.
	repo.erroDoUso = errors.New("banco ocupado")
	if _, err := s.Autenticar(context.Background(), segredo); err != nil {
		t.Errorf("falha no registro de uso derrubou a autenticação: %v", err)
	}

	buscas := repo.buscasPorHash
	if _, err := s.Autenticar(context.Background(), strings.TrimPrefix(segredo, Prefixo)); !errors.Is(err, ErrInvalida) {
		t.Errorf("sem o prefixo passou: %v", err)
	}
	if repo.buscasPorHash != buscas {
		t.Error("token sem prefixo foi ao banco")
	}
	if _, err := s.Autenticar(context.Background(), segredo+"x"); !errors.Is(err, ErrInvalida) {
		t.Errorf("chave adulterada passou: %v", err)
	}

	if err := s.Revogar(context.Background(), conta, c.ID); err != nil {
		t.Fatalf("revogando: %v", err)
	}
	if _, err := s.Autenticar(context.Background(), segredo); !errors.Is(err, ErrInvalida) {
		t.Errorf("chave revogada continuou valendo: %v", err)
	}
}

func TestRevogarSoNaPropriaConta(t *testing.T) {
	s := NovoServico(novoRepo())
	conta, outra, autor := uuid.New(), uuid.New(), uuid.New()
	c, _, err := s.Criar(context.Background(), conta, autor, "ERP", auth.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Revogar(context.Background(), outra, c.ID); !errors.Is(err, ErrNaoEncontrada) {
		t.Errorf("outra conta revogou a chave: %v", err)
	}
	if err := s.Revogar(context.Background(), conta, uuid.New()); !errors.Is(err, ErrNaoEncontrada) {
		t.Errorf("revogar chave inexistente: %v", err)
	}
	if err := s.Revogar(context.Background(), conta, c.ID); err != nil {
		t.Fatalf("revogando: %v", err)
	}
	if err := s.Revogar(context.Background(), conta, c.ID); !errors.Is(err, ErrNaoEncontrada) {
		t.Errorf("revogar duas vezes: %v", err)
	}
}
