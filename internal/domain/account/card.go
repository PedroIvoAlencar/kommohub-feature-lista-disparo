package account

import (
	"context"
	"fmt"
	"strings"
)

// maxPaginasBusca limita quantas páginas de contatos uma resolução percorre por
// variante de grafia. Cinco páginas de 50 cobrem qualquer telefone real; sem o
// teto, um termo curto que casasse a base inteira viraria uma varredura.
const maxPaginasBusca = 5

// ResolverPorTelefone é a resolução PREFERIDA da regra: o número de telefone é o
// âncora estável da conversa (o WhatsApp do lead). Busca no Kommo os contatos com
// esse número, junta TODOS os cards deles e devolve o mais antigo — é nele que a
// conversa e os dados estão — JUNTO com o conjunto completo de ids desses cards.
// Se o mesmo número aparece em contatos diferentes (duplicata no nível do
// contato), todos entram na conta.
//
// A busca cobre as VARIANTES de grafia do número (com/sem o nono dígito, o
// miolo de 8) e pagina até o fim: a busca do Kommo é textual, e um contato
// gravado sem o nono dígito não voltava com o termo cru — a resolução dizia
// "número virgem" e a ingestão criava cópia de um lead que existia.
//
// O conjunto `todos` é o que deixa o chamador distinguir os dois casos de
// divergência: se o card já vinculado está nele, é só uma cópia do mesmo telefone
// (dedup seguro); se NÃO está, o card é de outro contato — uma reancoragem, mais
// forte e que merece revisão antes de gravar.
//
// Devolve antigo=0 sem erro quando não acha ninguém, para o chamador cair no
// fallback (o lead já vinculado à conversa). Falha de leitura vira ERRO, nunca
// "não achei": um 429/5xx numa chamada dizia "este número não tem card" e
// autorizava criar cópia sobre lead com anos de histórico — e, na varredura,
// fabricava reancoragem para o card errado.
func ResolverPorTelefone(ctx context.Context, kc KommoClient, telefone string) (antigo int64, todos []int64, err error) {
	if soDigitos(telefone) == "" {
		return 0, nil, nil
	}

	vistos := map[int64]bool{}
	var contatos []Contato
	for _, termo := range VariantesBusca(telefone) {
		for pagina := 1; pagina <= maxPaginasBusca; pagina++ {
			pg, err := kc.BuscarContatos(ctx, termo, pagina)
			if err != nil {
				return 0, nil, err
			}
			for _, c := range pg.Itens {
				if vistos[c.ExternoID] {
					continue
				}
				vistos[c.ExternoID] = true
				if casaTelefone(c.Telefone, telefone) {
					contatos = append(contatos, c) // a busca do Kommo é ampla; só o contato cujo número bate conta
				}
			}
			if !pg.TemMais {
				break
			}
		}
	}

	var cards []Lead
	for _, c := range contatos {
		leads, err := kc.LeadsDoContato(ctx, c.ExternoID)
		if err != nil {
			return 0, nil, fmt.Errorf("lendo os cards do contato %d: %w", c.ExternoID, err)
		}
		cards = append(cards, leads...)
	}

	todos = make([]int64, 0, len(cards))
	for _, l := range cards {
		todos = append(todos, l.ExternoID)
	}
	if mais, ok := MaisAntigo(cards); ok {
		return mais.ExternoID, todos, nil
	}
	return 0, todos, nil
}

// VariantesBusca gera as grafias que o mesmo número pode ter no Kommo: a
// recebida, a variante brasileira com/sem o nono dígito, e o miolo de 8 dígitos
// (a busca mais ampla — o casamento fino é do CasaTelefone). Nasceu no modo
// diagnóstico da varredura e subiu para a resolução de produção.
func VariantesBusca(fone string) []string {
	d := soDigitos(fone)
	vistas := map[string]bool{}
	var out []string
	add := func(s string) {
		if s != "" && !vistas[s] {
			vistas[s] = true
			out = append(out, s)
		}
	}
	add(d)
	if strings.HasPrefix(d, "55") {
		switch {
		case len(d) == 12: // 55 + DDD + 8: acrescenta o nono dígito
			add(d[:4] + "9" + d[4:])
		case len(d) == 13 && d[4] == '9': // 55 + DDD + 9 + 8: tira o nono
			add(d[:4] + d[5:])
		}
	}
	if len(d) > 8 {
		add(d[len(d)-8:])
	}
	return out
}

