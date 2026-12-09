package kommo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Códigos de campo que o Kommo reserva para telefone e e-mail de contato. São
// fixos e iguais em toda conta, ao contrário do id, que muda por conta.
const (
	codigoTelefone = "PHONE"
	codigoEmail    = "EMAIL"
)

type leadKommo struct {
	ID         int64  `json:"id"`
	Nome       string `json:"name"`
	Valor      int64  `json:"price"`
	EtapaID    int64  `json:"status_id"`
	FunilID    int64  `json:"pipeline_id"`
	Criado     int64  `json:"created_at"`
	Atualizado int64  `json:"updated_at"`
	// Responsavel é o usuário do Kommo dono do card — para quem vai a tarefa
	// criada por automação.
	Responsavel int64 `json:"responsible_user_id"`
	Embedded    struct {
		Tags     []tagKommo    `json:"tags"`
		Contatos []contatoLink `json:"contacts"`
	} `json:"_embedded"`
	// CamposPersonalizados é o que ESTÁ gravado na ficha do lead. O valor é
	// `any` porque o Kommo devolve texto para campo de texto e NÚMERO (epoch)
	// para campo de data — ler como string perderia a data.
	CamposPersonalizados []struct {
		ID      int64  `json:"field_id"`
		Nome    string `json:"field_name"`
		Tipo    string `json:"field_type"`
		Valores []struct {
			Valor any `json:"value"`
		} `json:"values"`
	} `json:"custom_fields_values"`
}

// contatoLink é o contato embutido num lead lido com `with=contacts`. `is_main`
// marca o principal — é dele que se parte para achar os outros cards do contato.
type contatoLink struct {
	ID        int64 `json:"id"`
	Principal bool  `json:"is_main"`
}

// leadLink é o lead embutido num contato lido com `with=leads` — só o id, que é
// o que precisamos para achar o mais antigo (o menor id).
type leadLink struct {
	ID int64 `json:"id"`
}

type contatoKommo struct {
	ID         int64        `json:"id"`
	Nome       string       `json:"name"`
	Atualizado int64        `json:"updated_at"`
	Campos     []valorCampo `json:"custom_fields_values"`
	Embedded   struct {
		Tags  []tagKommo `json:"tags"`
		Leads []leadLink `json:"leads"`
	} `json:"_embedded"`
}

type valorCampo struct {
	Codigo  string `json:"field_code"`
	Valores []struct {
		Valor any `json:"value"`
	} `json:"values"`
}

// ---------------------------------------------------------------- busca

// BuscarLeads consulta os leads do CRM em tempo real.
//
// O filtro é do Kommo, não nosso: a v1 traz a página inteira e filtra no
// navegador (lacuna 17 do plano), o que faz a busca "encontrar" só o que já
// tinha vindo. Aqui o termo vai no `query` e quem decide é o CRM.
func (c *Client) BuscarLeads(ctx context.Context, termo string, pagina int) (account.Pagina[account.Lead], error) {
	vazia := account.Pagina[account.Lead]{Pagina: max(pagina, 1)}

	// account.Lead pede funil e etapa por nome; o Kommo só devolve os ids.
	indice, err := c.indiceDeNomes(ctx)
	if err != nil {
		return vazia, err
	}

	q := queryDeBusca(termo, pagina)
	q.Set("with", "contacts")

	brutos, temMais, err := listarPagina[leadKommo](ctx, c, "/leads", "leads", q)
	if err != nil {
		return vazia, fmt.Errorf("buscando leads no Kommo: %w", err)
	}

	leads := make([]account.Lead, 0, len(brutos))
	for _, l := range brutos {
		leads = append(leads, paraLead(l, indice))
	}

	return account.Pagina[account.Lead]{Itens: leads, TemMais: temMais, Pagina: vazia.Pagina}, nil
}

