package handlers

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Interpretação de uma linha da planilha: dado o mapeamento confirmado, o que
// esta linha vira — telefone, nome, etapa, responsável, campos — e os
// problemas, cada um com o que fazer. É pura: roda na prévia e de novo na
// execução, e as duas precisam concordar.

// colunaDeCampo liga uma coluna a um campo da ficha.
type colunaDeCampo struct {
	coluna int
	campo  dbv1.CustomField
}

// mapeamentoResolvido é o mapeamento do contrato já conferido contra o
// catálogo: índices de coluna (-1 = sem), campos carregados, traduções.
type mapeamentoResolvido struct {
	colTelefone, colDDD, colNome, colEtapa, colFunil, colResponsavel int
	campos                                                           []colunaDeCampo
	etapaPadrao                                                      *dbv1.PipelineStage
	dddPadrao                                                        string
	// valoresDeEtapa e valoresDeResponsavel traduzem valores que a conta não
	// reconhece. Chave normalizada; valor nil = ignorar o valor.
	valoresDeEtapa       map[string]*uuid.UUID
	valoresDeResponsavel map[string]*uuid.UUID
}

// resolverMapeamento confere o mapeamento e as opções. O erro é a frase que
// a pessoa lê: diz qual coluna ou opção corrigir.
func resolverMapeamento(m []gen.ImportColumnMapping, op gen.ImportOptions, nColunas int, cat catalogoDaImportacao) (mapeamentoResolvido, error) {
	r := mapeamentoResolvido{colTelefone: -1, colDDD: -1, colNome: -1, colEtapa: -1, colFunil: -1, colResponsavel: -1}
	colunaUsada := map[int]bool{}
	campoUsado := map[uuid.UUID]bool{}
	unico := func(atual *int, col int, rotulo string) error {
		if *atual >= 0 {
			return errors.New("só uma coluna pode ir para " + rotulo + "")
		}
		*atual = col
		return nil
	}
	for _, c := range m {
		if c.ColumnIndex < 0 || c.ColumnIndex >= nColunas {
			return r, errors.New("a coluna " + strconv.Itoa(c.ColumnIndex+1) + " não existe no arquivo")
		}
		if c.Target.Kind == "ignore" {
			continue
		}
		if colunaUsada[c.ColumnIndex] {
			return r, errors.New("a coluna " + strconv.Itoa(c.ColumnIndex+1) + " foi mapeada duas vezes")
		}
		colunaUsada[c.ColumnIndex] = true
		var err error
		switch c.Target.Kind {
		case "phone":
			err = unico(&r.colTelefone, c.ColumnIndex, "Telefone")
		case "phone_ddd":
			err = unico(&r.colDDD, c.ColumnIndex, "DDD")
		case "name":
			err = unico(&r.colNome, c.ColumnIndex, "Nome")
		case "stage":
			err = unico(&r.colEtapa, c.ColumnIndex, "Etapa")
		case "pipeline":
			err = unico(&r.colFunil, c.ColumnIndex, "Funil")
		case "assignee":
			err = unico(&r.colResponsavel, c.ColumnIndex, "Responsável")
		case "field":
			if c.Target.FieldID == nil {
				return r, errors.New("escolha o campo da ficha para a coluna " + strconv.Itoa(c.ColumnIndex+1) + "")
			}
			campo, ok := campoDoCatalogo(cat, *c.Target.FieldID)
			if !ok {
				return r, errors.New("o campo escolhido para a coluna " + strconv.Itoa(c.ColumnIndex+1) + " não existe mais na ficha do lead. Atualize a página")
			}
			if campoUsado[campo.ID] {
				return r, errors.New("o campo \"" + campo.Name + "\" recebeu duas colunas; escolha uma")
			}
			campoUsado[campo.ID] = true
			r.campos = append(r.campos, colunaDeCampo{coluna: c.ColumnIndex, campo: campo})
		default:
			return r, errors.New("destino desconhecido para a coluna " + strconv.Itoa(c.ColumnIndex+1) + "")
		}
		if err != nil {
			return r, err
		}
	}
	if r.colTelefone < 0 {
		return r, errors.New("escolha a coluna do telefone: sem telefone não há lead")
	}

	if op.DefaultStageID != nil {
		e, ok := etapaDoCatalogo(cat, *op.DefaultStageID)
		if !ok {
			return r, errors.New("a etapa padrão escolhida não existe mais. Atualize a página")
		}
		r.etapaPadrao = &e
	}
	if op.DefaultDdd != nil && *op.DefaultDdd != "" {
		if !account.DDDValido(*op.DefaultDdd) {
			return r, errors.New("o DDD padrão " + *op.DefaultDdd + " não existe")
		}
		r.dddPadrao = *op.DefaultDdd
	}
	r.valoresDeEtapa = map[string]*uuid.UUID{}
	for _, v := range op.StageValues {
		if v.ID != nil {
			if _, ok := etapaDoCatalogo(cat, *v.ID); !ok {
				return r, errors.New("a etapa escolhida para \"" + v.Value + "\" não existe mais")
			}
		}
		r.valoresDeEtapa[normalizarRotulo(v.Value)] = v.ID
	}
	r.valoresDeResponsavel = map[string]*uuid.UUID{}
	for _, v := range op.AssigneeValues {
		if v.ID != nil && !membroDoCatalogo(cat, *v.ID) {
			return r, errors.New("a pessoa escolhida para \"" + v.Value + "\" não recebe lead nesta conta")
		}
		r.valoresDeResponsavel[normalizarRotulo(v.Value)] = v.ID
	}
	return r, nil
}

