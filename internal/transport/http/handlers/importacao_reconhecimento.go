package handlers

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Reconhecimento de colunas da planilha: para cada coluna, um palpite de
// destino (nome, telefone, etapa, responsável, um campo da ficha…) com a
// confiança e o motivo. É PALPITE — quem importa confere e ajusta antes de
// executar. Por isso não há IA aqui: nome da coluna e conteúdo bastam para as
// listas reais, e o resultado é o mesmo toda vez para o mesmo arquivo.

// catalogoDaImportacao é o que a conta tem para casar a planilha: lido UMA vez
// por requisição, nunca por linha.
type catalogoDaImportacao struct {
	funis   []dbv1.Pipeline
	etapas  []dbv1.PipelineStage
	campos  []dbv1.CustomField // só de lead — a ficha não guarda contato nem empresa
	membros []dbv1.ListarElegiveisV1Row
	// numerosDaCasa são as chaves dos telefones da equipe (destinatários do
	// resumo) e dos próprios WhatsApps da conta: nunca viram lead.
	numerosDaCasa map[string]bool
	local         *time.Location
}

// Sinônimos de cabeçalho, já normalizados (minúsculas, sem acento, só letras e
// números separados por espaço).
var sinonimosDeCabecalho = map[gen.ImportTargetKind][]string{
	"name": {"nome", "nome completo", "cliente", "nome do cliente", "contato", "nome do contato",
		"lead", "nome do lead", "name", "full name", "first name"},
	"phone": {"telefone", "fone", "tel", "celular", "cel", "whatsapp", "whats", "zap", "wpp",
		"numero", "mobile", "phone", "telefone celular", "telefone 1", "celular 1",
		"numero do whatsapp", "whatsapp do cliente", "telefone do cliente"},
	"phone_ddd": {"ddd"},
	"stage":     {"etapa", "estagio", "fase", "status", "stage", "etapa do funil", "status do lead"},
	"pipeline":  {"funil", "pipeline", "funil de vendas"},
	"assignee": {"responsavel", "vendedor", "vendedora", "atendente", "consultor", "consultora",
		"corretor", "corretora", "dono", "owner", "sdr", "usuario responsavel", "responsavel pelo lead"},
}

var sinonimosDeEmail = []string{"email", "e mail", "mail", "endereco de email"}

var padraoEmail = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// normalizarRotulo deixa o texto comparável: minúsculas, sem acento, só letras
// e números separados por um espaço.
func normalizarRotulo(s string) string {
	s = semAcento(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	espaco := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			espaco = false
			continue
		}
		if !espaco && b.Len() > 0 {
			b.WriteByte(' ')
			espaco = true
		}
	}
	return strings.TrimSpace(b.String())
}

// candidato é um destino possível para uma coluna, com a nota (0–1) e o porquê.
type candidato struct {
	coluna int
	alvo   gen.ImportTarget
	nota   float64
	motivo string
}

// chaveDoAlvo diz se dois candidatos disputam o MESMO destino: telefone é um
// só; campo é um por field_id.
func chaveDoAlvo(a gen.ImportTarget) string {
	if a.FieldID != nil {
		return string(a.Kind) + ":" + a.FieldID.String()
	}
	return string(a.Kind)
}

// reconhecerColunas devolve as colunas com amostras, preenchimento e o palpite.
func reconhecerColunas(cabecalhos []string, linhas [][]string, cat catalogoDaImportacao) []gen.ImportColumn {
	colunas := make([]gen.ImportColumn, len(cabecalhos))
	var candidatos []candidato
	for i, cab := range cabecalhos {
		valores := valoresDaColuna(linhas, i, 200)
		col := gen.ImportColumn{Index: i, Header: cab, Samples: amostras(valores, 5)}
		if len(linhas) > 0 {
			col.FillRate = float64(contarPreenchidas(linhas, i)) / float64(len(linhas))
		}
		colunas[i] = col
		candidatos = append(candidatos, candidatosDaColuna(i, cab, valores, cat)...)
	}

	// Atribuição gulosa: a maior nota leva, um destino por coluna e uma
	// coluna por destino. Empate vai para a coluna mais à esquerda, que é onde
	// as planilhas põem o principal.
	slices.SortStableFunc(candidatos, func(a, b candidato) int {
		if c := cmp.Compare(b.nota, a.nota); c != 0 {
			return c
		}
		return cmp.Compare(a.coluna, b.coluna)
	})
	colunaUsada := map[int]bool{}
	alvoUsado := map[string]bool{}
	for _, c := range candidatos {
		if c.nota < 0.5 || colunaUsada[c.coluna] {
			continue
		}
		k := chaveDoAlvo(c.alvo)
		if c.alvo.Kind != "ignore" && alvoUsado[k] {
			continue
		}
		colunaUsada[c.coluna] = true
		if c.alvo.Kind != "ignore" {
			alvoUsado[k] = true
		}
		colunas[c.coluna].Suggestion = &gen.ImportSuggestion{
			Target:     c.alvo,
			Confidence: confianca(c.nota),
			Reason:     c.motivo,
		}
	}
	return colunas
}

