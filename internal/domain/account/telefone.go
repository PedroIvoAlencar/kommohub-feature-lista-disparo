package account

import (
	"regexp"
	"strconv"
	"strings"
)

// Telefone brasileiro em três usos que NÃO podem se confundir:
//
//   - NormalizarTelefoneBR transforma o que uma pessoa digitou numa planilha
//     ("(11) 98888-7777", "=\"011988887777\"", "31 8888-7777") na grafia de
//     armazenamento: só dígitos, com 55.
//   - ChaveTelefone é a identidade do número: a MESMA para "553188887777" e
//     "5531988887777". O WhatsApp entrega muitos celulares antigos sem o nono
//     dígito, e uma planilha traz com — sem a chave, a primeira mensagem do
//     lead importado abriria uma segunda conversa.
//   - VariantesDeConversa são as grafias que valem procurar no banco. Só com e
//     sem o nono dígito: o miolo de 8 dígitos de VariantesBusca serve para a
//     busca frouxa do Kommo, mas casaria números de DDDs diferentes aqui.

// Telefone é o resultado da normalização.
type Telefone struct {
	// Digitos é a grafia de armazenamento: 55 + DDD + assinante, ou o número
	// estrangeiro completo quando veio com "+".
	Digitos string
	// Fixo diz que o assinante começa com 2–5: telefone fixo, que não tem
	// WhatsApp na maioria dos casos. Não é erro — é aviso.
	Fixo bool
	// Estrangeiro diz que o número veio com código de país diferente de 55.
	Estrangeiro bool
	// VariosNumeros diz que a célula tinha mais de um número; ficou o primeiro.
	VariosNumeros bool
}

// ErroTelefone diz por que a célula não virou telefone, em código estável
// (a tela traduz) e em frase que diz o que fazer.
type ErroTelefone struct {
	Codigo string
	Msg    string
}

func (e *ErroTelefone) Error() string { return e.Msg }

var (
	notacaoCientifica  = regexp.MustCompile(`^\d+([.,]\d+)?[eE]\+?\d+$`)
	separadorDeNumeros = regexp.MustCompile(`\s*(/|;|,|\bou\b)\s*`)
)

// dddsValidos são os códigos de área em uso no Brasil (Anatel). Um DDD fora
// daqui é quase sempre um número truncado ou com dígito a mais.
var dddsValidos = map[string]bool{}

func init() {
	for _, faixa := range [][2]int{
		{11, 19}, {21, 22}, {24, 24}, {27, 28}, {31, 35}, {37, 38},
		{41, 49}, {51, 51}, {53, 55}, {61, 69}, {71, 71}, {73, 75},
		{77, 77}, {79, 79}, {81, 89}, {91, 99},
	} {
		for d := faixa[0]; d <= faixa[1]; d++ {
			dddsValidos[strconv.Itoa(d)] = true
		}
	}
}

// DDDValido diz se o código de área existe no Brasil.
func DDDValido(ddd string) bool { return dddsValidos[ddd] }

