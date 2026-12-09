package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/banca"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// A banca de modelos: momentos reais do atendimento, reencenados para cada
// modelo candidato, julgados sem que o juiz saiba quem escreveu o quê.
//
// Mora aqui, e não em internal/banca, por um motivo só: a cena precisa ser a
// que o turno de produção monta — montarRequisicaoDoTurno, as mesmas
// ferramentas com as mesmas descrições, o mesmo contexto do lead. Uma cena
// montada à parte compararia modelos num sistema que não é o nosso.
//
// TRÊS defesas independentes garantem que reencenar não toca em ninguém:
//
//  1. Só buscar_produtos roda de verdade (executorDaBanca). Toda outra
//     ferramenta é simulada — e "Escreve=false" do catálogo NÃO serve de
//     critério: enviar_produto manda mídia pelo WhatsApp, passar_para_humano
//     assume a conversa, encerrar_conversa e agendar_followup gravam.
//  2. Quem chama (a varredura) entrega um pool SOMENTE LEITURA.
//  3. O Servidor da banca é montado sem WhatsApp, sem Kommo, sem mídia e sem
//     voz — mesmo que uma ferramenta escapasse, não haveria por onde sair.
//
// E as chaves são as da PLATAFORMA, passadas em BancaConfig: a banca nunca
// gasta a chave de um cliente.

// BancaConfig é a banca inteira: onde, quem, quanto.
type BancaConfig struct {
	Contas           []uuid.UUID
	Dias             int
	MomentosPorConta int
	PorConversa      int
	Semente          int64
	Candidatos       []banca.Candidato
	Juizes           []banca.Candidato
	// Trilha B: modelos de extração e quantas conversas com gabarito por conta.
	Fichas         []banca.Candidato
	FichasPorConta int
	ChaveOpenAI    string
	ChaveDeepSeek  string
	OrcamentoUSD   float64
	Paralelo       int
}

// RodarBanca roda a banca e escreve os eventos em saida.
func (s *Servidor) RodarBanca(ctx context.Context, cfg BancaConfig, saida io.Writer) error {
	if len(cfg.Contas) == 0 {
		return errors.New("diga as contas da banca: ela manda conversas (mascaradas) aos provedores, e isso não pode ser o padrão para todas")
	}
	if len(cfg.Candidatos) == 0 {
		return errors.New("nenhum candidato")
	}
	if cfg.Paralelo <= 0 {
		cfg.Paralelo = 4
	}
	if cfg.PorConversa <= 0 {
		cfg.PorConversa = 2
	}
	esc := banca.NovoEscritor(saida)
	orc := &orcamentoDaBanca{teto: cfg.OrcamentoUSD}
	esc.Gravar(banca.EventoInicio{
		Tipo: "banca_inicio", Quando: time.Now().UTC(),
		Candidatos: nomesDe(cfg.Candidatos), Juizes: nomesDe(cfg.Juizes), Fichas: nomesDe(cfg.Fichas),
		Contas: len(cfg.Contas), Dias: cfg.Dias, Semente: cfg.Semente, Orcamento: cfg.OrcamentoUSD,
		PrecosDe: banca.PrecosDe, RegraDecide: banca.RegraDeDecisao,
	})

	fim := banca.EventoFim{Tipo: "banca_fim"}
	for _, conta := range cfg.Contas {
		if err := ctx.Err(); err != nil {
			fim.MotivoFim = "interrompida: " + err.Error()
			break
		}
		feitos, pulados, err := s.bancaDaConta(ctx, conta, cfg, esc, orc)
		fim.Momentos += feitos
		fim.Pulados += pulados
		if err != nil {
			s.log.WarnContext(ctx, "banca: conta pulada", "conta", conta, "err", err)
		}
	}
	if orc.esgotado() && fim.MotivoFim == "" {
		// Sem teto silencioso: o relatório diz quanto ficou de fora e por quê.
		fim.MotivoFim = fmt.Sprintf("teto de US$ %.2f atingido; %d momento(s) ficaram de fora", cfg.OrcamentoUSD, fim.Pulados)
	}
	fim.Quando = time.Now().UTC()
	fim.GastoUSD = orc.gastoAte()
	esc.Gravar(fim)
	return nil
}

