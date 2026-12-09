package handlers

import (
	"strings"
	"testing"
)

// O bloco de contexto é o que o agente sabe sobre o lead quando começa a
// falar. Sem ele, a IA pergunta o nome de quem já se apresentou e oferece o
// que já foi orçado — e isso não soa a robô por falta de eloquência, soa por
// incompetência.
//
// Função pura: cada linha daqui é uma decisão de produto testável sem banco.

func TestBlocoDeContextoLevaOQueUmVendedorSaberia(t *testing.T) {
	bloco := blocoDeContexto(contextoDoLead{
		Nome:        "Marina",
		Empresa:     "Sonhar Colchões",
		Funil:       "Vendas",
		Etapa:       "Proposta enviada",
		Preenchidos: []string{"Tamanho: casal", "Orçamento: até 3 mil"},
		Pendentes:   []string{"Cidade de entrega"},
		Responsavel: "Karol",
		Resumo:      "Intenção: comprar colchão casal. Objeções: preço.",
	})

	for _, quero := range []string{
		"Marina", "Sonhar Colchões", "Vendas", "Proposta enviada",
		"Tamanho: casal", "Cidade de entrega", "Karol", "Objeções: preço",
	} {
		if !strings.Contains(bloco, quero) {
			t.Errorf("faltou %q no bloco:\n%s", quero, bloco)
		}
	}
}

// Conta nova, lead que acabou de chegar: não há o que dizer. Bloco vazio é o
// certo — um esqueleto ("Etapa: ") é pior que silêncio, porque ensina o modelo
// a falar de campos em branco.
func TestBlocoDeContextoVazioNaoVirEsqueleto(t *testing.T) {
	// Exato, não TrimSpace: mesmo as duas quebras de linha do separador são
	// token pago em toda conversa nova, e é a ausência delas que prova o
	// early return.
	if bloco := blocoDeContexto(contextoDoLead{}); bloco != "" {
		t.Errorf("sem dado nenhum o bloco tem de sair vazio; veio:\n%q", bloco)
	}
	// E com um dado só, só aquela linha aparece.
	bloco := blocoDeContexto(contextoDoLead{Nome: "Ana"})
	if strings.Contains(bloco, "Etapa") || strings.Contains(bloco, "Responsável") {
		t.Errorf("linha de campo vazio entrou no bloco:\n%s", bloco)
	}
	if !strings.Contains(bloco, "Ana") {
		t.Errorf("o dado que existe sumiu:\n%s", bloco)
	}
}

// A distinção que evita a pergunta repetida: o que JÁ está na ficha não pode
// ser apresentado como pendente.
func TestBlocoSeparaFichaPreenchidaDePendente(t *testing.T) {
	bloco := blocoDeContexto(contextoDoLead{
		Preenchidos: []string{"Tamanho: casal"},
		Pendentes:   []string{"Cidade de entrega"},
	})
	posPreenchido := strings.Index(bloco, "Tamanho: casal")
	posPendente := strings.Index(bloco, "Cidade de entrega")
	if posPreenchido < 0 || posPendente < 0 {
		t.Fatalf("bloco perdeu um dos lados da ficha:\n%s", bloco)
	}
	// O texto precisa deixar claro que um já foi respondido e o outro falta —
	// senão o modelo trata os dois como perguntas em aberto.
	antes := bloco[:posPendente]
	if !strings.Contains(strings.ToLower(antes), "já") {
		t.Errorf("o bloco não diz que a ficha preenchida JÁ foi respondida:\n%s", bloco)
	}
	if !strings.Contains(strings.ToLower(bloco), "falta") {
		t.Errorf("o bloco não diz o que ainda falta:\n%s", bloco)
	}
}

