package handlers

import "testing"

// A instrução viaja colada ao resultado do catálogo para valer em toda conta,
// sem depender do prompt de cada uma — e os TRÊS lados dela vêm de incidente
// real. Com url, o modelo tratava o link como algo a OFERECER ("posso te
// mandar?"). Sem url, pressionado por um "manda o link", ele INVENTOU um
// domínio e um lead de verdade recebeu um 404 (conversa da Sonhar, 20/09). E a
// ordem de escrever o link, sem ressalva, fazia a mesma página ir de novo a
// cada pergunta sobre o item (conversa de teste da Sonhar, 23/09).
func TestInstrucaoDeLink(t *testing.T) {
	comURL := `{"results":[{"code":"TN-150","url":"https://exemplo.com/imoveis/tn-150"}]}`
	nota := instrucaoDeLink(comURL)
	for _, trecho := range []string{"ainda NÃO recebeu", "NUNCA pergunte se pode enviar", "não se repete"} {
		if !contains(nota, trecho) {
			t.Errorf("com url, instrução sem o trecho %q: %s", trecho, nota)
		}
	}
	for _, proibido := range []string{"ESCREVA O LINK DELE", "NÃO escreva"} {
		if contains(nota, proibido) {
			t.Errorf("com url, a instrução não pode trazer %q: %s", proibido, nota)
		}
	}

	// Sem link nenhum, o silêncio deixava o modelo livre para inventar — a
	// proibição precisa estar escrita.
	semURL := instrucaoDeLink(`{"results":[{"code":"TN-150","price":69000}]}`)
	if !contains(semURL, "NÃO escreva nenhum link") {
		t.Errorf("sem url, a instrução tem que PROIBIR inventar link; veio %q", semURL)
	}

	// Um campo chamado "url" não é link: vazio ou relativo, não há endereço que
	// o lead abra — e o nome do campo muda de um catálogo para outro.
	for _, semEndereco := range []string{
		`{"results":[{"code":"TN-150","url":""}]}`,
		`{"results":[{"code":"TN-150","url":"/imoveis/tn-150"}]}`,
	} {
		if n := instrucaoDeLink(semEndereco); !contains(n, "NÃO escreva nenhum link") {
			t.Errorf("campo url sem endereço (%s) liberou link; veio %q", semEndereco, n)
		}
	}

	// Endereço embutido no texto (sem campo url) conta como link presente:
	// proibir aqui esconderia um link legítimo do catálogo.
	comHTTP := instrucaoDeLink(`os modelos estão em https://exemplo.com/produtos`)
	if contains(comHTTP, "NÃO escreva") {
		t.Errorf("resultado com http explícito não pode cair na proibição; veio %q", comHTTP)
	}
}
