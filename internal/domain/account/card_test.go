package account

import (
	"context"
	"errors"
	"testing"
	"time"
)

// kommoFake implementa KommoClient só nos dois métodos que o resolvedor usa.
// A interface embutida (nil) satisfaz o resto — chamá-los estouraria, o que é
// justamente o que queremos: o teste garante que CardMaisAntigo não toca em mais
// nada além de LeadPorID e LeadsDoContato.
type kommoFake struct {
	KommoClient
	lead     Lead
	leadErr  error
	leads    []Lead
	leadsErr error
	contatos []Contato

	pediuLead    int64
	pediuContato int64
	buscouTermo  string
}

func (f *kommoFake) LeadPorID(_ context.Context, id int64) (Lead, error) {
	f.pediuLead = id
	return f.lead, f.leadErr
}

func (f *kommoFake) LeadsDoContato(_ context.Context, id int64) ([]Lead, error) {
	f.pediuContato = id
	return f.leads, f.leadsErr
}

func (f *kommoFake) BuscarContatos(_ context.Context, termo string, _ int) (Pagina[Contato], error) {
	f.buscouTermo = termo
	return Pagina[Contato]{Itens: f.contatos}, nil
}

func em(epoch int64) time.Time { return time.Unix(epoch, 0).UTC() }

func TestMaisAntigo(t *testing.T) {
	casos := []struct {
		nota   string
		leads  []Lead
		quer   int64
		querOk bool
	}{
		{"vazio não escolhe", nil, 0, false},
		{
			"escolhe o de menor created_at",
			[]Lead{{ExternoID: 8230490, Criado: em(2000)}, {ExternoID: 6621392, Criado: em(1000)}},
			6621392, true,
		},
		{
			"sem created_at, desempata pelo menor id (id cresce com o tempo)",
			[]Lead{{ExternoID: 8230490}, {ExternoID: 6621392}, {ExternoID: 9999999}},
			6621392, true,
		},
		{
			"created_at vence o id quando divergem",
			[]Lead{{ExternoID: 100, Criado: em(5000)}, {ExternoID: 200, Criado: em(1000)}},
			200, true,
		},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			escolhido, ok := MaisAntigo(c.leads)
			if ok != c.querOk {
				t.Fatalf("ok=%v, queria %v", ok, c.querOk)
			}
			if ok && escolhido.ExternoID != c.quer {
				t.Fatalf("escolheu %d, queria %d", escolhido.ExternoID, c.quer)
			}
		})
	}
}

func TestCardMaisAntigoPorTelefone(t *testing.T) {
	// O Kommo guarda o telefone formatado e com o 55; a conversa manda só dígitos.
	// Mesmo assim tem que casar e escolher o card mais antigo do contato.
	fake := &kommoFake{
		contatos: []Contato{{ExternoID: 55, Telefone: "+55 (11) 99999-8888"}},
		leads: []Lead{
			{ExternoID: 8230490, Criado: em(2000)},
			{ExternoID: 6621392, Criado: em(1000)}, // o original, onde a conversa está
		},
	}

	alvo, err := CardMaisAntigoPorTelefone(context.Background(), fake, "5511999998888")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if alvo != 6621392 {
		t.Fatalf("alvo = %d, queria o card mais antigo 6621392", alvo)
	}
	if fake.pediuContato != 55 {
		t.Errorf("listou os cards do contato %d, queria 55", fake.pediuContato)
	}
}

func TestResolverPorTelefone_DevolveOAntigoEOConjunto(t *testing.T) {
	// Além do card mais antigo, precisa devolver TODOS os ids do telefone — é o
	// conjunto que deixa a varredura saber se o card já vinculado é deste telefone
	// (dedup) ou de outro contato (reancoragem).
	fake := &kommoFake{
		contatos: []Contato{{ExternoID: 55, Telefone: "+55 (11) 99999-8888"}},
		leads: []Lead{
			{ExternoID: 8230490, Criado: em(2000)},
			{ExternoID: 6621392, Criado: em(1000)},
		},
	}

	antigo, todos, err := ResolverPorTelefone(context.Background(), fake, "5511999998888")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if antigo != 6621392 {
		t.Errorf("antigo = %d, queria 6621392", antigo)
	}
	if len(todos) != 2 || !temID(todos, 8230490) || !temID(todos, 6621392) {
		t.Errorf("todos = %v, queria conter 8230490 e 6621392", todos)
	}
	// Um card de outro contato (999) não está no conjunto — é o sinal de reancoragem.
	if temID(todos, 999) {
		t.Errorf("todos não devia conter 999 (card de outro contato)")
	}
}

