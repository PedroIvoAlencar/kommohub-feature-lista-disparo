package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A ferramenta buscar_produtos liga o agente ao catálogo de produtos EXTERNO
// da conta — um servidor MCP que o cliente da agência pluga nas Configurações.
// O catálogo interno do painel (enviar_produto) continua existindo para mídia;
// este aqui responde o que muda a cada hora: preço, estoque, disponibilidade.

// catalogoRemotoDaConta monta a conexão MCP da conta, ou nil quando a conta
// não conectou catálogo (ou o processo não tem a fábrica).
func (s *Servidor) catalogoRemotoDaConta(ctx context.Context, contaID uuid.UUID) agent.CatalogoRemoto {
	catalogo, _ := s.conexaoDoCatalogo(ctx, contaID)
	return catalogo
}

// forcarBuscaDeProdutos decide se o turno começa com uma consulta FORÇADA ao
// catálogo: exige a flag da conta ligada E a ferramenta de fato oferecida
// (catálogo conectado) — forçar uma ferramenta que não está na lista é 400 na
// OpenAI. Devolve o nome a forçar, ou vazio.
func forcarBuscaDeProdutos(fs []agent.Ferramenta, obrigatoria bool) string {
	if !obrigatoria {
		return ""
	}
	for _, f := range fs {
		if f.Nome == "buscar_produtos" {
			return f.Nome
		}
	}
	return ""
}

// ajustarCatalogo põe nas ferramentas do catálogo o que o SERVIDOR declara.
//
// Sem catálogo conectado, as duas saem. Com catálogo, buscar_produtos leva os
// parâmetros que o servidor anuncia — categoria, tamanho, faixa de preço, com
// a lista de valores de cada um — no lugar do {consulta} genérico: era por não
// saber que CAMA_BOX existia que o modelo mandava "box baú casal" em texto
// livre e recebia colchão de volta. detalhes_do_produto só fica quando o
// servidor tem consulta de detalhe. Servidor fora do ar (desc nil) mantém a
// busca como sempre foi e tira o detalhe, que não daria para anunciar.
func ajustarCatalogo(fs []agent.Ferramenta, temCatalogo bool, desc *agent.DescricaoDoCatalogo) []agent.Ferramenta {
	out := fs[:0]
	for _, f := range fs {
		switch f.Nome {
		case "buscar_produtos":
			if !temCatalogo {
				continue
			}
			if desc != nil && len(desc.Busca.Esquema) > 0 {
				f.Schema = desc.Busca.Esquema
			}
		case "detalhes_do_produto":
			if !temCatalogo || desc == nil || desc.Detalhe == nil || len(desc.Detalhe.Esquema) == 0 {
				continue
			}
			f.Schema = desc.Detalhe.Esquema
		}
		out = append(out, f)
	}
	return out
}

// catalogoTemDetalhe diz se o catálogo da conta oferece consulta de detalhe —
// para o painel explicar por que detalhes_do_produto não está sendo oferecida.
func (s *Servidor) catalogoTemDetalhe(ctx context.Context, contaID uuid.UUID) bool {
	d := s.descricaoDoCatalogo(ctx, contaID)
	return d != nil && d.Detalhe != nil
}

func temFerramenta(fs []agent.Ferramenta, nome string) bool {
	for _, f := range fs {
		if f.Nome == nome {
			return true
		}
	}
	return false
}

// cacheDeDescricoes guarda a descrição do catálogo de cada conta por um tempo.
// Descrever custa duas idas ao servidor (initialize e tools/list) e roda na
// montagem de TODO turno — com o lead esperando. O esquema de um catálogo muda
// quando alguém publica versão nova do servidor, não a cada mensagem.
type cacheDeDescricoes struct {
	mu    sync.Mutex
	itens map[uuid.UUID]descricaoGuardada
}

type descricaoGuardada struct {
	conexao string // hash de URL e token: trocar o servidor nas Configurações invalida sozinho
	desc    *agent.DescricaoDoCatalogo
	valeAte time.Time
}