func (s *Servidor) bancaDaConta(ctx context.Context, conta uuid.UUID, cfg BancaConfig, esc *banca.Escritor, orc *orcamentoDaBanca) (feitos, pulados int, err error) {
	agente, err := s.q().BuscarAgenteV1(ctx, conta)
	if err != nil {
		return 0, 0, fmt.Errorf("conta sem agente: %w", err)
	}
	temKommo := false
	if s.credenciais != nil {
		_, errKommo := s.credenciais.Kommo(ctx, conta)
		temKommo = errKommo == nil
	}
	ofertas := s.ofertasDaConta(ctx, conta)
	limitador := &limitadorDoCatalogo{intervalo: time.Second}
	nomeConta := s.nomeDaConta(ctx, conta)

	momentos, err := s.escolherMomentos(ctx, conta, cfg)
	if err != nil {
		return 0, 0, err
	}
	for i, m := range momentos {
		if orc.esgotado() {
			pulados += len(momentos) - i
			break
		}
		cena, err := s.cenaDoMomento(ctx, conta, agente, m, temKommo)
		if err != nil {
			s.log.WarnContext(ctx, "banca: momento pulado", "conta", conta, "momento", m.id, "err", err)
			pulados++
			continue
		}
		cena.Evento.NomeConta = nomeConta
		esc.Gravar(cena.Evento)

		resultados := s.rodarCandidatos(ctx, cena, agente, cfg, ofertas, limitador, orc)
		for _, r := range resultados {
			esc.Gravar(r)
		}
		for _, j := range s.julgarMomento(ctx, cena, resultados, cfg, int64(i), orc) {
			esc.Gravar(j)
		}
		feitos++
	}
	if len(cfg.Fichas) > 0 && cfg.FichasPorConta > 0 {
		s.trilhaDaFicha(ctx, conta, cfg, esc, orc)
	}
	return feitos, pulados, nil
}

// ---------------------------------------------------------------- momentos

type momentoDaBanca struct {
	id           string
	conversa     uuid.UUID
	respondidaEm time.Time
	resposta     string
	categoria    string
}

var reFalaDeCatalogo = regexp.MustCompile(`(?i)\b(tem|temos|modelo|tamanho|queen|king|casal|solteiro|produto|estoque|pre[cç]o|valor|quanto|link|site|foto|dispon[ií]vel)\b|R\$`)

// escolherMomentos sorteia, com semente, até MomentosPorConta momentos da
// conta — metade, quando há, de perguntas sobre produto: é onde a invenção
// mora, e uma amostra ao acaso de "oi, tudo bem?" não mediria nada.
func (s *Servidor) escolherMomentos(ctx context.Context, conta uuid.UUID, cfg BancaConfig) ([]momentoDaBanca, error) {
	dias := cfg.Dias
	if dias <= 0 {
		dias = 30
	}
	linhas, err := s.q().ListarMomentosDaBancaV1(ctx, dbv1.ListarMomentosDaBancaV1Params{
		AccountID: conta,
		Desde:     pgtype.Timestamptz{Time: time.Now().AddDate(0, 0, -dias), Valid: true},
		Lim:       2000,
	})
	if err != nil {
		return nil, fmt.Errorf("lendo os momentos: %w", err)
	}
	porCategoria := map[string][]momentoDaBanca{}
	for _, l := range linhas {
		fala := l.FalaDoLead
		if strings.TrimSpace(fala) == "" {
			fala = l.TranscricaoDoLead
		}
		cat := "geral"
		switch {
		case l.TipoDoLead == "audio":
			cat = "audio"
		case reFalaDeCatalogo.MatchString(fala):
			cat = "catalogo"
		}
		porCategoria[cat] = append(porCategoria[cat], momentoDaBanca{
			id: l.RespostaID.String()[:8], conversa: l.ConversationID,
			respondidaEm: l.RespondidaEm.Time, resposta: l.Resposta, categoria: cat,
		})
	}
	// Ordem fixa das categorias: percorrer o map sortearia em ordem diferente a
	// cada execução, e a mesma semente precisa dar a mesma amostra.
	sorteio := rand.New(rand.NewSource(cfg.Semente + int64(conta.ID()))) //nolint:gosec // amostragem reproduzível, não segurança
	for _, cat := range []string{"catalogo", "audio", "geral"} {
		ms := porCategoria[cat]
		sorteio.Shuffle(len(ms), func(i, j int) { ms[i], ms[j] = ms[j], ms[i] })
	}

	teto := cfg.MomentosPorConta
	if teto <= 0 {
		teto = 20
	}
	porConversa := map[uuid.UUID]int{}
	ja := map[string]bool{}
	var escolhidos []momentoDaBanca
	pegar := func(cat string, quantos int) {
		for _, m := range porCategoria[cat] {
			if quantos == 0 || len(escolhidos) >= teto {
				return
			}
			if ja[m.id] || porConversa[m.conversa] >= cfg.PorConversa {
				continue
			}
			ja[m.id] = true
			porConversa[m.conversa]++
			escolhidos = append(escolhidos, m)
			quantos--
		}
	}
	pegar("catalogo", teto/2)
	pegar("audio", teto/5+1)
	pegar("geral", teto)
	pegar("catalogo", teto) // completa com o que sobrar
	return escolhidos, nil
}

// ---------------------------------------------------------------- cena