func temID(ids []int64, alvo int64) bool {
	for _, id := range ids {
		if id == alvo {
			return true
		}
	}
	return false
}

func TestCardMaisAntigoPorTelefone_ContatoDeOutroNumeroNaoConta(t *testing.T) {
	// A busca ampla do Kommo devolve um contato de outro número — não pode entrar.
	fake := &kommoFake{
		contatos: []Contato{{ExternoID: 99, Telefone: "5511777776666"}},
		leads:    []Lead{{ExternoID: 111, Criado: em(1)}},
	}
	alvo, err := CardMaisAntigoPorTelefone(context.Background(), fake, "5511999998888")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if alvo != 0 {
		t.Fatalf("alvo = %d, queria 0 (nenhum contato com o número bate)", alvo)
	}
}

func TestCasaTelefone(t *testing.T) {
	casos := []struct {
		a, b string
		quer bool
	}{
		{"5511999998888", "+55 (11) 99999-8888", true}, // formatação
		{"5511999998888", "11999998888", true},         // com e sem código de país
		{"5511999998888", "5511777776666", false},      // números diferentes
		{"1234567", "1234567", true},                   // curtos iguais
		{"1234567", "01234567", false},                 // curtos: sufixo < 8 dígitos não casa
		{"", "5511999998888", false},                   // vazio nunca casa
	}
	for _, c := range casos {
		if got := casaTelefone(c.a, c.b); got != c.quer {
			t.Errorf("casaTelefone(%q,%q) = %v, queria %v", c.a, c.b, got, c.quer)
		}
	}
}

func TestCardMaisAntigo_ResolveOOriginal(t *testing.T) {
	// A conversa está vinculada à cópia "Autolead" (id maior, mais nova). O
	// resolvedor deve chegar ao card original pelo contato.
	fake := &kommoFake{
		lead: Lead{ExternoID: 8230490, ContatoID: 55, Criado: em(2000)},
		leads: []Lead{
			{ExternoID: 8230490, Criado: em(2000)},
			{ExternoID: 6621392, Criado: em(1000)}, // o original
		},
	}

	alvo, err := CardMaisAntigo(context.Background(), fake, 8230490)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if alvo != 6621392 {
		t.Fatalf("alvo=%d, queria o card original 6621392", alvo)
	}
	if fake.pediuLead != 8230490 {
		t.Errorf("leu o lead %d, queria 8230490", fake.pediuLead)
	}
	if fake.pediuContato != 55 {
		t.Errorf("expandiu o contato %d, queria 55", fake.pediuContato)
	}
}

func TestCardMaisAntigo_SemContatoMantemOOriginal(t *testing.T) {
	fake := &kommoFake{lead: Lead{ExternoID: 42, ContatoID: 0}}

	alvo, err := CardMaisAntigo(context.Background(), fake, 42)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if alvo != 42 {
		t.Fatalf("alvo=%d, queria 42 (sem contato, mantém o recebido)", alvo)
	}
	if fake.pediuContato != 0 {
		t.Errorf("não devia ter tentado expandir contato, mas pediu %d", fake.pediuContato)
	}
}

func TestCardMaisAntigo_ListaVaziaMantemOOriginal(t *testing.T) {
	fake := &kommoFake{lead: Lead{ExternoID: 42, ContatoID: 55}, leads: nil}

	alvo, err := CardMaisAntigo(context.Background(), fake, 42)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if alvo != 42 {
		t.Fatalf("alvo=%d, queria 42 (contato sem outros cards)", alvo)
	}
}

func TestCardMaisAntigo_ErroDevolveOriginalEErro(t *testing.T) {
	falha := errors.New("kommo caiu")

	t.Run("falha ao ler o lead", func(t *testing.T) {
		fake := &kommoFake{leadErr: falha}
		alvo, err := CardMaisAntigo(context.Background(), fake, 42)
		if !errors.Is(err, falha) {
			t.Fatalf("erro=%v, queria %v", err, falha)
		}
		if alvo != 42 {
			t.Fatalf("alvo=%d, queria o fallback 42", alvo)
		}
	})

	t.Run("falha ao listar os cards do contato", func(t *testing.T) {
		fake := &kommoFake{lead: Lead{ExternoID: 42, ContatoID: 55}, leadsErr: falha}
		alvo, err := CardMaisAntigo(context.Background(), fake, 42)
		if !errors.Is(err, falha) {
			t.Fatalf("erro=%v, queria %v", err, falha)
		}
		if alvo != 42 {
			t.Fatalf("alvo=%d, queria o fallback 42", alvo)
		}
	})
}