// linhaInterpretada é o que a linha vira.
type linhaInterpretada struct {
	Linha       int
	Telefone    string // grafia de armazenamento; "" quando inválida
	Chave       string // account.ChaveTelefone(Telefone)
	Nome        string
	Etapa       *dbv1.PipelineStage
	FunilNome   string
	Responsavel *uuid.UUID
	// Campos: field_id → valor já normalizado para guardar.
	Campos    map[uuid.UUID]string
	Problemas []gen.ImportProblem
	Invalida  bool // sem telefone válido: não vira lead
	DaCasa    bool // número da equipe ou da própria conta: pulado
	// Para a prévia agregar.
	desconhecidos   []gen.ImportUnknownValue
	camposInvalidos map[uuid.UUID]string
}

func problema(codigo, msg string, coluna int) gen.ImportProblem {
	p := gen.ImportProblem{Code: codigo, Message: msg}
	if coluna >= 0 {
		c := coluna
		p.ColumnIndex = &c
	}
	return p
}

func celula(cel []string, i int) string {
	if i < 0 || i >= len(cel) {
		return ""
	}
	return strings.TrimSpace(cel[i])
}

// interpretarLinha lê uma linha pelo mapeamento. Só telefone ausente ou
// inválido derruba a linha; valor ruim num campo derruba SÓ aquele campo.
func interpretarLinha(cel []string, numero int, m mapeamentoResolvido, cat catalogoDaImportacao) linhaInterpretada {
	l := linhaInterpretada{Linha: numero, Campos: map[uuid.UUID]string{}}

	// Telefone, juntando a coluna de DDD quando o número veio sem.
	bruto := celula(cel, m.colTelefone)
	if ddd := soDigitosTexto(celula(cel, m.colDDD)); ddd != "" {
		if d := soDigitosTexto(bruto); len(d) == 8 || len(d) == 9 {
			bruto = ddd + d
		}
	}
	tel, errTel := account.NormalizarTelefoneBR(bruto, m.dddPadrao)
	if errTel != nil {
		l.Invalida = true
		l.Problemas = append(l.Problemas, problema(errTel.Codigo, errTel.Msg, m.colTelefone))
	} else {
		l.Telefone, l.Chave = tel.Digitos, account.ChaveTelefone(tel.Digitos)
		if tel.Fixo {
			l.Problemas = append(l.Problemas, problema("parece_fixo",
				"O número parece de telefone fixo, que costuma não ter WhatsApp. O lead é importado assim mesmo.", m.colTelefone))
		}
		if tel.VariosNumeros {
			l.Problemas = append(l.Problemas, problema("varios_numeros",
				"A célula tinha mais de um número; foi usado o primeiro.", m.colTelefone))
		}
		if cat.numerosDaCasa[l.Chave] {
			l.DaCasa = true
			l.Problemas = append(l.Problemas, problema("numero_da_equipe",
				"Este número é da equipe ou de um WhatsApp da própria conta; não vira lead.", m.colTelefone))
		}
	}

	l.Nome = celula(cel, m.colNome)

	// Etapa: pelo funil da linha quando há coluna de funil; senão pelo nome
	// único na conta; ambígua, desempata pelo funil da etapa padrão.
	if v := celula(cel, m.colEtapa); v != "" {
		funilID := ""
		if nomeFunil := celula(cel, m.colFunil); nomeFunil != "" {
			if f := funilPorNome(cat, nomeFunil); f != nil {
				funilID = f.ID.String()
			} else {
				l.desconhecidos = append(l.desconhecidos, gen.ImportUnknownValue{Kind: "pipeline", Value: nomeFunil, Count: 1})
			}
		}
		switch e := etapaPorNome(cat, v, funilID); {
		case e != nil:
			l.Etapa = e
		case funilID == "" && len(etapasComNome(cat, v)) > 1 && m.etapaPadrao != nil:
			l.Etapa = etapaPorNome(cat, v, m.etapaPadrao.PipelineID.String())
		}
		if l.Etapa == nil {
			if id, traduzido := m.valoresDeEtapa[normalizarRotulo(v)]; traduzido {
				if id != nil {
					e, _ := etapaDoCatalogo(cat, *id)
					l.Etapa = &e
				}
			} else if len(etapasComNome(cat, v)) > 1 {
				l.Problemas = append(l.Problemas, problema("etapa_ambigua",
					"A etapa \""+v+"\" existe em mais de um funil. Mapeie a coluna de funil ou escolha uma etapa padrão desse funil.", m.colEtapa))
				l.desconhecidos = append(l.desconhecidos, gen.ImportUnknownValue{Kind: "stage", Value: v, Count: 1})
			} else {
				l.Problemas = append(l.Problemas, problema("etapa_desconhecida",
					"A etapa \""+v+"\" não existe na conta. Escolha para qual etapa ela vai na revisão.", m.colEtapa))
				l.desconhecidos = append(l.desconhecidos, gen.ImportUnknownValue{Kind: "stage", Value: v, Count: 1})
			}
		}
	}
	if l.Etapa != nil {
		for _, f := range cat.funis {
			if f.ID == l.Etapa.PipelineID {
				l.FunilNome = f.Name
			}
		}
	}

	// Responsável.
	if v := celula(cel, m.colResponsavel); v != "" {
		if id, ok := membroPorTexto(cat, v); ok {
			l.Responsavel = &id
		} else if id, traduzido := m.valoresDeResponsavel[normalizarRotulo(v)]; traduzido {
			l.Responsavel = id
		} else {
			l.Problemas = append(l.Problemas, problema("responsavel_desconhecido",
				"\""+v+"\" não é ninguém da equipe que recebe lead. Escolha quem é na revisão, ou o lead fica sem responsável.", m.colResponsavel))
			l.desconhecidos = append(l.desconhecidos, gen.ImportUnknownValue{Kind: "assignee", Value: v, Count: 1})
		}
	}

	// Campos da ficha.
	for _, cc := range m.campos {
		v := celula(cel, cc.coluna)
		if v == "" {
			continue // célula vazia nunca apaga
		}
		valor, ok := valorImportado(cc.campo, v, cat.local)
		if !ok {
			if l.camposInvalidos == nil {
				l.camposInvalidos = map[uuid.UUID]string{}
			}
			l.camposInvalidos[cc.campo.ID] = v
			l.Problemas = append(l.Problemas, problema("valor_invalido",
				mensagemDeValorInvalido(cc.campo, v), cc.coluna))
			continue
		}
		l.Campos[cc.campo.ID] = valor
	}
	return l
}

