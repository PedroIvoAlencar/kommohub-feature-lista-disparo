// Package contrato guarda os exemplos de cada mensagem do protocolo — o
// teste de contrato dos dois lados. O núcleo e cada serviço decodificam as
// mesmas fixtures nos seus testes: se um lado mudar um campo, o teste do
// outro quebra antes do deploy. Só código de teste importa este pacote.
package contrato

import (
	"embed"
	"fmt"
)

//go:embed fixtures/*.json
var fixtures embed.FS

// Fixture devolve o JSON de exemplo pelo nome ("evento_pergunta").
func Fixture(nome string) []byte {
	b, err := fixtures.ReadFile("fixtures/" + nome + ".json")
	if err != nil {
		panic(fmt.Sprintf("fixture %q não existe: %v", nome, err))
	}
	return b
}