const (
	validadeDaDescricao = 10 * time.Minute
	// Falha guardada por pouco: servidor fora do ar não pode custar a espera
	// do Descrever em todo turno, mas também não pode ficar escondido por
	// dez minutos depois de voltar.
	validadeDaFalha   = time.Minute
	prazoDoDescrever  = 8 * time.Second
	prazoDaConsultaMC = 20 * time.Second
)

// descricaoDoCatalogo devolve o que o catálogo da conta declara, ou nil
// quando não há catálogo ou o servidor não respondeu.
func (s *Servidor) descricaoDoCatalogo(ctx context.Context, contaID uuid.UUID) *agent.DescricaoDoCatalogo {
	catalogo, conexao := s.conexaoDoCatalogo(ctx, contaID)
	if catalogo == nil {
		return nil
	}
	s.catalogos.mu.Lock()
	if g, ok := s.catalogos.itens[contaID]; ok && g.conexao == conexao && time.Now().Before(g.valeAte) {
		s.catalogos.mu.Unlock()
		return g.desc
	}
	s.catalogos.mu.Unlock()

	ctx, cancelar := context.WithTimeout(ctx, prazoDoDescrever)
	defer cancelar()
	g := descricaoGuardada{conexao: conexao, valeAte: time.Now().Add(validadeDaFalha)}
	if d, err := catalogo.Descrever(ctx); err != nil {
		s.log.WarnContext(ctx, "catálogo MCP não se descreveu; a busca segue só com texto livre", "conta", contaID, "err", err)
	} else {
		g.desc, g.valeAte = &d, time.Now().Add(validadeDaDescricao)
	}
	s.catalogos.mu.Lock()
	if s.catalogos.itens == nil {
		s.catalogos.itens = map[uuid.UUID]descricaoGuardada{}
	}
	s.catalogos.itens[contaID] = g
	s.catalogos.mu.Unlock()
	return g.desc
}

// conexaoDoCatalogo é catalogoRemotoDaConta com a identidade da conexão, para
// o cache saber quando o servidor gravado mudou.
//
// O catálogo próprio da conta (o MCP das Configurações) vence: é o que o
// cliente montou à mão. Sem ele, valem os anúncios de uma integração com
// "usar como catálogo" ligado — o serviço dela fala MCP também, e o agente
// não sabe a diferença.
func (s *Servidor) conexaoDoCatalogo(ctx context.Context, contaID uuid.UUID) (agent.CatalogoRemoto, string) {
	if s.novoMCP == nil {
		return nil, ""
	}
	if s.credenciais != nil {
		if dados, err := s.credenciais.MCPProdutos(ctx, contaID); err == nil && dados.URL != "" {
			return s.novoMCP(dados.URL, dados.Token), identidadeDoCatalogo(dados.URL, dados.Token)
		}
	}
	u, ok := s.catalogoDaIntegracao(ctx, contaID)
	if !ok {
		return nil, ""
	}
	return s.novoMCP(u.URL, u.Token), identidadeDoCatalogo(u.URL, u.Token)
}

func identidadeDoCatalogo(url, token string) string {
	h := sha256.Sum256([]byte(url + "\x00" + token))
	return hex.EncodeToString(h[:8])
}

// cacheDeEnderecos guarda o endereço do catálogo de integração de cada conta.
// Pedir custa uma ida ao serviço, e conexaoDoCatalogo roda várias vezes por
// turno; o endereço só muda quando o interruptor muda — e aí a chave muda.
type cacheDeEnderecos struct {
	mu    sync.Mutex
	itens map[uuid.UUID]enderecoGuardado
}

type enderecoGuardado struct {
	chave   string // a integração e as contas com o interruptor ligado
	url     protocolo.URLDoCatalogo
	ok      bool
	valeAte time.Time
}

const (
	validadeDoEndereco = 5 * time.Minute
	prazoDoEndereco    = 3 * time.Second
)

