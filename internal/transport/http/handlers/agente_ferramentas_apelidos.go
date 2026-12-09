package handlers

// Nomes de ferramenta herdados do v1.
//
// O acervo tem contas cujo registro de ferramentas foi montado no sistema
// antigo, com outros nomes para a mesma coisa: `transferir_para_humano` é o
// `passar_para_humano`, `registrar_nota` é o `criar_nota`. A listagem preserva
// essas entradas (ferramenta guardada que o catálogo não conhece não some), e o
// painel as mostra — com a descrição que alguém escreveu com cuidado, ligadas.
//
// Só que o esquema era procurado pelo nome literal, não achava, e
// `ferramentasHabilitadas` descartava. Resultado: quatro ferramentas visíveis,
// ligadas, com descrição — e nenhuma delas jamais chegou ao modelo. É a mesma
// classe de bug que o automacao_v1compat.go documenta para condições e ações:
// dois dialetos vivos, um deles silenciosamente inerte.
//
// O apelido resolve pelo lado certo: o nome muda, o comportamento é o mesmo, e
// a descrição do operador continua sendo o que o modelo lê — ela costuma ser
// melhor do que a nossa, porque fala do negócio daquele cliente.
var apelidosDeFerramenta = map[string]string{
	"transferir_para_humano": "passar_para_humano",
	"registrar_nota":         "criar_nota",
	"adicionar_nota":         "criar_nota",
	"abrir_tarefa":           "criar_tarefa",
}

// nomeCanonicoDaFerramenta traduz o nome herdado para o que o servidor
// implementa. Nome desconhecido volta como veio — e aí segue sem esquema, que é
// o comportamento correto para uma ferramenta que realmente não existe.
func nomeCanonicoDaFerramenta(nome string) string {
	if canon, ok := apelidosDeFerramenta[nome]; ok {
		return canon
	}
	return nome
}