// LeadPorID lê um único card, com o contato principal e a data de criação.
//
// Não resolve nomes de funil/etapa (Funil e Etapa vêm vazios): serve à
// identidade do card — o ponto de partida da regra do card mais antigo —, não à
// exibição no painel. É uma leitura só, sem tocar no CRM.
func (c *Client) LeadPorID(ctx context.Context, leadExternoID int64) (account.Lead, error) {
	q := url.Values{"with": {"contacts"}}

	var bruto leadKommo
	if err := c.executar(ctx, http.MethodGet, comQuery("/leads/"+itoa(leadExternoID), q), nil, &bruto); err != nil {
		return account.Lead{}, fmt.Errorf("lendo o card %d no Kommo: %w", leadExternoID, err)
	}
	return paraLead(bruto, nil), nil
}

// CamposDoLead lê o que a ficha do lead tem HOJE, por campo. É a metade que
// faltava no diagnóstico: sem isto só dava para dizer o que a IA extrairia, não
// o que está gravado — e "o campo está errado" só se responde comparando os dois.
func (c *Client) CamposDoLead(ctx context.Context, leadExternoID int64) (map[int64][]string, error) {
	var bruto leadKommo
	if err := c.executar(ctx, http.MethodGet, "/leads/"+itoa(leadExternoID), nil, &bruto); err != nil {
		return nil, fmt.Errorf("lendo os campos do card %d no Kommo: %w", leadExternoID, err)
	}
	out := map[int64][]string{}
	for _, campo := range bruto.CamposPersonalizados {
		for _, v := range campo.Valores {
			out[campo.ID] = append(out[campo.ID], descreverValorKommo(v.Valor))
		}
	}
	return out, nil
}

