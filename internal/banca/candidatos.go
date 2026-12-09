package banca

import (
	"fmt"
	"strconv"
	"strings"
)

// Candidato é um modelo na banca, com o jeito de rodá-lo.
//
// Temperatura é parte do candidato, não do modelo: a escala da DeepSeek nunca
// casou com a da OpenAI, e comparar os dois na temperatura de uma conta que foi
// calibrada para o outro seria medir a calibração, não o modelo.
type Candidato struct {
	// Nome é como aparece no relatório: "deepseek-flash@1.0", "gpt-5.4-mini!low".
	Nome string
	// Modelo vazio é o "atual": o modelo que cada conta usa hoje.
	Modelo      string
	Temperatura *float64
	// Esforco de raciocínio: "" não pede nada.
	Esforco string
}

// Atual é o candidato de referência — cada conta com o próprio modelo.
const Atual = "atual"

// LerCandidatos lê a lista da linha de comando: nomes separados por vírgula,
// "@temperatura" e "!esforço" opcionais. "atual" é o modelo de cada conta.
//
//	atual,gpt-4o-mini,deepseek-flash@1.0,gpt-5.4-mini!low
func LerCandidatos(spec string) ([]Candidato, error) {
	var out []Candidato
	vistos := map[string]bool{}
	for _, parte := range strings.Split(spec, ",") {
		parte = strings.TrimSpace(parte)
		if parte == "" {
			continue
		}
		c := Candidato{Nome: parte}
		resto := parte
		if i := strings.Index(resto, "!"); i >= 0 {
			c.Esforco = resto[i+1:]
			resto = resto[:i]
		}
		if i := strings.Index(resto, "@"); i >= 0 {
			t, err := strconv.ParseFloat(resto[i+1:], 64)
			if err != nil || t < 0 || t > 2 {
				return nil, fmt.Errorf("temperatura inválida em %q: use um número de 0 a 2", parte)
			}
			c.Temperatura = &t
			resto = resto[:i]
		}
		if resto != Atual {
			c.Modelo = resto
		}
		if c.Esforco != "" && c.Esforco != "low" && c.Esforco != "medium" && c.Esforco != "high" && c.Esforco != "minimal" && c.Esforco != "none" {
			return nil, fmt.Errorf("esforço inválido em %q: use low, medium, high, minimal ou none", parte)
		}
		if vistos[c.Nome] {
			return nil, fmt.Errorf("candidato repetido: %q", c.Nome)
		}
		vistos[c.Nome] = true
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("nenhum candidato em %q", spec)
	}
	return out, nil
}
