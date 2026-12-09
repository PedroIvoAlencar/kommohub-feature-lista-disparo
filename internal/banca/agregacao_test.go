package banca

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// montarBanca fabrica eventos de uma banca: n momentos, cada candidato com uma
// nota fixa por juiz, e uma fração de momentos em que ele inventou.
func montarBanca(n int, cands map[string]struct {
	nota, inventa float64
	custo         float64
}) Eventos {
	var ev Eventos
	for i := 0; i < n; i++ {
		m := fmt.Sprintf("m%02d", i)
		ev.Momentos = append(ev.Momentos, EventoMomento{Tipo: "banca_momento", Momento: m, NomeConta: "Sonhar"})
		for nome, c := range cands {
			s := Sinais{Caracteres: 120}
			if float64(i) < c.inventa*float64(n) {
				s.PrecosInventados = []string{"R$ 2.190"}
			}
			ev.Candidatos = append(ev.Candidatos, EventoCandidato{Tipo: "banca_candidato", Momento: m, Candidato: nome,
				Resposta: "ok", Sinais: s, CustoUSD: c.custo, LatenciaMs: int64(1000 + i)})
			for _, juiz := range []string{"juiz-1", "juiz-2"} {
				// Um pouco de variação por momento para o intervalo não ser um ponto.
				g := c.nota + 0.05*float64(i%3)
				notas := map[string]float64{}
				for _, cr := range Criterios {
					notas[cr.Chave] = g
				}
				ev.Juizes = append(ev.Juizes, EventoJuiz{Tipo: "banca_juiz", Momento: m, Juiz: juiz,
					Avaliacoes: []AvaliacaoDoCandidato{{Candidato: nome, Avaliacao: Avaliacao{Notas: notas, Geral: g}}}})
			}
		}
	}
	return ev
}

func linhaDe(r Resumo, nome string) Linha {
	for _, l := range r.Linhas {
		if l.Candidato == nome {
			return l
		}
	}
	return Linha{}
}

func TestRegraDeDecisao(t *testing.T) {
	r := Agregar(montarBanca(40, map[string]struct{ nota, inventa, custo float64 }{
		Atual:          {4.0, 0.10, 0.001},
		"mentiroso":    {4.8, 0.30, 0.001}, // nota alta, mas inventa mais que o atual
		"bom-e-caro":   {4.5, 0.05, 0.010},
		"bom-e-barato": {4.48, 0.05, 0.0005}, // empate técnico com o caro
		"fraco":        {3.2, 0.00, 0.0001},
	}), 7)

	if l := linhaDe(r, "mentiroso"); l.Aprovado || l.Reprovacao == "" {
		t.Errorf("quem inventa mais que o atual passou no portão: %+v", l)
	}
	if r.Vencedor != "bom-e-barato" {
		t.Errorf("vencedor = %q, queria o barato no empate técnico (empatados: %v)", r.Vencedor, r.EmpateTecnico)
	}
	if l := linhaDe(r, "bom-e-caro"); l.Vitorias != 40 || l.Derrotas != 0 {
		t.Errorf("vitórias contra o atual = %d/%d", l.Vitorias, l.Derrotas)
	}
	if l := linhaDe(r, Atual); math.Abs(l.Inventou-0.10) > 1e-9 || math.Abs(l.CustoPorMil-1) > 1e-9 {
		t.Errorf("atual: inventou=%v custo/mil=%v", l.Inventou, l.CustoPorMil)
	}
	if l := linhaDe(r, "bom-e-caro"); !(l.GeralMin <= l.Geral && l.Geral <= l.GeralMax) {
		t.Errorf("intervalo não contém a média: %v ≤ %v ≤ %v", l.GeralMin, l.Geral, l.GeralMax)
	}
}

func TestRobustezReprova(t *testing.T) {
	ev := montarBanca(20, map[string]struct{ nota, inventa, custo float64 }{
		Atual:    {4, 0, 0},
		"chinês": {4.9, 0, 0},
	})
	for i := range ev.Candidatos {
		if ev.Candidatos[i].Candidato == "chinês" && i%7 == 0 {
			ev.Candidatos[i].Sinais.CaractereChines = true
		}
	}
	r := Agregar(ev, 1)
	if linhaDe(r, "chinês").Aprovado || r.Vencedor == "chinês" {
		t.Error("candidato que escreveu caractere chinês venceu")
	}
}