// descreverValorKommo mostra o valor como ele está guardado E, quando é epoch de
// data, também a data que ele representa — é assim que se vê "o campo está com a
// data errada" sem adivinhar.
func descreverValorKommo(v any) string {
	if v == nil {
		return "" // campo vazio é vazio; "<nil>" seria lido como valor
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		seg := int64(t)
		if seg > 100000000 && seg < 4000000000 { // faixa plausível de epoch em segundos
			return fmt.Sprintf("%d (= %s UTC)", seg, time.Unix(seg, 0).UTC().Format("02/01/2006 15:04"))
		}
		return fmt.Sprintf("%v", t)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// LeadsDoContato lista os cards de um contato pelo próprio contato
// (`GET /contacts/{id}?with=leads`) e hidrata a DATA de criação de cada um com
// uma segunda leitura em lote (`GET /leads?filter[id]`).
//
// Não usa `GET /leads?filter[contacts]`: aquele filtro não é confiável no Kommo
// e, quando ignorado, faz varrer a base de leads inteira por conversa (o que
// travou a primeira varredura). O embed devolve só os ids — e era só isso que
// chegava ao domínio: com Criado zerado em todos, account.MaisAntigo caía
// SEMPRE no desempate por menor id, e "mais antigo" virava "menor id". Numa
// conta com leads importados (id novo, negócio antigo) isso escolhia o card
// errado. A hidratação devolve a data real; se ela falhar, seguimos com os ids
// (o comportamento de antes) — ids conhecidos degradam melhor que erro.
func (c *Client) LeadsDoContato(ctx context.Context, contatoExternoID int64) ([]account.Lead, error) {
	q := url.Values{"with": {"leads"}}

	var bruto contatoKommo
	if err := c.executar(ctx, http.MethodGet, comQuery("/contacts/"+itoa(contatoExternoID), q), nil, &bruto); err != nil {
		return nil, fmt.Errorf("listando os cards do contato %d no Kommo: %w", contatoExternoID, err)
	}

	ids := make([]int64, 0, len(bruto.Embedded.Leads))
	for _, l := range bruto.Embedded.Leads {
		ids = append(ids, l.ID)
	}

	criadoPorID := c.datasDosLeads(ctx, ids)
	leads := make([]account.Lead, 0, len(ids))
	for _, id := range ids {
		leads = append(leads, account.Lead{ExternoID: id, Criado: criadoPorID[id]})
	}
	return leads, nil
}

// datasDosLeads busca created_at dos cards em lote. Melhor-esforço: um lote que
// falha deixa as datas zeradas (e o desempate por id decide, como antes) — os
// ids em si já são conhecidos e não podem ser perdidos por um soluço de leitura.
func (c *Client) datasDosLeads(ctx context.Context, ids []int64) map[int64]time.Time {
	criado := make(map[int64]time.Time, len(ids))
	for inicio := 0; inicio < len(ids); inicio += limiteBusca {
		fim := min(inicio+limiteBusca, len(ids))
		q := url.Values{"limit": {strconv.Itoa(limiteBusca)}}
		for i, id := range ids[inicio:fim] {
			q.Set("filter[id]["+strconv.Itoa(i)+"]", itoa(id))
		}
		brutos, _, err := listarPagina[leadKommo](ctx, c, "/leads", "leads", q)
		if err != nil {
			continue
		}
		for _, l := range brutos {
			criado[l.ID] = instante(l.Criado)
		}
	}
	return criado
}

// paraLead traduz o lead cru do Kommo para o domínio. Com índice, resolve os
// nomes de funil e etapa; sem ele (nil), deixa-os vazios — o suficiente para a
// identidade do card.
func paraLead(l leadKommo, indice *indiceNomes) account.Lead {
	lead := account.Lead{
		ExternoID: l.ID,
		Nome:      l.Nome,
		// O Kommo guarda o valor na unidade da moeda da conta; o domínio guarda
		// em centavos para não arrastar float pelo sistema.
		Valor:                l.Valor * 100,
		Tags:                 nomesDeTags(l.Embedded.Tags),
		ResponsavelExternoID: l.Responsavel,
		Criado:               instante(l.Criado),
		Atualizado:           instante(l.Atualizado),
		ContatoID:            contatoPrincipal(l.Embedded.Contatos),
		// Os ids crus vão sempre: quem precisa saber a etapa do card resolve pelo
		// espelho local, sem depender do índice de nomes (que só a busca monta).
		FunilExternoID: l.FunilID,
		EtapaExternaID: l.EtapaID,
	}
	if indice != nil {
		lead.Funil = indice.funis[l.FunilID]
		lead.Etapa = indice.etapas[l.EtapaID]
	}
	return lead
}

// contatoPrincipal devolve o id do contato principal do card. Sem a marca
// `is_main`, cai no primeiro contato; 0 quando o card não tem contato embutido.
func contatoPrincipal(contatos []contatoLink) int64 {
	for _, ct := range contatos {
		if ct.Principal {
			return ct.ID
		}
	}
	if len(contatos) > 0 {
		return contatos[0].ID
	}
	return 0
}

func (c *Client) BuscarContatos(ctx context.Context, termo string, pagina int) (account.Pagina[account.Contato], error) {
	vazia := account.Pagina[account.Contato]{Pagina: max(pagina, 1)}

	brutos, temMais, err := listarPagina[contatoKommo](ctx, c, "/contacts", "contacts", queryDeBusca(termo, pagina))
	if err != nil {
		return vazia, fmt.Errorf("buscando contatos no Kommo: %w", err)
	}

	contatos := make([]account.Contato, 0, len(brutos))
	for _, ct := range brutos {
		contatos = append(contatos, account.Contato{
			ExternoID:  ct.ID,
			Nome:       ct.Nome,
			Telefone:   primeiroValor(ct.Campos, codigoTelefone),
			Email:      primeiroValor(ct.Campos, codigoEmail),
			Tags:       nomesDeTags(ct.Embedded.Tags),
			Atualizado: instante(ct.Atualizado),
		})
	}

	return account.Pagina[account.Contato]{Itens: contatos, TemMais: temMais, Pagina: vazia.Pagina}, nil
}

// ---------------------------------------------------------------- escritas do agente

func (c *Client) MoverCard(ctx context.Context, leadExternoID, etapaExternaID int64) error {
	corpo := map[string]any{"status_id": etapaExternaID}

	if err := c.executar(ctx, http.MethodPatch, "/leads/"+itoa(leadExternoID), corpo, nil); err != nil {
		return fmt.Errorf("movendo o card %d para a etapa %d no Kommo: %w", leadExternoID, etapaExternaID, err)
	}
	return nil
}

// AtribuirResponsavel troca o dono do card. Só `responsible_user_id` vai no
// PATCH: mandar o resto do lead junto reescreveria campos que ninguém pediu
// para mudar, e o Kommo trata o que chega como substituição.
func (c *Client) AtribuirResponsavel(ctx context.Context, leadExternoID, usuarioExternoID int64) error {
	corpo := map[string]any{"responsible_user_id": usuarioExternoID}
	if err := c.executar(ctx, http.MethodPatch, "/leads/"+itoa(leadExternoID), corpo, nil); err != nil {
		return fmt.Errorf("direcionando o card %d para o usuário %d no Kommo: %w", leadExternoID, usuarioExternoID, err)
	}
	return nil
}

// PreencherCampo grava um valor num campo do card. O valor já vem no FORMATO que
// o Kommo espera para o tipo do campo (texto para text, timestamp inteiro para
// date, o texto exato da opção para select) — quem chama formata, porque só lá
// se conhece o tipo. Mandar texto num campo de data era o 400 em massa que fazia
// a reavaliação de ficha martelar o CRM sem parar.
func (c *Client) PreencherCampo(ctx context.Context, leadExternoID, campoExternoID int64, valor any) error {
	corpo := map[string]any{
		"custom_fields_values": []map[string]any{valorDeCampoKommo(campoExternoID, valor)},
	}

	if err := c.executar(ctx, http.MethodPatch, "/leads/"+itoa(leadExternoID), corpo, nil); err != nil {
		return fmt.Errorf("preenchendo o campo %d do card %d no Kommo: %w", campoExternoID, leadExternoID, err)
	}
	return nil
}

// valorDeCampoKommo monta um item de custom_fields_values. Campo de múltipla
// escolha recebe VÁRIOS values; os demais, um só. Mandar uma lista como valor
// único gravava lixo (ou nada) num multisseleção.
func valorDeCampoKommo(campoExternoID int64, valor any) map[string]any {
	valores := []map[string]any{{"value": valor}}
	if lista, ok := valor.([]string); ok {
		valores = valores[:0]
		for _, v := range lista {
			valores = append(valores, map[string]any{"value": v})
		}
	}
	return map[string]any{"field_id": campoExternoID, "values": valores}
}

// valoresDeCamposKommo monta a lista em ordem de id: o mesmo lead gera sempre
// o mesmo corpo.
func valoresDeCamposKommo(campos map[int64]any) []map[string]any {
	ids := make([]int64, 0, len(campos))
	for id := range campos {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, valorDeCampoKommo(id, campos[id]))
	}
	return out
}

// PreencherCampoDoContato grava um campo de contato — no contato, não no card.
func (c *Client) PreencherCampoDoContato(ctx context.Context, contatoExternoID, campoExternoID int64, valor any) error {
	corpo := map[string]any{
		"custom_fields_values": []map[string]any{valorDeCampoKommo(campoExternoID, valor)},
	}
	if err := c.executar(ctx, http.MethodPatch, "/contacts/"+itoa(contatoExternoID), corpo, nil); err != nil {
		return fmt.Errorf("preenchendo o campo %d do contato %d no Kommo: %w", campoExternoID, contatoExternoID, err)
	}
	return nil
}

// AdicionarTelefoneAoContato grava o telefone no PHONE do contato.
func (c *Client) AdicionarTelefoneAoContato(ctx context.Context, contatoExternoID int64, telefone string) error {
	corpo := map[string]any{
		"custom_fields_values": []map[string]any{{
			"field_code": "PHONE",
			"values":     []map[string]any{{"value": telefone, "enum_code": "WORK"}},
		}},
	}
	if err := c.executar(ctx, http.MethodPatch, "/contacts/"+itoa(contatoExternoID), corpo, nil); err != nil {
		return fmt.Errorf("gravando o telefone no contato %d do Kommo: %w", contatoExternoID, err)
	}
	return nil
}

// CriarNota escreve uma nota comum no card.
//
// O endpoint é o de coleção (`POST /leads/{id}/notes`) e o corpo é uma LISTA,
// mesmo para uma nota só — é assim que o Kommo aceita. note_type "common" é a
// nota de texto que aparece no histórico do lead.
func (c *Client) CriarNota(ctx context.Context, leadExternoID int64, texto string) error {
	texto = strings.TrimSpace(texto)
	if texto == "" {
		return fmt.Errorf("nota vazia para o card %d", leadExternoID)
	}
	corpo := []map[string]any{{
		"note_type": "common",
		"params":    map[string]any{"text": texto},
	}}
	if err := c.executar(ctx, http.MethodPost, "/leads/"+itoa(leadExternoID)+"/notes", corpo, nil); err != nil {
		return fmt.Errorf("criando nota no card %d no Kommo: %w", leadExternoID, err)
	}
	return nil
}

// NotasDoLead lê os textos das notas do card, da mais nova para a mais velha.
//
// Serve à idempotência de CriarNota: sem olhar o que já está lá, cada pedido de
// resumo empilharia mais uma nota igual no histórico do cliente.
func (c *Client) NotasDoLead(ctx context.Context, leadExternoID int64, limite int) ([]string, error) {
	if limite <= 0 {
		limite = 50
	}
	q := url.Values{
		"limit": {itoa(int64(limite))},
		// Mais recentes primeiro: nota repetida, se houver, está no topo.
		"order[created_at]": {"desc"},
	}
	var resp struct {
		Embedded struct {
			Notas []struct {
				Params struct {
					Texto string `json:"text"`
				} `json:"params"`
			} `json:"notes"`
		} `json:"_embedded"`
	}
	if err := c.executar(ctx, http.MethodGet, comQuery("/leads/"+itoa(leadExternoID)+"/notes", q), nil, &resp); err != nil {
		return nil, fmt.Errorf("lendo as notas do card %d no Kommo: %w", leadExternoID, err)
	}
	out := make([]string, 0, len(resp.Embedded.Notas))
	for _, n := range resp.Embedded.Notas {
		out = append(out, n.Params.Texto)
	}
	return out, nil
}

// AdicionarTag acrescenta uma tag ao card sem derrubar as que já estão lá.
//
// O Kommo trata `_embedded.tags` como substituição: o que não for reenviado é
// desanexado. Mandar só a tag nova apagaria a classificação que o time montou à
// mão — daí a leitura antes da escrita.
func (c *Client) AdicionarTag(ctx context.Context, leadExternoID int64, tag string) error {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return fmt.Errorf("informe o nome da tag a adicionar ao card %d", leadExternoID)
	}

	var atual leadKommo
	if err := c.executar(ctx, http.MethodGet, "/leads/"+itoa(leadExternoID), nil, &atual); err != nil {
		return fmt.Errorf("lendo as tags atuais do card %d no Kommo: %w", leadExternoID, err)
	}

	tags := make([]map[string]any, 0, len(atual.Embedded.Tags)+1)
	for _, t := range atual.Embedded.Tags {
		// Comparação sem diferenciar maiúsculas porque o Kommo não cria duas tags
		// que só diferem na caixa: reenviar "VIP" onde já existe "vip" não daria
		// erro, só ruído.
		if strings.EqualFold(t.Nome, tag) {
			return nil
		}
		// Reenvia pelo id para não correr o risco de o Kommo criar uma tag nova
		// com o mesmo nome de uma existente.
		tags = append(tags, map[string]any{"id": t.ID})
	}
	tags = append(tags, map[string]any{"name": tag})

	corpo := map[string]any{"_embedded": map[string]any{"tags": tags}}
	if err := c.executar(ctx, http.MethodPatch, "/leads/"+itoa(leadExternoID), corpo, nil); err != nil {
		return fmt.Errorf("adicionando a tag %q ao card %d no Kommo: %w", tag, leadExternoID, err)
	}
	return nil
}