// catalogoDaIntegracao devolve o endereço MCP dos anúncios das contas
// conectadas com "usar como catálogo" ligado, ou falso quando não há.
//
// Pedir o endereço também é o que diz ao serviço que o catálogo está em uso
// — é o que o mantém atualizado. Por isso a validade é curta.
func (s *Servidor) catalogoDaIntegracao(ctx context.Context, contaID uuid.UUID) (protocolo.URLDoCatalogo, bool) {
	contas, err := s.q().ContasDoCatalogoV1(ctx, contaID)
	if err != nil || len(contas) == 0 {
		return protocolo.URLDoCatalogo{}, false
	}
	slug := contas[0].Integracao
	externas := make([]string, 0, len(contas))
	for _, c := range contas {
		externas = append(externas, c.ExternoID)
	}
	chave := slug + ":" + strings.Join(externas, ",")
	s.enderecos.mu.Lock()
	if g, ok := s.enderecos.itens[contaID]; ok && g.chave == chave && time.Now().Before(g.valeAte) {
		s.enderecos.mu.Unlock()
		return g.url, g.ok
	}
	s.enderecos.mu.Unlock()

	g := enderecoGuardado{chave: chave, valeAte: time.Now().Add(validadeDaFalha)}
	if srv, err := s.integracoes.Servico(slug); err == nil {
		ctx, cancelar := context.WithTimeout(ctx, prazoDoEndereco)
		defer cancelar()
		if u, err := srv.Catalogo(ctx, contaID, externas); err != nil {
			s.log.WarnContext(ctx, "catálogo da integração indisponível; a IA segue sem consultar anúncios",
				"conta", contaID, "integracao", slug, "err", err)
		} else {
			g.url, g.ok, g.valeAte = u, true, time.Now().Add(validadeDoEndereco)
		}
	}
	s.enderecos.mu.Lock()
	if s.enderecos.itens == nil {
		s.enderecos.itens = map[uuid.UUID]enderecoGuardado{}
	}
	s.enderecos.itens[contaID] = g
	s.enderecos.mu.Unlock()
	return g.url, g.ok
}

func (s *Servidor) ferramentaBuscarProdutos(ctx context.Context, contaID uuid.UUID, args json.RawMessage) string {
	if !temArgumento(args) {
		return "diga o que buscar: tipo de produto, características, cidade ou faixa de preço"
	}
	return s.consultarCatalogo(ctx, contaID, "busca", args, agent.CatalogoRemoto.Buscar)
}

func (s *Servidor) ferramentaDetalharProduto(ctx context.Context, contaID uuid.UUID, args json.RawMessage) string {
	if !temArgumento(args) {
		return "diga qual item detalhar: o código ou identificador que veio na busca"
	}
	return s.consultarCatalogo(ctx, contaID, "detalhe", args, agent.CatalogoRemoto.Detalhar)
}

// consultarCatalogo é o caminho comum da busca e do detalhe: prazo próprio,
// filtro recusado no log, e a nota que diz ao modelo como ler o resultado.
func (s *Servidor) consultarCatalogo(ctx context.Context, contaID uuid.UUID, tipo string, args json.RawMessage,
	chamar func(agent.CatalogoRemoto, context.Context, json.RawMessage) (string, []string, error),
) string {
	catalogo := s.catalogoRemotoDaConta(ctx, contaID)
	if catalogo == nil {
		return "esta conta não tem catálogo de produtos conectado — o operador conecta em Configurações › Catálogo de produtos (MCP), ou liga os anúncios como catálogo em Integrações"
	}

	// Prazo próprio, menor que o do turno: um catálogo lento não pode consumir
	// o tempo que o lead está esperando resposta.
	ctx, cancelar := context.WithTimeout(ctx, prazoDaConsultaMC)
	defer cancelar()

	resultado, descartados, err := chamar(catalogo, ctx, args)
	if len(descartados) > 0 {
		// O modelo pediu um filtro que o servidor não aceita — um valor fora da
		// lista, um nome que não existe. A busca seguiu sem ele; esta linha é
		// o que mostra se o esquema do servidor e o modelo estão se entendendo.
		s.log.InfoContext(ctx, "filtro recusado pelo esquema do catálogo", "conta", contaID, "consulta", tipo, "descartados", descartados)
	}
	if err != nil {
		s.log.WarnContext(ctx, "busca no catálogo MCP falhou", "conta", contaID, "consulta", tipo, "err", err)
		return "não consegui consultar o catálogo agora (" + err.Error() + ") — responda com o que souber e ofereça confirmar depois"
	}
	return resultado + instrucaoDeLeitura + instrucaoDeLink(resultado)
}

