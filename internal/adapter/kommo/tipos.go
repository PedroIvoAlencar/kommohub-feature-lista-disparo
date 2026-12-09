package kommo

import (
	"fmt"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Este arquivo é o único lugar do sistema que sabe traduzir tipo de campo entre
// o nosso enum e o do Kommo — corrige a lacuna 13 do plano.
//
// Na v1 o tipo trafega como rótulo em português ("Data e hora") e é reconhecido
// por regex numa tela diferente daquela que o escreveu. Basta traduzir o painel
// para que o gatilho agendado pare de encontrar seus campos de data. Aqui o
// rótulo é problema da i18n; o que cruza a fronteira é o enum.

// paraKommo é a tabela canônica. A tabela inversa é derivada dela logo abaixo,
// justamente para que as duas não possam divergir numa edição futura.
var paraKommo = map[account.TipoCampo]string{
	account.CampoTexto:        "text",
	account.CampoNumero:       "numeric",
	account.CampoSelecao:      "select",
	account.CampoMultiSelecao: "multiselect",
	account.CampoData:         "date",
	account.CampoDataHora:     "date_time",
}

var doKommo = func() map[string]account.TipoCampo {
	inverso := make(map[string]account.TipoCampo, len(paraKommo))
	for dominio, kommo := range paraKommo {
		inverso[kommo] = dominio
	}
	return inverso
}()

// aproximados vale só na leitura. A conta do cliente já tem campos criados no
// Kommo em tipos que não oferecemos, e escondê-los da importação seria pior do
// que aproximar: o usuário não acharia o campo que enxerga no CRM.
//
// O caminho inverso não existe de propósito — criar um "textarea" a partir de
// CampoTexto mudaria o que o usuário vê no Kommo sem que ele tenha pedido.
var aproximados = map[string]account.TipoCampo{
	"textarea":    account.CampoTexto,
	"url":         account.CampoTexto,
	"radiobutton": account.CampoSelecao,
	"price":       account.CampoNumero,
	"monetary":    account.CampoNumero,
	"birthday":    account.CampoData,
}

// tipoParaKommo traduz o nosso enum para o `type` do Kommo.
func tipoParaKommo(t account.TipoCampo) (string, error) {
	kommo, ok := paraKommo[t]
	if !ok {
		return "", fmt.Errorf("o tipo de campo %q não existe no Kommo; use texto, número, seleção, multisseleção, data ou data e hora", t)
	}
	return kommo, nil
}

// tipoDoKommo traduz o `type` do Kommo para o nosso enum. O segundo retorno é
// falso quando o Kommo mandou um tipo que não sabemos representar de jeito nenhum
// (arquivo, endereço inteligente, lista encadeada) — quem chama decide se ignora
// o campo ou reclama.
func tipoDoKommo(kommo string) (account.TipoCampo, bool) {
	if t, ok := doKommo[kommo]; ok {
		return t, true
	}
	t, ok := aproximados[kommo]
	return t, ok
}

// caminhoEntidade devolve o segmento de URL do Kommo para cada entidade.
func caminhoEntidade(e account.Entidade) (string, error) {
	switch e {
	case account.EntidadeLead:
		return "leads", nil
	case account.EntidadeContato:
		return "contacts", nil
	case account.EntidadeEmpresa:
		return "companies", nil
	default:
		return "", fmt.Errorf("a entidade %q não existe no Kommo; use lead, contact ou company", e)
	}
}

// entidadesConhecidas fixa a ordem de busca quando a porta nos dá só o id de um
// campo, sem dizer de que entidade ele é. Leads primeiro porque é onde mora a
// esmagadora maioria dos campos de uma conta.
var entidadesConhecidas = []account.Entidade{
	account.EntidadeLead,
	account.EntidadeContato,
	account.EntidadeEmpresa,
}