// valorImportado converte a célula no valor que a ficha guarda, pelo tipo do
// campo. Sem data de início (formatarValorNoContexto barraria a data de
// nascimento de 1985 como "antes da conversa").
func valorImportado(campo dbv1.CustomField, bruto string, local *time.Location) (string, bool) {
	switch tipoCanonicoCampo(campo.FieldType) {
	case "date":
		t, _, ok := parseData(bruto, local)
		if !ok {
			return "", false
		}
		return t.Format("02/01/2006"), true
	case "datetime":
		t, comHora, ok := parseData(bruto, local)
		if !ok {
			return "", false
		}
		if !comHora {
			return t.Format("02/01/2006"), true
		}
		return t.Format("02/01/2006 15:04"), true
	case "select":
		return casarOpcao(campo.Enums, bruto)
	case "multiselect":
		opcoes := casarOpcoes(campo.Enums, bruto)
		return strings.Join(opcoes, ", "), len(opcoes) > 0
	case "number":
		return numeroBR(bruto)
	default:
		return bruto, true
	}
}

// numeroBR lê número como a planilha brasileira escreve: "R$ 1.234,56",
// "1234,5", "1,234.56" (exportação em inglês). Devolve com ponto decimal.
func numeroBR(s string) (string, bool) {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "R$")
	t = strings.ReplaceAll(t, " ", "")
	t = strings.ReplaceAll(t, " ", "")
	virgula, ponto := strings.LastIndex(t, ","), strings.LastIndex(t, ".")
	switch {
	case virgula >= 0 && ponto >= 0 && virgula > ponto: // 1.234,56
		t = strings.ReplaceAll(t, ".", "")
		t = strings.Replace(t, ",", ".", 1)
	case virgula >= 0 && ponto >= 0: // 1,234.56
		t = strings.ReplaceAll(t, ",", "")
	case virgula >= 0: // 1234,5
		t = strings.Replace(t, ",", ".", 1)
	}
	if _, err := strconv.ParseFloat(t, 64); err != nil {
		return "", false
	}
	return t, true
}