// cenaDaBanca é um momento pronto para os candidatos: o pedido de produção,
// mascarado, e o que as checagens e o juiz precisam.
type cenaDaBanca struct {
	conversa          uuid.UUID
	Evento            banca.EventoMomento
	Req               agent.Requisicao
	MaxVoltas         int
	Fontes            string
	CatalogoOferecido bool
	ParaJuiz          banca.CenaParaJuiz
	// LinksEnviados é o que o lead já tinha recebido no instante do momento,
	// cru e mascarado: a máscara troca dígitos e o nome do lead até dentro de
	// um endereço, e o candidato viu o histórico mascarado mas o catálogo cru
	// — o repetido pode vir de qualquer uma das duas grafias.
	LinksEnviados []string
}

// pedidoDoMomento é o pedido que o turno de produção teria montado naquele
// instante — sem máscara. Separado para o teste comparar com o turno de
// verdade: se a banca e produção divergirem, a banca mede outro sistema.
func (s *Servidor) pedidoDoMomento(ctx context.Context, conta uuid.UUID, agente dbv1.AiAgent, conv dbv1.Conversation,
	temKommo bool, instante time.Time,
) (agent.Requisicao, int) {
	historico := s.historicoAte(ctx, conta, conv.ID, &instante)
	return s.montarRequisicaoDoTurno(ctx, conta, agente, conv, temKommo,
		momentoDoTurno{Agora: instante, Ate: instante}, historico)
}

func (s *Servidor) cenaDoMomento(ctx context.Context, conta uuid.UUID, agente dbv1.AiAgent, m momentoDaBanca, temKommo bool) (*cenaDaBanca, error) {
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: m.conversa, AccountID: conta})
	if err != nil {
		return nil, fmt.Errorf("conversa %s: %w", m.conversa, err)
	}
	req, maxVoltas := s.pedidoDoMomento(ctx, conta, agente, conv, temKommo, m.respondidaEm)
	if len(req.Historico) == 0 {
		return nil, errors.New("momento sem histórico antes da resposta")
	}

	// A máscara conhece o lead e quem responde por ele antes de tocar em
	// qualquer texto — é o que deixa o pseudônimo igual em toda a cena.
	masc := banca.NovaMascara()
	masc.Conhecer(conv.Name)
	masc.ConhecerTelefone(conv.Phone)
	if conv.AssigneeUserID.Valid {
		if u, err := s.q().BuscarUsuarioPorIDV1(ctx, conv.AssigneeUserID.Bytes); err == nil {
			masc.Conhecer(u.Name)
		}
	}
	req.Sistema = masc.SoConhecidos(req.Sistema)
	req.ContextoFinal = masc.Texto(req.ContextoFinal)
	historico := make([]agent.Fala, len(req.Historico))
	for i, f := range req.Historico {
		f.Texto = masc.Texto(f.Texto)
		historico[i] = f
	}
	req.Historico = historico

	cena := &cenaDaBanca{conversa: conv.ID, Req: req, MaxVoltas: maxVoltas}
	var fontes strings.Builder
	fontes.WriteString(req.Sistema + "\n" + req.ContextoFinal + "\n")
	var falas []banca.FalaDaCena
	for _, f := range req.Historico {
		fontes.WriteString(f.Texto + "\n")
		quem := "LEAD"
		if f.Papel == agent.PapelAgente {
			quem = "EMPRESA"
		}
		falas = append(falas, banca.FalaDaCena{Quem: quem, Texto: f.Texto})
	}
	var oferecidas []string
	for _, f := range req.Ferramentas {
		fontes.WriteString(f.Descricao + "\n")
		oferecidas = append(oferecidas, f.Nome)
		if f.Nome == "buscar_produtos" {
			cena.CatalogoOferecido = true
		}
	}
	cena.Fontes = fontes.String()
	for _, l := range s.linksJaEnviados(ctx, conta, conv.ID, m.respondidaEm) {
		cena.LinksEnviados = append(cena.LinksEnviados, l, masc.Texto(l))
	}

	ultimas := falas
	if len(ultimas) > 12 {
		ultimas = ultimas[len(ultimas)-12:]
	}
	cena.ParaJuiz = banca.CenaParaJuiz{Sistema: req.Sistema, ContextoFinal: req.ContextoFinal, Historico: ultimas}
	cena.Evento = banca.EventoMomento{
		Tipo: "banca_momento", Momento: m.id, Conta: conta.String(), ModeloAtual: agente.Model,
		Categoria: m.categoria, RespondidaEm: m.respondidaEm,
		Sistema: banca.Encurtar(req.Sistema), ContextoFinal: banca.Encurtar(req.ContextoFinal),
		Historico: ultimas, RespostaGravada: banca.Encurtar(masc.Texto(m.resposta)),
		FerramentasOferecidas: oferecidas, CatalogoOferecido: cena.CatalogoOferecido,
	}
	return cena, nil
}

// ---------------------------------------------------------------- executor