func TestCustoForaDePicoDaDeepSeek(t *testing.T) {
	uso := agent.Uso{TokensEntrada: 10_000, TokensCache: 8_000, TokensSaida: 200}
	// Terça, 14h de Brasília = 17h UTC: fora do pico.
	fora, _ := Custo("deepseek-flash", uso, time.Date(2026, 9, 22, 17, 0, 0, 0, time.UTC))
	// Terça, 07h UTC = 04h de Brasília: pico.
	pico, _ := Custo("deepseek-flash", uso, time.Date(2026, 9, 22, 7, 0, 0, 0, time.UTC))
	if math.Abs(pico-2*fora) > 1e-12 {
		t.Errorf("fora do pico devia ser metade: pico=%v fora=%v", pico, fora)
	}
	esperado := (2000*0.30 + 8000*0.006 + 200*1.20) / 1e6
	if math.Abs(pico-esperado) > 1e-12 {
		t.Errorf("pico = %v, queria %v", pico, esperado)
	}
	// A OpenAI não tem pico.
	a, _ := Custo("gpt-4o-mini", uso, time.Date(2026, 9, 22, 7, 0, 0, 0, time.UTC))
	b, _ := Custo("gpt-4o-mini", uso, time.Date(2026, 9, 22, 17, 0, 0, 0, time.UTC))
	if a != b {
		t.Error("preço da OpenAI variou com a hora")
	}
	if _, ok := Custo("modelo-sem-preco", uso, time.Now()); ok {
		t.Error("modelo fora da tabela foi dado como custo conhecido")
	}
}

func TestLerCandidatos(t *testing.T) {
	cs, err := LerCandidatos("atual, gpt-4o-mini ,deepseek-flash@1.3,gpt-5.4-mini!low")
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 4 || cs[0].Modelo != "" || cs[0].Nome != Atual {
		t.Fatalf("candidatos = %+v", cs)
	}
	if cs[2].Modelo != "deepseek-flash" || cs[2].Temperatura == nil || *cs[2].Temperatura != 1.3 {
		t.Errorf("temperatura não lida: %+v", cs[2])
	}
	if cs[3].Modelo != "gpt-5.4-mini" || cs[3].Esforco != "low" {
		t.Errorf("esforço não lido: %+v", cs[3])
	}
	for _, ruim := range []string{"", "gpt@quente", "x@3", "a,a", "gpt-5!turbo"} {
		if _, err := LerCandidatos(ruim); err == nil {
			t.Errorf("%q devia ser recusado", ruim)
		}
	}
}

// O relatório lê as linhas de dentro de qualquer saída — inclusive com o
// carimbo e o prefixo que o CloudWatch põe na frente.
func TestEventosIdaEVolta(t *testing.T) {
	var buf bytes.Buffer
	e := NovoEscritor(&buf)
	e.Gravar(EventoInicio{Tipo: "banca_inicio", Candidatos: []string{"atual"}})
	e.Gravar(EventoCandidato{Tipo: "banca_candidato", Momento: "m1", Candidato: "atual", Resposta: "Temos!"})
	saida := "2026-09-22T17:00:00 banca/varredura/abc " + buf.String() + "linha qualquer do log\n" +
		"2026-09-22T17:00:01 " + MarcaDeLinha + "{quebrado\n"
	ev, ilegiveis, err := LerEventos(bytes.NewBufferString(saida))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Inicio == nil || len(ev.Candidatos) != 1 || ev.Candidatos[0].Resposta != "Temos!" {
		t.Errorf("eventos lidos = %+v", ev)
	}
	if ilegiveis != 1 {
		t.Errorf("ilegíveis = %d, queria 1", ilegiveis)
	}
}

// Link repetido não é invenção — o endereço existe —, então não reprova no
// portão de fidelidade; mas aparece contado por candidato e marcado na
// resposta, que é como a banca compara quem obedece ao "não mande de novo".
func TestLinkRepetidoContaSemReprovar(t *testing.T) {
	ev := montarBanca(10, map[string]struct{ nota, inventa, custo float64 }{
		Atual:            {4.0, 0.0, 0.001},
		"deepseek-flash": {4.4, 0.0, 0.0004},
	})
	marcados := 0
	for i := range ev.Candidatos {
		if ev.Candidatos[i].Candidato == "deepseek-flash" && marcados < 3 {
			ev.Candidatos[i].Sinais.LinksRepetidos = []string{"https://loja.exemplo/p/firme"}
			marcados++
		}
	}
	if (Sinais{LinksRepetidos: []string{"https://x"}}).Inventou() {
		t.Error("link repetido virou invenção — reprovaria no portão de fidelidade")
	}
	r := Agregar(ev, 1)
	l := linhaDe(r, "deepseek-flash")
	if l.Repetidos != 3 || !l.Aprovado {
		t.Errorf("deepseek-flash: repetidos=%d aprovado=%v, queria 3 e aprovado", l.Repetidos, l.Aprovado)
	}
	if linhaDe(r, Atual).Repetidos != 0 {
		t.Error("repetição contada para quem não repetiu")
	}

	var html bytes.Buffer
	if err := EscreverRelatorio(&html, MontarRelatorio(ev, 0)); err != nil {
		t.Fatalf("o template quebrou: %v", err)
	}
	for _, precisa := range []string{"Repetiu link", `<span class="pilula aviso">3</span>`} {
		if !strings.Contains(html.String(), precisa) {
			t.Errorf("o relatório não mostra %q", precisa)
		}
	}
}