func confianca(nota float64) gen.ImportSuggestionConfidence {
	switch {
	case nota >= 0.9:
		return "high"
	case nota >= 0.6:
		return "medium"
	default:
		return "low"
	}
}

// candidatosDaColuna junta o que o NOME da coluna sugere e o que o CONTEÚDO
// sugere. Para o mesmo destino fica a maior das duas notas; quando os dois
// concordam, a nota sobe um pouco — é o caso mais confiável.
func candidatosDaColuna(i int, cabecalho string, valores []string, cat catalogoDaImportacao) []candidato {
	norm := normalizarRotulo(cabecalho)
	porAlvo := map[string]*candidato{}
	somar := func(alvo gen.ImportTarget, nota float64, motivo string) {
		k := chaveDoAlvo(alvo)
		if atual, ok := porAlvo[k]; ok {
			if nota > atual.nota {
				atual.nota, atual.motivo = min(1, nota+0.05), motivo+" e pelo nome da coluna"
			} else {
				atual.nota = min(1, atual.nota+0.05)
			}
			return
		}
		porAlvo[k] = &candidato{coluna: i, alvo: alvo, nota: nota, motivo: motivo}
	}

	// Pelo nome da coluna.
	for kind, sinonimos := range sinonimosDeCabecalho {
		if nota := notaDeCabecalho(norm, sinonimos); nota > 0 {
			somar(gen.ImportTarget{Kind: kind}, nota, "pelo nome da coluna")
		}
	}
	for _, campo := range cat.campos {
		if nota := notaDeCampo(norm, normalizarRotulo(campo.Name)); nota > 0 {
			id := campo.ID
			somar(gen.ImportTarget{Kind: "field", FieldID: &id}, nota, "pelo nome do campo \""+campo.Name+"\"")
		}
	}
	// E-mail só tem destino se a ficha tiver um campo de e-mail. Sem ele, a
	// coluna é sugerida como ignorada — com o motivo, para a pessoa saber que
	// pode criar o campo.
	if notaDeCabecalho(norm, sinonimosDeEmail) > 0 {
		if campo, ok := campoDeEmail(cat.campos); ok {
			id := campo.ID
			somar(gen.ImportTarget{Kind: "field", FieldID: &id}, 0.9, "e-mail vai para o campo \""+campo.Name+"\"")
		} else {
			somar(gen.ImportTarget{Kind: "ignore"}, 0.6, "a ficha não tem campo de e-mail — crie um em Campos para importar esta coluna")
		}
	}

	// Pelo conteúdo.
	if len(valores) > 0 {
		total := float64(len(valores))
		fracao := func(f func(string) bool) float64 {
			n := 0
			for _, v := range valores {
				if f(v) {
					n++
				}
			}
			return float64(n) / total
		}
		pct := func(f float64) string { return strconv.Itoa(int(f*100+0.5)) + "%" }

		if f := fracao(pareceTelefone); f >= 0.8 {
			somar(gen.ImportTarget{Kind: "phone"}, 0.9, "pelo conteúdo: "+pct(f)+" são telefones")
		}
		if f := fracao(func(v string) bool { return account.DDDValido(strings.TrimSpace(v)) }); f >= 0.8 {
			somar(gen.ImportTarget{Kind: "phone_ddd"}, 0.85, "pelo conteúdo: "+pct(f)+" são DDDs")
		}
		if f := fracao(pareceNomeDePessoa); f >= 0.7 {
			somar(gen.ImportTarget{Kind: "name"}, 0.6, "pelo conteúdo: parece nome de pessoa")
		}
		if f := fracao(func(v string) bool { return etapaPorNome(cat, v, "") != nil }); f >= 0.7 {
			somar(gen.ImportTarget{Kind: "stage"}, 0.85, "pelo conteúdo: "+pct(f)+" são etapas do funil")
		}
		if f := fracao(func(v string) bool { return funilPorNome(cat, v) != nil }); f >= 0.7 {
			somar(gen.ImportTarget{Kind: "pipeline"}, 0.85, "pelo conteúdo: "+pct(f)+" são nomes de funil")
		}
		if f := fracao(func(v string) bool { _, ok := membroPorTexto(cat, v); return ok }); f >= 0.7 {
			somar(gen.ImportTarget{Kind: "assignee"}, 0.85, "pelo conteúdo: "+pct(f)+" são pessoas da equipe")
		}
		if f := fracao(func(v string) bool { return padraoEmail.MatchString(v) }); f >= 0.8 {
			if campo, ok := campoDeEmail(cat.campos); ok {
				id := campo.ID
				somar(gen.ImportTarget{Kind: "field", FieldID: &id}, 0.9, "pelo conteúdo: "+pct(f)+" são e-mails")
			}
		}
		for _, campo := range cat.campos {
			tipo := tipoCanonicoCampo(campo.FieldType)
			if tipo != "select" && tipo != "multiselect" {
				continue
			}
			f := fracao(func(v string) bool {
				if tipo == "multiselect" {
					return len(casarOpcoes(campo.Enums, v)) > 0
				}
				_, ok := casarOpcao(campo.Enums, v)
				return ok
			})
			if f >= 0.7 {
				id := campo.ID
				somar(gen.ImportTarget{Kind: "field", FieldID: &id}, 0.85,
					"pelo conteúdo: "+pct(f)+" são opções de \""+campo.Name+"\"")
			}
		}
		// Data só aponta um campo se a ficha tiver UM campo de data: com dois,
		// o conteúdo não diz qual é qual.
		if campo, ok := unicoCampoDeData(cat.campos); ok {
			if f := fracao(func(v string) bool { _, _, ok := parseData(v, cat.local); return ok }); f >= 0.8 {
				id := campo.ID
				somar(gen.ImportTarget{Kind: "field", FieldID: &id}, 0.55, "pelo conteúdo: são datas")
			}
		}
	}

	out := make([]candidato, 0, len(porAlvo))
	for _, c := range porAlvo {
		out = append(out, *c)
	}
	return out
}