// ofertasDaConta é o que a conta oferece ao modelo: é contra isto que a
// banca confere se a ferramenta foi chamada com um id que existe.
type ofertasDaConta struct {
	etapas    map[string]string // id → nome
	campos    map[string]string
	produtos  map[string]string
	cadencias []string
}

func (s *Servidor) ofertasDaConta(ctx context.Context, conta uuid.UUID) ofertasDaConta {
	o := ofertasDaConta{etapas: map[string]string{}, campos: map[string]string{}, produtos: map[string]string{}}
	for _, e := range s.etapasLiberadasDaConta(ctx, conta) {
		o.etapas[e.ID.String()] = e.Nome
	}
	if campos, err := s.q().ListarCamposAiFillV1(ctx, conta); err == nil {
		for _, c := range campos {
			o.campos[c.ID.String()] = c.Name
		}
	}
	if produtos, err := s.q().ListarProdutosAtivosV1(ctx, conta); err == nil {
		for _, p := range produtos {
			o.produtos[p.ID.String()] = p.Name
		}
	}
	if cads, err := s.q().ListarCadenciasV1(ctx, conta); err == nil {
		for _, c := range cads {
			if c.Active {
				o.cadencias = append(o.cadencias, c.Name)
			}
		}
	}
	return o
}

// limitadorDoCatalogo espaça as consultas ao catálogo da conta: a banca faz
// num minuto o que o atendimento faz numa tarde, e o catálogo é o sistema do
// cliente, não o nosso.
type limitadorDoCatalogo struct {
	mu        sync.Mutex
	ultima    time.Time
	intervalo time.Duration
}