// RemoverTag tira UMA tag do card e mantém todas as outras.
//
// É a mesma costura de AdicionarTag pelo mesmo motivo: `_embedded.tags` é
// substituição, então remover é reenviar o resto. A diferença é o risco — aqui
// um engano apaga classificação que o time montou à mão, e não há desfazer.
// Por isso a lista reenviada vai por ID: nome reenviado pode virar tag NOVA se
// alguém tiver renomeado a original no meio do caminho.
func (c *Client) RemoverTag(ctx context.Context, leadExternoID int64, tag string) error {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return fmt.Errorf("informe o nome da tag a remover do card %d", leadExternoID)
	}

	var atual leadKommo
	if err := c.executar(ctx, http.MethodGet, "/leads/"+itoa(leadExternoID), nil, &atual); err != nil {
		return fmt.Errorf("lendo as tags atuais do card %d no Kommo: %w", leadExternoID, err)
	}

	restantes := make([]map[string]any, 0, len(atual.Embedded.Tags))
	achou := false
	for _, t := range atual.Embedded.Tags {
		if strings.EqualFold(t.Nome, tag) {
			achou = true
			continue
		}
		restantes = append(restantes, map[string]any{"id": t.ID})
	}
	if !achou {
		// Não estava lá: o estado desejado já vale. Sair sem escrever é o que
		// torna a ação repetível — a fila entrega ao menos uma vez.
		return nil
	}

	corpo := map[string]any{"_embedded": map[string]any{"tags": restantes}}
	if err := c.executar(ctx, http.MethodPatch, "/leads/"+itoa(leadExternoID), corpo, nil); err != nil {
		return fmt.Errorf("removendo a tag %q do card %d no Kommo: %w", tag, leadExternoID, err)
	}
	return nil
}