// notaDeCabecalho: igual a um sinônimo vale 1; conter um sinônimo como palavra
// inteira ("Telefone do cliente" contém "telefone") vale 0.8.
func notaDeCabecalho(norm string, sinonimos []string) float64 {
	if norm == "" {
		return 0
	}
	melhor := 0.0
	palavras := " " + norm + " "
	for _, s := range sinonimos {
		switch {
		case norm == s:
			return 1
		case strings.Contains(palavras, " "+s+" "):
			melhor = max(melhor, 0.8)
		}
	}
	return melhor
}

// notaDeCampo casa o cabeçalho com o nome de um campo da ficha: igual vale 1;
// todas as palavras do campo no cabeçalho, 0.8; todas as do cabeçalho no
// campo ("Renda" x "Renda mensal"), 0.6.
func notaDeCampo(cabecalho, campo string) float64 {
	if cabecalho == "" || campo == "" {
		return 0
	}
	if cabecalho == campo {
		return 1
	}
	pc, pf := palavrasDe(cabecalho), palavrasDe(campo)
	switch {
	case len(pf) > 0 && contidoEm(pf, pc):
		return 0.8
	case len(pc) > 0 && contidoEm(pc, pf):
		return 0.6
	}
	return 0
}

func campoDeEmail(campos []dbv1.CustomField) (dbv1.CustomField, bool) {
	for _, c := range campos {
		if notaDeCabecalho(normalizarRotulo(c.Name), sinonimosDeEmail) > 0 {
			return c, true
		}
	}
	return dbv1.CustomField{}, false
}

func unicoCampoDeData(campos []dbv1.CustomField) (dbv1.CustomField, bool) {
	var achado dbv1.CustomField
	n := 0
	for _, c := range campos {
		if t := tipoCanonicoCampo(c.FieldType); t == "date" || t == "datetime" {
			achado, n = c, n+1
		}
	}
	return achado, n == 1
}