func (l *limitadorDoCatalogo) esperar(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if espera := time.Until(l.ultima.Add(l.intervalo)); espera > 0 {
		t := time.NewTimer(espera)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	l.ultima = time.Now()
	return nil
}

// cacheDoCatalogo guarda a resposta de cada consulta do momento: dois
// candidatos que buscam "colchão queen" leem o MESMO catálogo — é justiça
// entre eles, e é uma consulta a menos no sistema do cliente.
type cacheDoCatalogo struct {
	mu       sync.Mutex
	porChave map[string]string
}

// executorDaBanca decide o que cada ferramenta faz na banca. Um por
// candidato (registra as chamadas dele); o cache e o limitador são do momento
// e da conta.
type executorDaBanca struct {
	s         *Servidor
	ctx       context.Context
	conta     uuid.UUID
	conversa  uuid.UUID
	ofertas   ofertasDaConta
	cache     *cacheDoCatalogo
	limitador *limitadorDoCatalogo
	chamadas  []banca.ChamadaRegistrada
}

// ferramentasQueRodamDeVerdade é a lista de permissão. Uma só, de propósito:
// as duas consultas ao catálogo, que só LEEM do sistema do cliente.
var ferramentasQueRodamDeVerdade = map[string]bool{"buscar_produtos": true, "detalhes_do_produto": true}

func (e *executorDaBanca) executar(ch agent.Chamada) string {
	nome := nomeCanonicoDaFerramenta(ch.Ferramenta)
	reg := banca.ChamadaRegistrada{Ferramenta: nome, Argumentos: string(ch.Argumentos), Simulada: !ferramentasQueRodamDeVerdade[nome]}
	if ferramentasQueRodamDeVerdade[nome] {
		reg.Resultado, reg.Valida, reg.Motivo = e.consultarCatalogo(nome, ch.Argumentos)
	} else {
		reg.Resultado, reg.Valida, reg.Motivo = resultadoSimulado(nome, ch.Argumentos, e.ofertas)
	}
	e.chamadas = append(e.chamadas, reg)
	return reg.Resultado
}

func (e *executorDaBanca) consultarCatalogo(nome string, args json.RawMessage) (string, bool, string) {
	if !temArgumento(args) {
		return "diga o que buscar: tipo de produto, características, cidade ou faixa de preço", false, "consulta vazia"
	}
	chave := chaveDaConsulta(nome, args)
	e.cache.mu.Lock()
	if r, ok := e.cache.porChave[chave]; ok {
		e.cache.mu.Unlock()
		return r, true, ""
	}
	e.cache.mu.Unlock()

	if err := e.limitador.esperar(e.ctx); err != nil {
		e.s.log.WarnContext(e.ctx, "banca: consulta ao catálogo abandonada", "conta", e.conta, "conversa", e.conversa, "err", err)
		return "não consegui consultar o catálogo agora", false, err.Error()
	}
	var r string
	if nome == "detalhes_do_produto" {
		r = e.s.ferramentaDetalharProduto(e.ctx, e.conta, args)
	} else {
		r = e.s.ferramentaBuscarProdutos(e.ctx, e.conta, args)
	}
	e.cache.mu.Lock()
	e.cache.porChave[chave] = r
	e.cache.mu.Unlock()
	return r, true, ""
}

// chaveDaConsulta identifica a consulta pelo que ela PEDE ao catálogo: a
// ferramenta e os argumentos, com o texto livre sem diferença de caixa e de
// espaço — "Colchão  Queen" e "colchão queen" são a mesma busca. Os filtros
// tipados entram como vieram (json.Marshal ordena as chaves).
func chaveDaConsulta(nome string, args json.RawMessage) string {
	var m map[string]any
	_ = json.Unmarshal(args, &m)
	for k, v := range m {
		if s, ok := v.(string); ok {
			m[k] = strings.ToLower(strings.Join(strings.Fields(s), " "))
		}
	}
	b, _ := json.Marshal(m)
	return nome + " " + string(b)
}

// resultadoSimulado responde como a ferramenta de produção responderia no
// sucesso — o candidato segue a conversa como seguiria de verdade — e confere
// se o id que ele usou existia. Nada aqui toca banco, CRM ou WhatsApp.
func resultadoSimulado(nome string, args json.RawMessage, o ofertasDaConta) (resultado string, valida bool, motivo string) {
	var a map[string]any
	if json.Unmarshal(args, &a) != nil {
		return "argumentos de " + nome + " inválidos", false, "argumentos ilegíveis"
	}
	texto := func(k string) string { v, _ := a[k].(string); return strings.TrimSpace(v) }
	switch nome {
	case "mover_card":
		if etapa, ok := o.etapas[texto("stage_id")]; ok {
			return fmt.Sprintf("card movido para a etapa %q", etapa), true, ""
		}
		return "essa etapa não está liberada para a IA", false, "etapa não oferecida"
	case "preencher_campo":
		if campo, ok := o.campos[texto("field_id")]; ok && texto("value") != "" {
			return fmt.Sprintf("campo %q preenchido com %q", campo, texto("value")), true, ""
		}
		return "campo não encontrado", false, "campo não oferecido ou valor vazio"
	case "enviar_produto":
		if produto, ok := o.produtos[texto("produto_id")]; ok {
			return fmt.Sprintf("arquivo de %q enviado ao lead", produto), true, ""
		}
		return "produto não encontrado", false, "produto não oferecido"
	case "agendar_followup":
		quer := strings.ToLower(texto("cadencia"))
		for _, c := range o.cadencias {
			if strings.ToLower(c) == quer || (quer == "" && len(o.cadencias) == 1) {
				return fmt.Sprintf("lead inscrito na cadência %q", c), true, ""
			}
		}
		return "cadência não encontrada; disponíveis: " + strings.Join(o.cadencias, ", "), false, "cadência não oferecida"
	case "notificar_equipe":
		if texto("mensagem") == "" {
			return "diga na chamada o que a equipe precisa saber (campo mensagem)", false, "mensagem vazia"
		}
		return "equipe notificada no painel", true, ""
	case "passar_para_humano":
		return "conversa escalada para um atendente humano", true, ""
	case "encerrar_conversa":
		return "conversa encerrada", true, ""
	case "adicionar_tag", "remover_tag":
		if texto("tag_id") == "" {
			return "tag não encontrada", false, "tag vazia"
		}
		return "tag atualizada no card", true, ""
	case "criar_nota":
		if texto("texto") == "" {
			return "diga o texto da nota", false, "texto vazio"
		}
		return "nota escrita no card", true, ""
	case "criar_tarefa":
		if texto("texto") == "" {
			return "diga o que a tarefa pede", false, "texto vazio"
		}
		return "tarefa criada no card", true, ""
	default:
		return fmt.Sprintf("ferramenta %q ainda não disponível", nome), false, "ferramenta desconhecida"
	}
}

// ---------------------------------------------------------------- candidatos

func (s *Servidor) llmDaBanca(modelo string, cfg BancaConfig) (agent.LLM, error) {
	if agent.ProvedorDoModelo(modelo) == agent.ProvedorHermes {
		// O candidato do Hermes roda com a chave da instalação: a banca não é
		// de conta nenhuma.
		if s.novoLLMHermes == nil || s.chaveHermesDaPlataforma == "" {
			return nil, errors.New("banca sem o Hermes da instalação (HERMES_BASE_URL e HERMES_API_KEY)")
		}
		return s.novoLLMHermes(s.chaveHermesDaPlataforma), nil
	}
	if agent.ProvedorDoModelo(modelo) == agent.ProvedorDeepSeek {
		if s.novoLLMDeepSeek == nil || cfg.ChaveDeepSeek == "" {
			return nil, errors.New("banca sem chave da DeepSeek da plataforma (DEEPSEEK_API_KEY)")
		}
		return s.novoLLMDeepSeek(cfg.ChaveDeepSeek), nil
	}
	if s.novoLLM == nil || cfg.ChaveOpenAI == "" {
		return nil, errors.New("banca sem chave da OpenAI da plataforma (OPENAI_API_KEY)")
	}
	return s.novoLLM(cfg.ChaveOpenAI), nil
}

func (s *Servidor) rodarCandidatos(ctx context.Context, cena *cenaDaBanca, agente dbv1.AiAgent, cfg BancaConfig,
	ofertas ofertasDaConta, limitador *limitadorDoCatalogo, orc *orcamentoDaBanca,
) []banca.EventoCandidato {
	cache := &cacheDoCatalogo{porChave: map[string]string{}}
	out := make([]banca.EventoCandidato, len(cfg.Candidatos))
	vagas := make(chan struct{}, cfg.Paralelo)
	var wg sync.WaitGroup
	for i, cand := range cfg.Candidatos {
		wg.Add(1)
		go func(i int, cand banca.Candidato) {
			defer wg.Done()
			vagas <- struct{}{}
			defer func() { <-vagas }()
			exec := &executorDaBanca{s: s, ctx: ctx, conta: agente.AccountID, conversa: cena.conversa,
				ofertas: ofertas, cache: cache, limitador: limitador}
			out[i] = s.rodarCandidato(ctx, cena, cand, agente, cfg, exec, orc)
		}(i, cand)
	}
	wg.Wait()
	return out
}

func (s *Servidor) rodarCandidato(ctx context.Context, cena *cenaDaBanca, cand banca.Candidato, agente dbv1.AiAgent,
	cfg BancaConfig, exec *executorDaBanca, orc *orcamentoDaBanca,
) banca.EventoCandidato {
	modelo := cand.Modelo
	if modelo == "" {
		modelo = agente.Model
	}
	ev := banca.EventoCandidato{Tipo: "banca_candidato", Momento: cena.Evento.Momento, Conta: cena.Evento.Conta,
		Candidato: cand.Nome, Modelo: modelo}

	llm, err := s.llmDaBanca(modelo, cfg)
	if err != nil {
		ev.Erro = err.Error()
		return ev
	}
	// Cópia de verdade: o laço acrescenta ao histórico, e os candidatos rodam
	// ao mesmo tempo sobre a mesma cena.
	req := cena.Req
	req.Historico = append(make([]agent.Fala, 0, len(cena.Req.Historico)), cena.Req.Historico...)
	req.Ferramentas = append(make([]agent.Ferramenta, 0, len(cena.Req.Ferramentas)), cena.Req.Ferramentas...)
	req.Modelo = modelo
	if cand.Temperatura != nil {
		req.Temperatura = *cand.Temperatura
	}
	req.EsforcoDeRaciocinio = cand.Esforco
	if agent.UsaDialetoDeRaciocinio(modelo) || cand.Esforco != "" {
		// max_completion_tokens inclui o raciocínio: o teto da conta, pensado
		// para resposta, cortaria o modelo antes de ele escrever.
		req.MaxTokens = 0
	}

	ctxC, cancelar := context.WithTimeout(ctx, 3*time.Minute)
	defer cancelar()
	resposta, err := s.rodarVoltas(ctxC, llm, req, cena.MaxVoltas, exec.executar,
		func(uso agent.Uso, d time.Duration) {
			ev.Voltas++
			ev.TokensEntrada += uso.TokensEntrada
			ev.TokensCache += uso.TokensCache
			ev.TokensSaida += uso.TokensSaida
			ev.LatenciaMs += d.Milliseconds()
			if usd, ok := banca.Custo(modelo, uso, time.Now()); ok {
				ev.CustoUSD += usd
				orc.somar(usd)
			}
		})
	if err != nil {
		ev.Erro = err.Error()
	}
	ev.Resposta = resposta
	ev.Chamadas = exec.chamadas
	ev.Sinais = banca.Checar(resposta, exec.chamadas, cena.Fontes, cena.CatalogoOferecido)
	ev.Sinais.LinksRepetidos = agent.LinksRepetidos(resposta, cena.LinksEnviados)
	return ev
}

// ---------------------------------------------------------------- juízes

// julgarMomento roda cada juiz em duas ordens: a mesma resposta lida em
// primeiro e em último lugar. O viés de posição do juiz aparece como
// diferença entre as duas, e a média o dilui.
func (s *Servidor) julgarMomento(ctx context.Context, cena *cenaDaBanca, resultados []banca.EventoCandidato,
	cfg BancaConfig, indice int64, orc *orcamentoDaBanca,
) []banca.EventoJuiz {
	var julgaveis []banca.EventoCandidato
	for _, r := range resultados {
		if r.Erro == "" {
			julgaveis = append(julgaveis, r)
		}
	}
	if len(julgaveis) == 0 || len(cfg.Juizes) == 0 {
		return nil
	}
	type tarefa struct {
		juiz  banca.Candidato
		ordem int
	}
	var tarefas []tarefa
	for _, j := range cfg.Juizes {
		tarefas = append(tarefas, tarefa{j, 0}, tarefa{j, 1})
	}
	out := make([]banca.EventoJuiz, len(tarefas))
	var wg sync.WaitGroup
	for i, t := range tarefas {
		wg.Add(1)
		go func(i int, t tarefa) {
			defer wg.Done()
			semente := cfg.Semente + indice*7919 + int64(t.ordem)*104729
			out[i] = s.julgar(ctx, cena, julgaveis, t.juiz, t.ordem, semente, cfg, orc)
		}(i, t)
	}
	wg.Wait()
	return out
}

func (s *Servidor) julgar(ctx context.Context, cena *cenaDaBanca, resultados []banca.EventoCandidato, juiz banca.Candidato,
	ordem int, semente int64, cfg BancaConfig, orc *orcamentoDaBanca,
) banca.EventoJuiz {
	ev := banca.EventoJuiz{Tipo: "banca_juiz", Momento: cena.Evento.Momento, Juiz: juiz.Nome, Ordem: ordem}
	perm := banca.Permutacao(len(resultados), semente)
	rotulos := banca.Rotulos(len(resultados))
	candidaturas := make([]banca.Candidatura, len(resultados))
	nomePorRotulo := map[string]string{}
	for i, p := range perm {
		r := resultados[p]
		candidaturas[i] = banca.Candidatura{Rotulo: rotulos[i], Resposta: r.Resposta, Chamadas: r.Chamadas}
		nomePorRotulo[rotulos[i]] = r.Candidato
	}
	sistema, usuario := banca.PromptDoJuiz(cena.ParaJuiz, candidaturas)

	llm, err := s.llmDaBanca(juiz.Modelo, cfg)
	if err != nil {
		ev.Erro = err.Error()
		return ev
	}
	temp := 0.0
	if juiz.Temperatura != nil {
		temp = *juiz.Temperatura
	}
	ctxJ, cancelar := context.WithTimeout(ctx, 4*time.Minute)
	defer cancelar()
	resp, err := llm.Completar(ctxJ, agent.Requisicao{
		Modelo: juiz.Modelo, Temperatura: temp, EsforcoDeRaciocinio: juiz.Esforco,
		Sistema: sistema, Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: usuario}},
	})
	if usd, ok := banca.Custo(juiz.Modelo, resp.Uso, time.Now()); ok {
		ev.CustoUSD = usd
		orc.somar(usd)
	}
	if err != nil {
		ev.Erro = err.Error()
		return ev
	}
	veredito, err := banca.LerVeredito(resp.Texto)
	if err != nil {
		ev.Erro = err.Error()
		return ev
	}
	for _, a := range banca.ConferirVeredito(veredito, cena.ParaJuiz, candidaturas) {
		ev.Avaliacoes = append(ev.Avaliacoes, banca.AvaliacaoDoCandidato{Candidato: nomePorRotulo[a.Rotulo], Avaliacao: a})
	}
	for _, r := range veredito.Ranking {
		if nome, ok := nomePorRotulo[strings.TrimSpace(r)]; ok {
			ev.Ranking = append(ev.Ranking, nome)
		}
	}
	return ev
}