// ---------------------------------------------------------------- webhooks

// CriarLead abre um card com o contato embutido via /leads/complex — uma
// chamada só cria lead + contato + vínculo. O telefone entra no campo padrão
// PHONE do contato, que é onde a busca por telefone (BuscarContatos) o acha
// depois — sem isso o card nasceria invisível para a resolução.
func (c *Client) CriarLead(ctx context.Context, nome, telefone string) (int64, error) {
	return c.CriarLeadCom(ctx, account.NovoLead{Nome: nome, Telefone: telefone})
}

// CriarLeadCom é o CriarLead com funil, etapa e campos no mesmo /leads/complex:
// o card nasce onde deve, sem um PATCH por campo depois (e sem a janela em que
// ele existe na entrada do funil errado).
func (c *Client) CriarLeadCom(ctx context.Context, novo account.NovoLead) (int64, error) {
	nome, telefone := novo.Nome, novo.Telefone
	// Quem identifica o lead no card: o telefone, ou o @ de quem chegou pelo
	// Instagram. Sem nenhum dos dois o card nasceria impossível de achar.
	identificador := telefone
	if identificador == "" && novo.Instagram != "" {
		identificador = "@" + novo.Instagram
	}
	if identificador == "" {
		identificador = strings.TrimSpace(novo.Apelido)
	}
	if identificador == "" {
		return 0, fmt.Errorf("informe o telefone do lead para criar o card no Kommo")
	}
	if nome == "" {
		nome = identificador
	}

	var camposDoContato []map[string]any
	if telefone != "" {
		camposDoContato = append(camposDoContato, map[string]any{
			"field_code": "PHONE",
			"values":     []map[string]any{{"value": telefone, "enum_code": "WORK"}},
		})
	}
	if novo.Email != "" {
		camposDoContato = append(camposDoContato, map[string]any{
			"field_code": "EMAIL",
			"values":     []map[string]any{{"value": novo.Email, "enum_code": "WORK"}},
		})
	}
	camposDoContato = append(camposDoContato, valoresDeCamposKommo(novo.CamposDoContato)...)
	contato := map[string]any{"name": nome}
	if len(camposDoContato) > 0 {
		contato["custom_fields_values"] = camposDoContato
	}
	lead := map[string]any{
		"name":      nome,
		"_embedded": map[string]any{"contacts": []map[string]any{contato}},
	}
	// status_id sozinho não basta: 142/143 (ganho/perdido) repetem em todo
	// funil, então a etapa só é inequívoca com o pipeline_id junto.
	if novo.EtapaExternaID != 0 && novo.FunilExternoID != 0 {
		lead["pipeline_id"] = novo.FunilExternoID
		lead["status_id"] = novo.EtapaExternaID
	}
	if len(novo.Campos) > 0 {
		lead["custom_fields_values"] = valoresDeCamposKommo(novo.Campos)
	}
	corpo := []map[string]any{lead}

	var criados []struct {
		ID int64 `json:"id"`
	}
	if err := c.executar(ctx, http.MethodPost, "/leads/complex", corpo, &criados); err != nil {
		return 0, fmt.Errorf("criando o card de %s no Kommo: %w", identificador, err)
	}
	if len(criados) == 0 || criados[0].ID == 0 {
		return 0, fmt.Errorf("o Kommo aceitou a criação do card mas não devolveu o id")
	}
	return criados[0].ID, nil
}