// pareceTelefone aceita o que normaliza e também o número sem DDD: numa
// coluna de telefone sem DDD, o conteúdo ainda é telefone (o DDD vem de outra
// coluna ou do padrão escolhido).
func pareceTelefone(v string) bool {
	_, err := account.NormalizarTelefoneBR(v, "")
	return err == nil || err.Codigo == "sem_ddd"
}

// pareceNomeDePessoa: duas palavras ou mais, só letras. "Ana Paula Souza" sim;
// "São Paulo" também — por isso a nota é baixa e o nome da coluna decide.
func pareceNomeDePessoa(v string) bool {
	palavras := strings.Fields(v)
	if len(palavras) < 2 {
		return false
	}
	for _, r := range v {
		if r >= '0' && r <= '9' || r == '@' {
			return false
		}
	}
	return true
}

// ---- casamento de valores com o catálogo (usado também na interpretação) ----

func funilPorNome(cat catalogoDaImportacao, nome string) *dbv1.Pipeline {
	alvo := normalizarRotulo(nome)
	if alvo == "" {
		return nil
	}
	for i := range cat.funis {
		if normalizarRotulo(cat.funis[i].Name) == alvo {
			return &cat.funis[i]
		}
	}
	return nil
}

// etapaPorNome acha a etapa pelo nome. Com funilID, só dentro dele. Sem, só
// devolve quando o nome é único na conta — "Novo" em dois funis é ambíguo, e
// adivinhar poria o lead no funil errado.
func etapaPorNome(cat catalogoDaImportacao, nome string, funilID string) *dbv1.PipelineStage {
	alvo := normalizarRotulo(nome)
	if alvo == "" {
		return nil
	}
	var achada *dbv1.PipelineStage
	for i := range cat.etapas {
		e := &cat.etapas[i]
		if normalizarRotulo(e.Name) != alvo {
			continue
		}
		if funilID != "" && e.PipelineID.String() != funilID {
			continue
		}
		if achada != nil {
			return nil // ambígua
		}
		achada = e
	}
	return achada
}

// etapasComNome devolve todas as etapas com o nome (para diagnosticar a ambígua).
func etapasComNome(cat catalogoDaImportacao, nome string) []dbv1.PipelineStage {
	alvo := normalizarRotulo(nome)
	var out []dbv1.PipelineStage
	for _, e := range cat.etapas {
		if normalizarRotulo(e.Name) == alvo {
			out = append(out, e)
		}
	}
	return out
}

// membroPorTexto acha a pessoa da equipe pelo e-mail, pelo nome completo ou
// pelo primeiro nome quando ele é único na equipe.
func membroPorTexto(cat catalogoDaImportacao, v string) (uuid.UUID, bool) {
	txt := strings.TrimSpace(v)
	if txt == "" {
		return uuid.Nil, false
	}
	if strings.Contains(txt, "@") {
		for _, m := range cat.membros {
			if strings.EqualFold(m.Email, txt) {
				return m.UserID, true
			}
		}
		return uuid.Nil, false
	}
	alvo := normalizarRotulo(txt)
	for _, m := range cat.membros {
		if normalizarRotulo(m.Name) == alvo {
			return m.UserID, true
		}
	}
	var achado uuid.UUID
	n := 0
	for _, m := range cat.membros {
		if primeiro, _, _ := strings.Cut(normalizarRotulo(m.Name), " "); primeiro == alvo {
			achado, n = m.UserID, n+1
		}
	}
	return achado, n == 1
}

// ---- utilitários de coluna ----

func valoresDaColuna(linhas [][]string, i, teto int) []string {
	var out []string
	for _, l := range linhas {
		if i < len(l) {
			if v := strings.TrimSpace(l[i]); v != "" {
				out = append(out, v)
				if len(out) == teto {
					break
				}
			}
		}
	}
	return out
}

func contarPreenchidas(linhas [][]string, i int) int {
	n := 0
	for _, l := range linhas {
		if i < len(l) && strings.TrimSpace(l[i]) != "" {
			n++
		}
	}
	return n
}

func amostras(valores []string, n int) []string {
	out := make([]string, 0, n)
	vistos := map[string]bool{}
	for _, v := range valores {
		if !vistos[v] {
			vistos[v] = true
			out = append(out, v)
			if len(out) == n {
				break
			}
		}
	}
	return out
}