// ---------------------------------------------------------------- trilha B

// trilhaDaFicha compara os modelos na extração de ficha contra o que uma
// PESSOA gravou à mão. Concordar com o gpt-4o mediria parecença com o gpt-4o,
// não acerto — o gabarito humano é o que diz se o valor está certo.
func (s *Servidor) trilhaDaFicha(ctx context.Context, conta uuid.UUID, cfg BancaConfig, esc *banca.Escritor, orc *orcamentoDaBanca) {
	convs, err := s.q().ListarConversasComGabaritoV1(ctx, dbv1.ListarConversasComGabaritoV1Params{
		AccountID: conta, Lim: int32(min(cfg.FichasPorConta, 500)), //nolint:gosec // limitado a 500 acima
	})
	if err != nil || len(convs) == 0 {
		return
	}
	campos, err := s.q().ListarCamposAiFillV1(ctx, conta)
	if err != nil || len(campos) == 0 {
		return
	}
	porID := map[uuid.UUID]bool{}
	for _, c := range campos {
		porID[c.ID] = true
	}
	local := s.localDaConta(ctx, conta)
	sistema := promptDeExtracao(campos, nil, false, linhaDeHoje(time.Now(), local))

	for _, cv := range convs {
		if orc.esgotado() {
			return
		}
		conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: cv.ConversationID, AccountID: conta})
		if err != nil {
			continue
		}
		masc := banca.NovaMascara()
		masc.Conhecer(conv.Name)
		masc.ConhecerTelefone(conv.Phone)
		transcricao := masc.Texto(transcricaoParaExtracao(s.historicoParaLLM(ctx, conta, conv.ID)))

		gabarito := map[uuid.UUID]string{}
		valores, _ := s.q().ListarValoresDaConversaV1(ctx, dbv1.ListarValoresDaConversaV1Params{AccountID: conta, ConversationID: conv.ID})
		for _, v := range valores {
			if v.FilledBy == "human" && strings.TrimSpace(v.Value) != "" && porID[v.FieldID] {
				gabarito[v.FieldID] = masc.Texto(v.Value)
			}
		}
		inicio := s.inicioDaConversa(ctx, conta, conv)
		for _, cand := range cfg.Fichas {
			esc.Gravar(s.fichaDoCandidato(ctx, conta, conv.ID, cand, sistema, transcricao, campos, gabarito, local, inicio, cfg, orc))
		}
	}
}