func (c *Client) RegistrarWebhook(ctx context.Context, destino string, eventos []string) error {
	if destino == "" {
		return fmt.Errorf("informe a URL que deve receber os eventos do Kommo")
	}
	if len(eventos) == 0 {
		return fmt.Errorf("informe ao menos um evento do Kommo para o webhook %s (por exemplo add_lead ou status_lead)", destino)
	}

	corpo := map[string]any{"destination": destino, "settings": eventos}

	if err := c.executar(ctx, http.MethodPost, "/webhooks", corpo, nil); err != nil {
		return fmt.Errorf("registrando o webhook %s no Kommo: %w", destino, err)
	}
	return nil
}

// Webhook é uma inscrição de eventos registrada na conta do Kommo.
type Webhook struct {
	ID      int64    `json:"id"`
	Destino string   `json:"destination"`
	Eventos []string `json:"settings"`
}

// ListarWebhooks devolve todas as inscrições da conta. É o inventário do corte
// v1→v2: as inscrições ACUMULAM por destino (registrar a v2 não tira o v1), e
// só enxergando a lista dá para saber quem mais recebe os eventos.
func (c *Client) ListarWebhooks(ctx context.Context) ([]Webhook, error) {
	hooks, err := listarTudo[Webhook](ctx, c, "/webhooks", "webhooks", nil)
	if err != nil {
		return nil, fmt.Errorf("listando os webhooks da conta no Kommo: %w", err)
	}
	return hooks, nil
}