// NormalizarTelefoneBR lê um telefone como uma pessoa o escreve e devolve a
// grafia de armazenamento. dddPadrao completa números sem DDD ("98888-7777").
func NormalizarTelefoneBR(bruto, dddPadrao string) (Telefone, *ErroTelefone) {
	s := strings.TrimSpace(bruto)
	// O truque do Excel para não perder o zero à esquerda: ="011988887777".
	s = strings.TrimPrefix(s, "=")
	s = strings.Trim(s, "\"' ")
	if s == "" {
		return Telefone{}, &ErroTelefone{"telefone_vazio", "A linha está sem telefone."}
	}
	if notacaoCientifica.MatchString(strings.ReplaceAll(s, " ", "")) {
		return Telefone{}, &ErroTelefone{"notacao_cientifica",
			"O Excel converteu o telefone em número científico (ex.: 5,5E+12). Formate a coluna como Texto e exporte de novo."}
	}

	var out Telefone
	if partes := separadorDeNumeros.Split(s, -1); len(partes) > 1 {
		for _, p := range partes {
			if soDigitos(p) != "" {
				s = p
				break
			}
		}
		out.VariosNumeros = true
	}

	comMais := strings.HasPrefix(strings.TrimSpace(s), "+")
	d := soDigitos(s)
	if d == "" {
		return Telefone{}, &ErroTelefone{"telefone_invalido", "O telefone não tem números."}
	}

	doExterior := comMais
	if !comMais && strings.HasPrefix(d, "00") {
		d, doExterior = d[2:], true
	}
	if doExterior && !strings.HasPrefix(d, "55") {
		if len(d) < 8 || len(d) > 15 {
			return Telefone{}, &ErroTelefone{"telefone_invalido", "O número estrangeiro precisa ter de 8 a 15 dígitos."}
		}
		out.Digitos, out.Estrangeiro = d, true
		return out, nil
	}

	// Daqui em diante é Brasil. Com 55 à frente e 12–13 dígitos, o 55 é o
	// código do país (DDD 55 com número nacional tem 10–11 dígitos).
	nacional := d
	switch {
	case (len(d) == 12 || len(d) == 13) && strings.HasPrefix(d, "55"):
		nacional = d[2:]
	case strings.HasPrefix(d, "0"):
		// Prefixo de tronco (0) e, às vezes, código de operadora: 0 21 11 9…
		nacional = strings.TrimLeft(d, "0")
		if len(nacional) == 12 || len(nacional) == 13 {
			nacional = nacional[2:]
		}
	}

	if len(nacional) == 8 || len(nacional) == 9 {
		if !DDDValido(dddPadrao) {
			return Telefone{}, &ErroTelefone{"sem_ddd",
				"O telefone está sem DDD. Inclua o DDD na planilha ou escolha um DDD padrão na importação."}
		}
		nacional = dddPadrao + nacional
	}
	if len(nacional) != 10 && len(nacional) != 11 {
		return Telefone{}, &ErroTelefone{"telefone_invalido",
			"O telefone precisa de DDD e 8 ou 9 dígitos, como (11) 98888-7777."}
	}
	ddd, assinante := nacional[:2], nacional[2:]
	if !DDDValido(ddd) {
		return Telefone{}, &ErroTelefone{"ddd_invalido", "O DDD " + ddd + " não existe. Confira o número."}
	}

	switch {
	case len(assinante) == 9 && assinante[0] == '9':
		// celular no formato atual
	case len(assinante) == 8 && assinante[0] >= '6' && assinante[0] <= '9':
		// Celular antigo, anterior ao nono dígito: guarda na forma atual.
		assinante = "9" + assinante
	case len(assinante) == 8 && assinante[0] >= '2' && assinante[0] <= '5':
		out.Fixo = true
	default:
		return Telefone{}, &ErroTelefone{"telefone_invalido",
			"O número não parece celular nem fixo brasileiro. Confira os dígitos."}
	}

	out.Digitos = "55" + ddd + assinante
	return out, nil
}

// ChaveTelefone é a identidade do número: celular brasileiro sempre na forma
// com o nono dígito. Fixo, estrangeiro e o que não for reconhecível passam
// como estão — a chave nunca inventa dígito onde não sabe.
func ChaveTelefone(fone string) string {
	d := soDigitos(fone)
	if len(d) == 12 && strings.HasPrefix(d, "55") && ehInicioDeCelularAntigo(d[4]) {
		return d[:4] + "9" + d[4:]
	}
	return d
}

// VariantesDeConversa são as grafias em que o mesmo celular pode estar gravado
// numa conversa: a recebida e a com/sem nono dígito. Nunca o miolo de 8
// dígitos — "88887777" é o mesmo final em 67 DDDs.
func VariantesDeConversa(fone string) []string {
	d := soDigitos(fone)
	if d == "" {
		return nil
	}
	out := []string{d}
	if !strings.HasPrefix(d, "55") {
		return out
	}
	switch {
	case len(d) == 12 && ehInicioDeCelularAntigo(d[4]):
		out = append(out, d[:4]+"9"+d[4:])
	case len(d) == 13 && d[4] == '9' && ehInicioDeCelularAntigo(d[5]):
		out = append(out, d[:4]+d[5:])
	}
	return out
}

// ehInicioDeCelularAntigo: antes do nono dígito, celular começava em 6–9 e
// fixo em 2–5. É o que diz se "553188887777" é celular sem o 9 ou um fixo.
func ehInicioDeCelularAntigo(c byte) bool { return c >= '6' && c <= '9' }