// CardMaisAntigoPorTelefone é o atalho para quem só quer o card alvo, sem o
// conjunto. Ver [ResolverPorTelefone].
func CardMaisAntigoPorTelefone(ctx context.Context, kc KommoClient, telefone string) (int64, error) {
	antigo, _, err := ResolverPorTelefone(ctx, kc, telefone)
	return antigo, err
}

func soDigitos(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CasaTelefone é o veredito exportado para a ferramenta de diagnóstico do
// operador (cmd/varredura -tel) mostrar exatamente o que o resolvedor decide.
func CasaTelefone(a, b string) bool { return casaTelefone(a, b) }

// casaTelefone compara dois telefones ignorando formatação. Tolera diferença de
// código de país — um sendo sufixo do outro, com ao menos 8 dígitos em comum —
// para não errar quando o WhatsApp manda com o 55 e o Kommo guardou sem.
func casaTelefone(a, b string) bool {
	da, db := soDigitos(a), soDigitos(b)
	if da == "" || db == "" {
		return false
	}
	if da == db {
		return true
	}
	menor, maior := da, db
	if len(menor) > len(maior) {
		menor, maior = maior, menor
	}
	return len(menor) >= 8 && strings.HasSuffix(maior, menor)
}

// CardMaisAntigo resolve, a partir do lead vinculado a uma conversa, o card
// ORIGINAL do mesmo contato — o mais antigo.
//
// É a regra que impede que mover etapa, preencher campo ou aplicar tag caiam
// numa cópia "Autolead" (um segundo card do mesmo lead, criado no pós-venda ou
// remarketing) e acabem duplicando os dados, separando a conversa do card certo.
//
// É deliberadamente conservadora: se não dá para expandir o contato — o card não
// traz contato, o contato não tem outros cards, ou o Kommo falha na leitura —
// devolve o próprio lead recebido. Nunca piora o que já estava vinculado; no pior
// caso, mantém o comportamento atual. Em caso de falha de leitura, devolve o lead
// recebido JUNTO com o erro, para quem chama decidir entre reagendar ou seguir
// com o alvo de fallback.
func CardMaisAntigo(ctx context.Context, kc KommoClient, leadExternoID int64) (int64, error) {
	lead, err := kc.LeadPorID(ctx, leadExternoID)
	if err != nil {
		return leadExternoID, err
	}
	if lead.ContatoID == 0 {
		return leadExternoID, nil
	}

	leads, err := kc.LeadsDoContato(ctx, lead.ContatoID)
	if err != nil {
		return leadExternoID, err
	}
	if maisAntigo, ok := MaisAntigo(leads); ok {
		return maisAntigo.ExternoID, nil
	}
	return leadExternoID, nil
}

// MaisAntigo escolhe o card de menor data de criação. O desempate é pelo menor
// id: no Kommo o id cresce com o tempo, então o menor id é o card mais antigo —
// o que também dá a resposta certa quando o Kommo não devolve `created_at`.
func MaisAntigo(leads []Lead) (Lead, bool) {
	var escolhido Lead
	achou := false
	for _, l := range leads {
		if !achou || maisAntigoQue(l, escolhido) {
			escolhido, achou = l, true
		}
	}
	return escolhido, achou
}

func maisAntigoQue(a, b Lead) bool {
	if !a.Criado.Equal(b.Criado) {
		return a.Criado.Before(b.Criado)
	}
	return a.ExternoID < b.ExternoID
}