// O intervalo entre falas: o modelo não distinguia "vou pensar" de 30 segundos
// atrás de "vou pensar" de três dias atrás, e respondia aos dois como se
// fossem a frase seguinte. É o defeito de ritmo mais visível que existe.
func TestMarcadorDeIntervaloSoApareceQuandoImporta(t *testing.T) {
	casos := []struct {
		minutos int
		quero   string
	}{
		{0, ""},      // mesma rajada
		{7, ""},      // ainda é a mesma conversa
		{90, "hora"}, // pausa longa
		{60 * 26, "dia"},
		{60 * 24 * 9, "semana"},
	}
	for _, caso := range casos {
		got := marcadorDeIntervalo(caso.minutos)
		if caso.quero == "" {
			if got != "" {
				t.Errorf("%d min: marcador = %q, queria nenhum — carimbar 40 mensagens custa por nada", caso.minutos, got)
			}
			continue
		}
		if !strings.Contains(got, caso.quero) {
			t.Errorf("%d min: marcador = %q, queria citar %q", caso.minutos, got, caso.quero)
		}
	}
}

// O espelho de "O lead JÁ informou": o que o lead JÁ recebeu. Sem esta linha
// o modelo reenviava a mesma página a cada pergunta sobre o item (conversa de
// teste da Sonhar, 23/09: o link do Orthosono de novo 36 segundos depois).
func TestBlocoDeContextoListaOsLinksQueOLeadJaRecebeu(t *testing.T) {
	bloco := blocoDeContexto(contextoDoLead{LinksRecebidos: []string{
		"https://loja.com/p/firme", "https://loja.com/p/box",
	}})
	for _, quero := range []string{
		"JÁ recebeu estes links", "https://loja.com/p/firme", "https://loja.com/p/box",
		"Não mande nenhum deles de novo", "pedir o link outra vez",
	} {
		if !strings.Contains(bloco, quero) {
			t.Errorf("faltou %q no bloco:\n%s", quero, bloco)
		}
	}

	// Sem link enviado, nenhuma linha — nem a regra solta.
	if strings.Contains(blocoDeContexto(contextoDoLead{Nome: "Ana"}), "link") {
		t.Error("conversa sem link enviado ganhou linha de links")
	}

	// O teto guarda os MAIS RECENTES: é deles que o lead tem a tela cheia.
	var muitos []string
	for i := 1; i <= tetoDeLinksNoContexto+3; i++ {
		muitos = append(muitos, "https://loja.com/p/"+itoa(i))
	}
	bloco = blocoDeContexto(contextoDoLead{LinksRecebidos: muitos})
	if strings.Contains(bloco, "https://loja.com/p/1\n") || strings.Contains(bloco, "https://loja.com/p/3\n") {
		t.Errorf("os mais antigos deviam sair pelo teto:\n%s", bloco)
	}
	if !strings.Contains(bloco, "https://loja.com/p/"+itoa(tetoDeLinksNoContexto+3)) ||
		!strings.Contains(bloco, "https://loja.com/p/4\n") {
		t.Errorf("os %d mais recentes deviam ficar:\n%s", tetoDeLinksNoContexto, bloco)
	}
}

// A query devolve do mais novo para o mais velho; a lista sai na ordem em que
// cada página foi enviada pela primeira vez, uma vez só — "https://www.x/p/" e
// "x/p" são a mesma página para quem recebe.
func TestLinksDistintos(t *testing.T) {
	corpos := []string{ // do mais novo para o mais velho
		"de novo: https://WWW.loja.com/p/firme/ e o novo https://loja.com/p/casal",
		"Oi! Sem link aqui.",
		"Link e detalhes: https://loja.com/p/firme. Quer saber mais?",
	}
	veio := linksDistintos(corpos)
	queria := []string{"https://loja.com/p/firme", "https://loja.com/p/casal"}
	if strings.Join(veio, " ") != strings.Join(queria, " ") {
		t.Errorf("linksDistintos = %q, queria %q", veio, queria)
	}
	if linksDistintos(nil) != nil {
		t.Error("sem mensagem enviada, sem link")
	}
}