// RemoverWebhook cancela a inscrição de um destino. A chave é a URL exata —
// o Kommo não remove por id.
func (c *Client) RemoverWebhook(ctx context.Context, destino string) error {
	if destino == "" {
		return fmt.Errorf("informe a URL do webhook a remover do Kommo")
	}
	corpo := map[string]any{"destination": destino}
	if err := c.executar(ctx, http.MethodDelete, "/webhooks", corpo, nil); err != nil {
		return fmt.Errorf("removendo o webhook %s do Kommo: %w", destino, err)
	}
	return nil
}

// ---------------------------------------------------------------- auxiliares

func queryDeBusca(termo string, pagina int) url.Values {
	if pagina < 1 {
		pagina = 1
	}
	q := url.Values{
		"page":  []string{strconv.Itoa(pagina)},
		"limit": []string{strconv.Itoa(limiteBusca)},
	}
	if t := strings.TrimSpace(termo); t != "" {
		q.Set("query", t)
	}
	return q
}

func nomesDeTags(tags []tagKommo) []string {
	if len(tags) == 0 {
		return nil
	}
	nomes := make([]string, 0, len(tags))
	for _, t := range tags {
		nomes = append(nomes, t.Nome)
	}
	return nomes
}

// O Kommo manda updated_at em segundos epoch, não em milissegundos.
func instante(epoch int64) time.Time {
	if epoch == 0 {
		return time.Time{}
	}
	return time.Unix(epoch, 0).UTC()
}

// primeiroValor devolve o primeiro valor de um campo por código, já como texto.
// O Kommo tipa `value` livremente — telefone vem string, mas número vem número.
func primeiroValor(campos []valorCampo, codigo string) string {
	for _, campo := range campos {
		if !strings.EqualFold(campo.Codigo, codigo) || len(campo.Valores) == 0 {
			continue
		}
		switch v := campo.Valores[0].Valor.(type) {
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case nil:
			return ""
		default:
			return fmt.Sprint(v)
		}
	}
	return ""
}