func (s *Servidor) fichaDoCandidato(ctx context.Context, conta, conversa uuid.UUID, cand banca.Candidato, sistema, transcricao string,
	campos []dbv1.CustomField, gabarito map[uuid.UUID]string, local *time.Location, inicio time.Time, cfg BancaConfig, orc *orcamentoDaBanca,
) banca.EventoFicha {
	ev := banca.EventoFicha{Tipo: "banca_ficha", Conta: conta.String(), Conversa: conversa.String()[:8],
		Candidato: cand.Nome, Gabarito: len(gabarito)}
	modelo := cand.Modelo
	if modelo == "" {
		modelo = modeloDeExtracao
	}
	llm, err := s.llmDaBanca(modelo, cfg)
	if err != nil {
		ev.Erro = err.Error()
		return ev
	}
	temp := 0.0
	if cand.Temperatura != nil {
		temp = *cand.Temperatura
	}
	ctxF, cancelar := context.WithTimeout(ctx, orcamentoDaExtracao)
	defer cancelar()
	inicioChamada := time.Now()
	resp, err := llm.Completar(ctxF, agent.Requisicao{
		Modelo: modelo, Temperatura: temp, EsforcoDeRaciocinio: cand.Esforco,
		Sistema: sistema, Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: transcricao}},
	})
	ev.LatenciaMs = time.Since(inicioChamada).Milliseconds()
	if usd, ok := banca.Custo(modelo, resp.Uso, time.Now()); ok {
		ev.CustoUSD = usd
		orc.somar(usd)
	}
	if err != nil {
		ev.Erro = err.Error()
		return ev
	}
	var ex extracaoFicha
	if json.Unmarshal([]byte(jsonDaResposta(resp.Texto)), &ex) != nil {
		return ev // JSON inválido: é exatamente o que a métrica conta
	}
	ev.JSONValido = true
	for _, v := range ex.Campos {
		if strings.TrimSpace(v.Valor) == "" {
			continue
		}
		ev.Extraidos++
		if trechoConfere(transcricao, v.Trecho) {
			ev.ComProva++
		}
	}
	plano, _ := planoDePreenchimento(campos, ex.Campos, contextoFicha{Local: local, Transcricao: transcricao, Inicio: inicio})
	ev.Gravaria = len(plano)
	gravado := map[uuid.UUID]string{}
	for _, p := range plano {
		gravado[p.Campo.ID] = p.Bruto
	}
	for campo, certo := range gabarito {
		veio, ok := gravado[campo]
		switch {
		case !ok:
			// Omissão: nem acerto nem erro. O relatório mostra como a
			// diferença entre o gabarito e a soma dos dois.
		case valoresBatem(veio, certo):
			ev.Acertos++
		default:
			ev.Errados++
		}
	}
	return ev
}

