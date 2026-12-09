package handlers

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// Interpolação das variáveis de template ({{nome}}, {{telefone}}) — usada pelos
// passos de cadência e pela ação enviar_mensagem das automações. O contrato
// sempre prometeu as variáveis ("Aceita as mesmas variáveis dos templates de
// cadência"); a implementação nunca existiu na v2, e o lead recebia o literal
// "Oi {{nome}}!".

var (
	reVarNome     = regexp.MustCompile(`\{\{\s*nome\s*\}\}`)
	reVarTelefone = regexp.MustCompile(`\{\{\s*telefone\s*\}\}`)

	// Sobras de quando o nome não dá para usar: espaço encostado em pontuação
	// ("Oi !") e espaço duplicado no meio da frase.
	reEspacoAntesDePontuacao = regexp.MustCompile(`[ \t]+([!?,.;:])`)
	reEspacosSeguidos        = regexp.MustCompile(`[ \t]{2,}`)
)

// interpolarVariaveis troca as variáveis pelo dado real da conversa.
//
// {{nome}} vira o PRIMEIRO nome legível do lead — "Maria Das Dores" vira
// "Maria", que é como uma pessoa escreveria. Quando o contato não tem nome de
// verdade (o WhatsApp devolve o telefone, um emoji ou "."), a variável some e a
// frase é ajeitada: "Oi !" seria pior do que "Oi!".
func interpolarVariaveis(modelo, nomeLead, telefone string) string {
	nome := primeiroNomeLegivel(nomeLead)
	out := reVarNome.ReplaceAllString(modelo, nome)
	out = reVarTelefone.ReplaceAllString(out, telefone)
	if nome == "" {
		out = reEspacoAntesDePontuacao.ReplaceAllString(out, "$1")
		out = reEspacosSeguidos.ReplaceAllString(out, " ")
	}
	return strings.TrimSpace(out)
}

// primeiroNomeLegivel acha a primeira palavra do nome que contém letra e apara
// o que não é letra das pontas ("Gihh🥰" vira "Gihh"). Telefone-como-nome,
// emoji solto e "." não têm letra nenhuma — devolve vazio, e quem chama decide
// o que fazer com a frase.
func primeiroNomeLegivel(nome string) string {
	for _, campo := range strings.Fields(nome) {
		temLetra := false
		for _, r := range campo {
			if unicode.IsLetter(r) {
				temLetra = true
				break
			}
		}
		if !temLetra {
			continue
		}
		return strings.TrimFunc(campo, func(r rune) bool { return !unicode.IsLetter(r) })
	}
	return ""
}

// ---------------------------------------------------------------- prompt do agente

// As variáveis que o system prompt do agente aceita. O contrato (schema
// Agent.system_prompt), o COMMENT da migração 00006 e o seed de dev prometem
// estas cinco desde sempre — e nenhuma era interpolada: o cliente escrevia
// {{nome_lead}} e o modelo recebia as chaves literais.
//
// {{nome}} e {{telefone}} entram junto porque são as que as cadências já usam:
// quem aprendeu uma sintaxe não deveria descobrir que ela muda de tela.
var reVariavel = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

// dadosDoPrompt é o que a conversa tem a oferecer às variáveis.
type dadosDoPrompt struct {
	NomeLead        string
	Telefone        string
	Empresa         string
	Funil           string
	EtapaAtual      string
	CamposPendentes string
}

// interpolarPromptDoAgente troca as variáveis pelo dado real e devolve, junto,
// as que não reconheceu — o erro de digitação do operador ({{nome_do_lead}})
// some do prompt e vira aviso no log, em vez de chegar ao modelo como chave.
//
// O curto-circuito no topo é o que protege o cache: o system prompt é o
// prefixo compartilhado por TODAS as conversas da conta (prompt_cache_key), e
// um prompt sem variável precisa sair byte a byte idêntico. Só a conta que
// usa variável paga a reescrita — e aí é escolha dela.
func interpolarPromptDoAgente(prompt string, d dadosDoPrompt) (string, []string) {
	if !strings.Contains(prompt, "{{") {
		return prompt, nil
	}

	valores := map[string]string{
		"nome_lead":        primeiroNomeLegivel(d.NomeLead),
		"nome":             primeiroNomeLegivel(d.NomeLead),
		"telefone":         d.Telefone,
		"empresa":          d.Empresa,
		"funil":            d.Funil,
		"etapa_atual":      d.EtapaAtual,
		"campos_pendentes": d.CamposPendentes,
	}

	var desconhecidas []string
	out := reVariavel.ReplaceAllStringFunc(prompt, func(achado string) string {
		nome := strings.TrimSpace(reVariavel.FindStringSubmatch(achado)[1])
		valor, conhecida := valores[nome]
		if !conhecida {
			desconhecidas = append(desconhecidas, nome)
			return ""
		}
		return valor
	})

	// Dado que falta não pode deixar buraco na frase: "Oi !" é pior que "Oi!".
	// Mesma limpeza da interpolação das cadências.
	out = reEspacoAntesDePontuacao.ReplaceAllString(out, "$1")
	out = reEspacosSeguidos.ReplaceAllString(out, " ")
	return strings.TrimSpace(out), desconhecidas
}

// nomeDaConta é o nome da empresa, para {{empresa}}. Falha vira string vazia:
// a variável some da frase, que é melhor do que o turno inteiro parar por
// causa de um rótulo.
func (s *Servidor) nomeDaConta(ctx context.Context, contaID uuid.UUID) string {
	nome, err := s.q().BuscarNomeContaV1(ctx, contaID)
	if err != nil {
		return ""
	}
	return nome
}
