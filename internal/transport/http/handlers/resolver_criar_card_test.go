package handlers

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// kommoNumeroNovoFake: sem nenhum card do telefone; registra o CriarLead.
type kommoNumeroNovoFake struct {
	account.KommoClient
	comCard  bool
	criouCom string
}

func (f *kommoNumeroNovoFake) BuscarContatos(context.Context, string, int) (account.Pagina[account.Contato], error) {
	if !f.comCard {
		return account.Pagina[account.Contato]{}, nil
	}
	return account.Pagina[account.Contato]{Itens: []account.Contato{{ExternoID: 55, Telefone: "5511988887777"}}}, nil
}
func (f *kommoNumeroNovoFake) LeadsDoContato(context.Context, int64) ([]account.Lead, error) {
	return []account.Lead{{ExternoID: 6621392, Criado: time.Unix(1000, 0)}}, nil
}
func (f *kommoNumeroNovoFake) CriarLead(_ context.Context, _, telefone string) (int64, error) {
	f.criouCom = telefone
	return 7700001, nil
}

// TestResolverOuCriarCard trava a ordem anti-Autolead: com card existente,
// NUNCA cria (reusa o mais antigo); sem card nenhum, cria UM e vincula.
func TestResolverOuCriarCard(t *testing.T) {
	s := NovoServidor(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})

	// Número já conhecido: reusa o card mais antigo, não cria.
	fake := &kommoNumeroNovoFake{comCard: true}
	alvo := s.resolverOuCriarCard(context.Background(), fake, "Maria", "5511988887777", true)
	if alvo == nil || *alvo != 6621392 {
		t.Fatalf("alvo = %v, queria o card existente 6621392", alvo)
	}
	if fake.criouCom != "" {
		t.Error("NÃO podia criar card quando o telefone já tem um — é a fábrica de Autolead")
	}

	// Número inédito: cria um e vincula.
	fake = &kommoNumeroNovoFake{comCard: false}
	alvo = s.resolverOuCriarCard(context.Background(), fake, "Maria", "5511988887777", true)
	if alvo == nil || *alvo != 7700001 {
		t.Fatalf("alvo = %v, queria o card criado 7700001", alvo)
	}
	if fake.criouCom != "5511988887777" {
		t.Errorf("CriarLead recebeu %q, queria o telefone", fake.criouCom)
	}
}

// TestMensagemNossaNaoAbreCard trava o conserto do fromMe: o atendente escrevendo
// do celular para um número desconhecido NÃO pode abrir card no CRM (era 24% das
// conversas criadas por dia — fornecedor, contato pessoal, retorno de ligação).
// Card que já existe segue sendo vinculado normalmente.
func TestMensagemNossaNaoAbreCard(t *testing.T) {
	s := NovoServidor(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})

	// Número inédito + mensagem nossa: nasce SEM vínculo, sem abrir card.
	fake := &kommoNumeroNovoFake{comCard: false}
	if alvo := s.resolverOuCriarCard(context.Background(), fake, "Fornecedor", "5511911112222", false); alvo != nil {
		t.Errorf("alvo = %v, queria nil (conversa sem vínculo)", *alvo)
	}
	if fake.criouCom != "" {
		t.Errorf("abriu card com %q — mensagem nossa nunca abre card", fake.criouCom)
	}

	// Mensagem nossa para número que JÁ tem card: vincula ao existente.
	fake = &kommoNumeroNovoFake{comCard: true}
	alvo := s.resolverOuCriarCard(context.Background(), fake, "Cliente", "5511988887777", false)
	if alvo == nil || *alvo != 6621392 {
		t.Fatalf("alvo = %v, queria o card existente 6621392", alvo)
	}
	if fake.criouCom != "" {
		t.Error("não podia criar card: o número já tinha um")
	}
}