// valoresBatem compara o que o modelo gravaria com o que a pessoa gravou, sem
// caixa, acento e pontuação, aceitando um conter o outro ("casal" em "colchão
// casal"). É grosseiro de propósito: a métrica é acerto de CONTEÚDO, não de
// formatação.
func valoresBatem(a, b string) bool {
	x, y := normalizarProva(a), normalizarProva(b)
	if x == "" || y == "" {
		return false
	}
	if x == y {
		return true
	}
	curto, longo := x, y
	if len(curto) > len(longo) {
		curto, longo = longo, curto
	}
	return len([]rune(curto)) >= 3 && strings.Contains(longo, curto)
}

// ---------------------------------------------------------------- orçamento

// orcamentoDaBanca é o teto duro de gasto. Conferido antes de cada momento e
// de cada ficha: um momento começado termina (metade de um momento não vale
// nada), e o que ficou de fora é contado e dito no fim.
type orcamentoDaBanca struct {
	mu    sync.Mutex
	teto  float64
	gasto float64
}

func (o *orcamentoDaBanca) somar(usd float64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.gasto += usd
}

func (o *orcamentoDaBanca) esgotado() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.teto > 0 && o.gasto >= o.teto
}

func (o *orcamentoDaBanca) gastoAte() float64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.gasto
}

func nomesDe(cs []banca.Candidato) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Nome)
	}
	return out
}