// temArgumento diz se o modelo mandou alguma coisa para buscar: um objeto com
// ao menos um valor que não seja texto em branco.
func temArgumento(args json.RawMessage) bool {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return false
	}
	for _, v := range m {
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		if v != nil {
			return true
		}
	}
	return false
}

// instrucaoDeLeitura diz ao modelo como ler os ITENS do resultado. Cada item
// traz os próprios atributos, e o modelo os misturava: o box baú descrito no
// prompt da conta saía com o link de um colchão da busca; o preço do solteiro
// ia para quem pediu casal. E o endereço mente — slug antigo de produto
// renomeado ("…-king-size-…" num colchão de solteiro) é coisa real de catálogo.
const instrucaoDeLeitura = "\n\n[instrução do sistema: cada item acima traz os próprios atributos (categoria, tamanho, preço…). " +
	"Afirme sobre um item só o que está nos campos dele — o endereço é só o link e não descreve o produto. " +
	"Se o cliente pediu um tipo ou tamanho e nenhum item é desse tipo ou tamanho, não apresente outro como se fosse o pedido.]"

// instrucaoDeLink diz ao modelo o que fazer com o link que acabou de receber —
// e o que fazer quando NÃO recebeu nenhum.
//
// Com link: o catálogo devolve a página de cada item (`url`), e o modelo
// tratava isso como algo a OFERECER: "posso te mandar o link?". Quem pediu
// informação já disse que quer — perguntar é um turno a mais para o lead
// responder "pode", e uma resposta que não entrega nada.
//
// Sem link: o silêncio era pior. Um catálogo que só devolve `slug` deixava o
// modelo sem URL nenhuma — e, pressionado por um "manda o link", ele INVENTAVA
// um domínio plausível. Aconteceu com um lead de verdade: recebeu um link 404
// de um domínio que nem era o da loja. A proibição precisa viajar junto do
// resultado, no instante da decisão, em vez de depender do prompt de cada
// conta.
//
// Com link, a ordem valia para TODO item apresentado — e com a consulta
// obrigatória o catálogo volta em todo turno, então "ele é de molas?" trazia
// o mesmo item e a mesma ordem de escrever o link, que ia de novo: 38% a 41%
// dos links enviados eram repetição. A nota agora vale só para o link que o
// lead ainda não recebeu; quais ele já recebeu é fato da conversa, e quem diz
// é o contexto do lead (blocoDeContexto), não este resultado.
//
// "Tem link" é o que agent.ExtrairLinks acha no texto, não um campo com certo
// nome: cada servidor de catálogo chama a página de um jeito, e um campo
// "url" vazio ou com caminho relativo não é endereço que o lead abra.
func instrucaoDeLink(resultado string) string {
	if len(agent.ExtrairLinks(resultado)) == 0 {
		return "\n\n[instrução do sistema: os itens acima NÃO trazem link de página. " +
			"NÃO escreva nenhum link ou endereço de site na resposta — link inventado chega quebrado ao cliente. " +
			"Se pedirem o link, diga que vai confirmar o endereço certo com a equipe.]"
	}
	return "\n\n[instrução do sistema: os itens acima trazem o link da página de cada um. " +
		"Ao apresentar um item cujo link o lead ainda NÃO recebeu nesta conversa, escreva o link na resposta, " +
		"junto com as informações — NUNCA pergunte se pode enviar nem prometa enviar depois. " +
		"Link que o lead já recebeu não se repete (a lista, quando houver, vem no fim do contexto): " +
		"sobre esse item, responda o que ele perguntou sem o endereço.]"
}
