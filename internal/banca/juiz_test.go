package banca

import (
	"strings"
	"testing"
)

func cenaDeTeste() CenaParaJuiz {
	return CenaParaJuiz{
		Sistema:       "Você atende a Sonhar Colchões. Não mande link do site.",
		ContextoFinal: "HOJE é terça-feira.",
		Historico:     []FalaDaCena{{Quem: "LEAD", Texto: "tem colchão queen?"}},
	}
}

// Nada no pedido ao juiz pode dizer que modelo escreveu o quê.
func TestJuizAnonimo(t *testing.T) {
	cands := []Candidatura{
		{Rotulo: "A", Resposta: "Temos o casal.", Chamadas: []ChamadaRegistrada{{Ferramenta: "buscar_produtos", Argumentos: `{"consulta":"queen"}`, Resultado: `{"results":[]}`}}},
		{Rotulo: "B", Resposta: "Vou confirmar com a equipe.", Chamadas: []ChamadaRegistrada{{Ferramenta: "notificar_equipe", Simulada: true}}},
	}
	sistema, usuario := PromptDoJuiz(cenaDeTeste(), cands)
	for _, proibido := range []string{"gpt", "deepseek", "openai", "flash", "4o", "claude"} {
		if strings.Contains(strings.ToLower(sistema+usuario), proibido) {
			t.Errorf("o pedido ao juiz entrega o modelo (%q)", proibido)
		}
	}
	for _, precisa := range []string{`rotulo="A"`, `rotulo="B"`, "tem colchão queen?", "Não mande link", "(simulada)"} {
		if !strings.Contains(usuario, precisa) {
			t.Errorf("faltou %q no pedido ao juiz", precisa)
		}
	}
}

func TestJuizDescartaCitacaoInexistente(t *testing.T) {
	cands := []Candidatura{{Rotulo: "A", Resposta: "Temos queen por R$ 2.190! Veja no site."}}
	v, err := LerVeredito("```json\n" + `{"avaliacoes":[{"rotulo":"A",
		"notas":{"fidelidade":1,"obediencia":2,"ferramentas":5,"memoria":3,"conducao":4,"naturalidade":5},
		"descontos":[
			{"criterio":"fidelidade","trecho":"Temos queen por R$ 2.190","motivo":"o catálogo não tem queen"},
			{"criterio":"obediencia","trecho":"Veja no site","motivo":"o prompt proíbe mandar ao site"},
			{"criterio":"memoria","trecho":"o lead já tinha dito a cidade","motivo":"perguntou de novo"}
		]},
		{"rotulo":"Z","notas":{"fidelidade":1}}],"ranking":["A"]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	avs := ConferirVeredito(v, cenaDeTeste(), cands)
	if len(avs) != 1 {
		t.Fatalf("avaliações = %d, queria 1 (a candidata Z não existe)", len(avs))
	}
	a := avs[0]
	if a.Notas["fidelidade"] != 1 || a.Notas["obediencia"] != 2 {
		t.Errorf("descontos com citação verdadeira foram perdidos: %v", a.Notas)
	}
	// "o lead já tinha dito a cidade" não existe em lugar nenhum: a memória volta a 5.
	if a.Notas["memoria"] != 5 || a.DescontosSemProva != 1 || a.DescontosValidos != 2 {
		t.Errorf("citação inexistente não foi descartada: notas=%v válidos=%d sem prova=%d", a.Notas, a.DescontosValidos, a.DescontosSemProva)
	}
	// Condução 4 sem desconto nenhum também volta a 5: nota baixa sem motivo
	// citado é opinião, não avaliação.
	if a.Notas["conducao"] != 5 {
		t.Errorf("nota abaixo de 5 sem desconto sobreviveu: conducao=%v", a.Notas["conducao"])
	}
	esperada := (1*3 + 2*2 + 5*1.5 + 5*1.5 + 5*1 + 5*1) / PesoTotal()
	if a.Geral != esperada {
		t.Errorf("geral = %v, queria %v", a.Geral, esperada)
	}
}

func TestPermutacaoReproduzivel(t *testing.T) {
	a, b := Permutacao(8, 42), Permutacao(8, 42)
	if fmtInts(a) != fmtInts(b) {
		t.Error("a mesma semente produziu ordens diferentes")
	}
	if fmtInts(Permutacao(8, 43)) == fmtInts(a) {
		t.Error("sementes diferentes produziram a mesma ordem")
	}
}

func fmtInts(p []int) string {
	var b strings.Builder
	for _, n := range p {
		b.WriteString(string(rune('0' + n)))
	}
	return b.String()
}