func mensagemDeValorInvalido(campo dbv1.CustomField, v string) string {
	switch tipoCanonicoCampo(campo.FieldType) {
	case "date", "datetime":
		return "\"" + v + "\" não é uma data que dê para ler em \"" + campo.Name + "\". Use dd/mm/aaaa."
	case "select", "multiselect":
		return "\"" + v + "\" não é uma opção de \"" + campo.Name + "\". O campo fica como está; crie a opção em Campos ou corrija a planilha."
	case "number":
		return "\"" + v + "\" não é um número em \"" + campo.Name + "\"."
	default:
		return "\"" + v + "\" não pôde ser gravado em \"" + campo.Name + "\"."
	}
}

func campoDoCatalogo(cat catalogoDaImportacao, id uuid.UUID) (dbv1.CustomField, bool) {
	for _, c := range cat.campos {
		if c.ID == id {
			return c, true
		}
	}
	return dbv1.CustomField{}, false
}

func etapaDoCatalogo(cat catalogoDaImportacao, id uuid.UUID) (dbv1.PipelineStage, bool) {
	for _, e := range cat.etapas {
		if e.ID == id {
			return e, true
		}
	}
	return dbv1.PipelineStage{}, false
}

func membroDoCatalogo(cat catalogoDaImportacao, id uuid.UUID) bool {
	for _, m := range cat.membros {
		if m.UserID == id {
			return true
		}
	}
	return false
}

func soDigitosTexto(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
