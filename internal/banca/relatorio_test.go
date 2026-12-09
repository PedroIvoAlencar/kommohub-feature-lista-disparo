package banca

import (
	"bytes"
	"strings"
	"testing"
)

func TestRelatorioMostraADecisaoEEscapaAResposta(t *testing.T) {
	ev := montarBanca(12, map[string]struct{ nota, inventa, custo float64 }{
		Atual:            {4.0, 0.1, 0.001},
		"deepseek-flash": {4.4, 0.0, 0.0004},
	})
	ev.Inicio = &EventoInicio{Tipo: "banca_inicio", Semente: 3, Juizes: []string{"juiz-1", "juiz-2"},
		PrecosDe: PrecosDe, RegraDecide: RegraDeDecisao}
	ev.Momentos[0].Historico = []FalaDaCena{{Quem: "LEAD", Texto: "tem queen?"}, {Quem: "EMPRESA", Texto: "Deixa eu ver."}}
	ev.Candidatos[0].Resposta = `<script>alert("x")</script> Temos!`
	ev.Fichas = []EventoFicha{{Candidato: "gpt-4o", JSONValido: true, Extraidos: 2, ComProva: 2, Gravaria: 2, Gabarito: 3, Acertos: 1, Errados: 1}}

	var html bytes.Buffer
	if err := EscreverRelatorio(&html, MontarRelatorio(ev, 2)); err != nil {
		t.Fatalf("o template quebrou: %v", err)
	}
	pagina := html.String()
	for _, precisa := range []string{
		"<title>Qual modelo atende melhor?</title>",
		`<div class="vencedor">deepseek-flash</div>`,
		"Extração de ficha", "1 / 3", // acertos sobre o gabarito
		"tem queen?", "2 linha(s) de evento chegaram cortadas",
	} {
		if !strings.Contains(pagina, precisa) {
			t.Errorf("a página não tem %q", precisa)
		}
	}
	if strings.Contains(pagina, `<script>alert`) {
		t.Error("a resposta do modelo entrou na página sem escape")
	}
}
