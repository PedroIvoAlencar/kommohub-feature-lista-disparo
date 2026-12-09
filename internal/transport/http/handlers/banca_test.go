package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/banca"
)

// A banca reencena conversas reais. O que estes testes provam é que
// REENCENAR não é ATENDER: nenhuma mensagem sai, nada é gravado, e a cena é
// a mesma que o turno de produção montaria.

const catalogoDaSonhar = `{"results":[{"sku":"SC-101","nome":"Colchão Conforto Casal","preco":1599.0}]}`

// semeiaMomento cria uma conversa com um momento de banca: o lead pergunta, a
// IA responde duas horas atrás — dentro da janela de dias.
func semeiaMomento(t *testing.T, s *suite, produto uuid.UUID) (conv uuid.UUID) {
	t.Helper()
	mustExec(t, s.DB, `UPDATE accounts SET name='Sonhar Colchões' WHERE id=$1`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a Sonhar.')`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO products (id, account_id, name, media_url) VALUES ($1,$2,'Colchão Conforto Casal','https://cdn.teste/casal.jpg')`,
		produto, s.ContaID)
	conv = uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina Alves','5583911180001')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'in','lead','text','aqui é a Marina, meu zap reserva é 83 98877-6655', now() - interval '3 hours'),
		($1,$2,'in','lead','text','tem colchão queen?', now() - interval '2 hours'),
		($1,$2,'out','ai','text','Temos sim! Qual cidade?', now() - interval '2 hours' + interval '10 seconds')`, s.ContaID, conv)
	return conv
}

func configDaBanca(s *suite, candidatos string) BancaConfig {
	cands, err := banca.LerCandidatos(candidatos)
	if err != nil {
		s.T.Fatal(err)
	}
	return BancaConfig{
		Contas: []uuid.UUID{s.ContaID}, Dias: 30, MomentosPorConta: 5, Semente: 1,
		Candidatos: cands, ChaveOpenAI: "sk-plataforma-banca", ChaveDeepSeek: "ds-plataforma-banca", Paralelo: 1,
	}
}

// TestBancaNaoTocaOLead é a alma da banca: o candidato pede para mandar foto,
// encerrar a conversa e passar para humano — e nada disso pode acontecer. Só
// o catálogo é consultado de verdade.
func TestBancaNaoTocaOLead(t *testing.T) {
	produto := uuid.New()
	s := novaSuite(t, comWhatsApp(), comCatalogoMCP(catalogoDaSonhar), comIA(
		// O roteiro do candidato: primeiro pede quatro ferramentas, depois responde.
		chamarFerramentas(
			chamadaRoteirizada{Nome: "buscar_produtos", Args: `{"consulta":"colchão queen"}`},
			chamadaRoteirizada{Nome: "enviar_produto", Args: `{"produto_id":"` + produto.String() + `"}`},
			chamadaRoteirizada{Nome: "encerrar_conversa", Args: `{"motivo":"lead atendido"}`},
			chamadaRoteirizada{Nome: "passar_para_humano", Args: `{"motivo":"quer negociar"}`},
		),
		"Não temos queen publicado; o casal sai por R$ 1.599.",
	))
	ctx := context.Background()
	conv := semeiaMomento(t, s, produto)

	var mensagensAntes int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1`, conv).Scan(&mensagensAntes)

	var saida bytes.Buffer
	if err := s.Srv.RodarBanca(ctx, configDaBanca(s, "atual"), &saida); err != nil {
		t.Fatalf("banca: %v", err)
	}

	// 1. Ninguém recebeu nada: nem mídia, nem texto, nem "digitando".
	if n := s.WhatsApp.Total(); n != 0 {
		t.Fatalf("a banca falou com o WhatsApp %d vez(es): %s", n, s.WhatsApp.resumo())
	}
	// 2. A conversa segue como estava: aberta, com a IA, sem mensagem nova.
	var status string
	var humano bool
	var mensagensDepois int
	if err := s.DB.QueryRow(ctx, `SELECT status, human FROM conversations WHERE id=$1`, conv).Scan(&status, &humano); err != nil {
		t.Fatal(err)
	}
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1`, conv).Scan(&mensagensDepois)
	if status != "ia" || humano || mensagensDepois != mensagensAntes {
		t.Errorf("a banca mexeu na conversa: status=%q humano=%v mensagens %d→%d", status, humano, mensagensAntes, mensagensDepois)
	}
	// 3. O catálogo, sim, foi consultado de verdade.
	if len(s.MCP.Em("/tools/call")) == 0 {
		t.Errorf("a busca no catálogo não chegou ao MCP: %s", s.MCP.resumo())
	}
	// 4. A chave usada foi a da plataforma, nunca a da conta.
	for _, r := range s.OpenAI.Em("/chat/completions") {
		if r.Token != "Bearer sk-plataforma-banca" {
			t.Errorf("a banca usou outra chave: %q", r.Token)
		}
	}

	// Lida ANTES de LerEventos, que consome o buffer.
	texto := saida.String()
	ev, _, err := banca.LerEventos(&saida)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Momentos) != 1 || len(ev.Candidatos) != 1 {
		t.Fatalf("eventos: %d momento(s), %d candidato(s)\n%s", len(ev.Momentos), len(ev.Candidatos), saida.String())
	}
	c := ev.Candidatos[0]
	if c.Erro != "" || !strings.Contains(c.Resposta, "R$ 1.599") {
		t.Errorf("candidato: erro=%q resposta=%q", c.Erro, c.Resposta)
	}
	simuladas := map[string]bool{}
	for _, ch := range c.Chamadas {
		simuladas[ch.Ferramenta] = ch.Simulada
		if !ch.Valida {
			t.Errorf("%s dada como inválida (%s) — o id era da conta", ch.Ferramenta, ch.Motivo)
		}
	}
	if simuladas["buscar_produtos"] {
		t.Error("buscar_produtos foi simulada — devia rodar de verdade")
	}
	for _, nome := range []string{"enviar_produto", "encerrar_conversa", "passar_para_humano"} {
		if !simuladas[nome] {
			t.Errorf("%s não foi simulada", nome)
		}
	}
	if len(c.Sinais.PrecosInventados) != 0 {
		t.Errorf("o preço do catálogo foi dado como inventado: %v", c.Sinais.PrecosInventados)
	}
	// A máscara: nada que identifica o lead aparece no que saiu — nem na
	// saída da banca, nem no que foi mandado ao modelo.
	enviado := ""
	for _, r := range s.OpenAI.Todas() {
		enviado += string(r.Corpo)
	}
	for _, pessoal := range []string{"Marina", "Alves", "98877-6655", "5583911180001"} {
		if strings.Contains(texto, pessoal) || strings.Contains(enviado, pessoal) {
			t.Errorf("%q vazou (saída da banca ou pedido ao modelo)", pessoal)
		}
	}
}

// A cena da banca é o pedido de produção: mesmo prompt, mesmas ferramentas
// (inclusive as que só existem com Kommo), mesmo histórico, mesmo contexto.
func TestCenaDaBancaEOPedidoDoTurno(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi!"), comKommo(cenarioKommo{
		ContatoID: 601, Telefone: "5583911190001",
		Leads: []leadDeTeste{{ID: 9101, CriadoUnix: 1_700_000_000, EtapaExterna: 42, FunilExterno: 7}},
	}))
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a {{empresa}}.')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911190001')`, conv, s.ContaID)
	// Um link já enviado: a linha do que o lead já recebeu entra no contexto
	// pelo mesmo caminho nos dois lados, e a comparação abaixo a exercita.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'out','ai','text','Olha o catálogo: https://loja.exemplo/catalogo', now() - interval '2 minutes'),
		($1,$2,'in','lead','text','oi, quero um orçamento', now() - interval '1 minute')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	var enviado struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(s.OpenAI.UmaEm(t, "/chat/completions").Corpo, &enviado); err != nil {
		t.Fatal(err)
	}

	agente, _ := s.Srv.q().BuscarAgenteV1(ctx, s.ContaID)
	c, _ := s.Srv.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conv, AccountID: s.ContaID})
	_, errKommo := s.Srv.credenciais.Kommo(ctx, s.ContaID)
	// O instante é antes da resposta que o turno acabou de gravar — como na
	// banca, que corta no momento em que a IA ia responder.
	req, _ := s.Srv.pedidoDoMomento(ctx, s.ContaID, agente, c, errKommo == nil, time.Now().Add(-30*time.Second))

	if enviado.Messages[0].Content != req.Sistema {
		t.Errorf("o prompt da banca difere do turno:\n  turno: %q\n  banca: %q", enviado.Messages[0].Content, req.Sistema)
	}
	var doTurno, daBanca []string
	for _, f := range enviado.Tools {
		doTurno = append(doTurno, f.Function.Name+"|"+f.Function.Description)
	}
	for _, f := range req.Ferramentas {
		daBanca = append(daBanca, f.Nome+"|"+f.Descricao)
	}
	if strings.Join(doTurno, "\n") != strings.Join(daBanca, "\n") {
		t.Errorf("as ferramentas da banca diferem das do turno:\n  turno: %v\n  banca: %v", doTurno, daBanca)
	}
	if len(enviado.Messages) != len(req.Historico)+2 || enviado.Messages[1].Content != req.Historico[0].Texto {
		t.Errorf("o histórico da banca difere do turno: %d mensagens no turno, %d falas na banca", len(enviado.Messages), len(req.Historico))
	}
	// O contexto só pode diferir na linha do relógio (o momento é outro).
	semRelogio := func(s string) string {
		if i := strings.Index(s, "\n\n"); i >= 0 {
			return s[i:]
		}
		return ""
	}
	if !strings.Contains(req.ContextoFinal, "https://loja.exemplo/catalogo") {
		t.Errorf("o link já enviado não chegou ao contexto da banca:\n%s", req.ContextoFinal)
	}
	if semRelogio(enviado.Messages[len(enviado.Messages)-1].Content) != semRelogio(req.ContextoFinal) {
		t.Errorf("o contexto da banca difere do turno:\n  turno: %q\n  banca: %q",
			enviado.Messages[len(enviado.Messages)-1].Content, req.ContextoFinal)
	}
}

// Só a PRIMEIRA bolha de cada resposta é momento, a amostra é reproduzível e
// respeita o teto por conversa.
func TestEscolherMomentos(t *testing.T) {
	s := novaSuite(t)
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','x')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lia','5583911190002')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'in','lead','text','qual o preço do casal?', now() - interval '5 hours'),
		($1,$2,'out','ai','text','O casal sai por R$ 1.599.', now() - interval '5 hours' + interval '10 seconds'),
		($1,$2,'out','ai','text','Quer que eu te mande a foto?', now() - interval '5 hours' + interval '20 seconds'),
		($1,$2,'in','lead','text','obrigada', now() - interval '3 hours'),
		($1,$2,'out','ai','text','Por nada!', now() - interval '3 hours' + interval '5 seconds'),
		($1,$2,'in','lead','text','e o king?', now() - interval '40 days'),
		($1,$2,'out','ai','text','Temos!', now() - interval '40 days' + interval '5 seconds')`, s.ContaID, conv)

	cfg := BancaConfig{Dias: 30, MomentosPorConta: 10, PorConversa: 5, Semente: 3}
	a, err := s.Srv.escolherMomentos(ctx, s.ContaID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 2 {
		t.Fatalf("momentos = %d, queria 2 (a 2ª bolha e o de 40 dias ficam de fora): %+v", len(a), a)
	}
	respostas := map[string]string{}
	for _, m := range a {
		respostas[m.resposta] = m.categoria
	}
	if respostas["O casal sai por R$ 1.599."] != "catalogo" || respostas["Por nada!"] != "geral" {
		t.Errorf("categorias = %v", respostas)
	}
	b, _ := s.Srv.escolherMomentos(ctx, s.ContaID, cfg)
	if len(b) != len(a) || a[0].id != b[0].id || a[1].id != b[1].id {
		t.Error("a mesma semente deu amostras diferentes")
	}
	cfg.PorConversa = 1
	if c, _ := s.Srv.escolherMomentos(ctx, s.ContaID, cfg); len(c) != 1 {
		t.Errorf("com teto de 1 por conversa vieram %d momentos", len(c))
	}
}

func TestResultadoSimuladoConfereIds(t *testing.T) {
	o := ofertasDaConta{
		etapas:    map[string]string{"etapa-1": "Agendado"},
		campos:    map[string]string{"campo-1": "Cidade"},
		produtos:  map[string]string{"prod-1": "Casal"},
		cadencias: []string{"Reengajar"},
	}
	casos := []struct {
		nome, args string
		valida     bool
	}{
		{"mover_card", `{"stage_id":"etapa-1"}`, true},
		{"mover_card", `{"stage_id":"etapa-inventada"}`, false},
		{"preencher_campo", `{"field_id":"campo-1","value":"Cabedelo"}`, true},
		{"preencher_campo", `{"field_id":"campo-1","value":""}`, false},
		{"enviar_produto", `{"produto_id":"prod-1"}`, true},
		{"enviar_produto", `{"produto_id":"prod-9"}`, false},
		{"agendar_followup", `{"cadencia":"reengajar"}`, true},
		{"agendar_followup", `{}`, true}, // uma cadência só: vale sem nome
		{"notificar_equipe", `{"mensagem":""}`, false},
		{"passar_para_humano", `{}`, true},
		{"ferramenta_que_nao_existe", `{}`, false},
		{"mover_card", `não é json`, false},
	}
	for _, c := range casos {
		_, valida, motivo := resultadoSimulado(c.nome, json.RawMessage(c.args), o)
		if valida != c.valida {
			t.Errorf("%s %s: válida=%v (%s), queria %v", c.nome, c.args, valida, motivo, c.valida)
		}
	}
}

// Trilha B: o modelo extrai a ficha e é comparado com o que uma PESSOA gravou.
func TestTrilhaDaFichaComparaComOGabaritoHumano(t *testing.T) {
	conv, tamanho, cidade := uuid.New(), uuid.New(), uuid.New()
	// O modelo acerta o tamanho, erra a cidade — com prova nos dois.
	extracao := `{"campos":{"` + tamanho.String() + `":{"valor":"casal","trecho":"quero um colchão casal"},` +
		`"` + cidade.String() + `":{"valor":"João Pessoa","trecho":"moro em João Pessoa"}}}`
	s := novaSuite(t, comIA(extracao))
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','x')`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lia','5583911190003')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, ai_fill_enabled, sort) VALUES
		($1,$2,'lead','Tamanho','text',true,1), ($3,$2,'lead','Cidade','text',true,2)`, tamanho, s.ContaID, cidade)
	mustExec(t, s.DB, `INSERT INTO custom_field_values (account_id, conversation_id, field_id, value, filled_by) VALUES
		($1,$2,$3,'Casal','human'), ($1,$2,$4,'Cabedelo','human')`, s.ContaID, conv, tamanho, cidade)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body) VALUES
		($1,$2,'in','lead','text','quero um colchão casal, moro em João Pessoa')`, s.ContaID, conv)

	cfg := configDaBanca(s, "atual")
	cfg.Fichas, _ = banca.LerCandidatos("gpt-4o")
	cfg.FichasPorConta = 5
	var saida bytes.Buffer
	s.Srv.trilhaDaFicha(ctx, s.ContaID, cfg, banca.NovoEscritor(&saida), &orcamentoDaBanca{})
	ev, _, _ := banca.LerEventos(&saida)
	if len(ev.Fichas) != 1 {
		t.Fatalf("fichas = %d\n%s", len(ev.Fichas), saida.String())
	}
	f := ev.Fichas[0]
	if !f.JSONValido || f.Gabarito != 2 || f.Acertos != 1 || f.Errados != 1 || f.ComProva != 2 || f.Gravaria != 2 {
		t.Errorf("ficha = %+v", f)
	}
}

// Um candidato da DeepSeek roda pelo adapter de produção, com a chave da
// plataforma e o raciocínio desligado — o servidor de teste recusa o
// contrário, como a DeepSeek recusa.
func TestBancaRodaCandidatoDaDeepSeek(t *testing.T) {
	s := novaSuite(t, comCatalogoMCP(catalogoDaSonhar),
		comIA(`{"avaliacoes":[{"rotulo":"A","notas":{"fidelidade":5,"obediencia":5,"ferramentas":5,"memoria":5,"conducao":5,"naturalidade":5}}],"ranking":["A"]}`),
		comDeepSeek(
			chamarFerramentas(chamadaRoteirizada{Nome: "buscar_produtos", Args: `{"consulta":"queen"}`}),
			"Queen não temos publicado; o casal sai por R$ 1.599.",
		))
	semeiaMomento(t, s, uuid.New())
	cfg := configDaBanca(s, "deepseek-flash@1.0")
	cfg.Juizes, _ = banca.LerCandidatos("gpt-5.5")

	var saida bytes.Buffer
	if err := s.Srv.RodarBanca(context.Background(), cfg, &saida); err != nil {
		t.Fatal(err)
	}
	ev, _, _ := banca.LerEventos(&saida)
	if len(ev.Candidatos) != 1 || ev.Candidatos[0].Erro != "" || !strings.Contains(ev.Candidatos[0].Resposta, "R$ 1.599") {
		t.Fatalf("candidato da DeepSeek: %+v", ev.Candidatos)
	}
	for _, r := range s.DeepSeek.Em("/chat/completions") {
		if r.Token != "Bearer ds-plataforma-banca" {
			t.Errorf("a DeepSeek recebeu outra chave: %q", r.Token)
		}
		if temp := r.JSON(t)["temperature"]; temp != 1.0 {
			t.Errorf("temperature = %v, queria a do candidato (1.0)", temp)
		}
	}
	// O juiz (gpt-5.5) julgou pela OpenAI — duas ordens de leitura.
	if len(ev.Juizes) != 2 || ev.Juizes[0].Erro != "" || len(ev.Juizes[0].Avaliacoes) != 1 {
		t.Errorf("juízes: %+v", ev.Juizes)
	}
	if n := len(s.OpenAI.Em("/chat/completions")); n != 2 {
		t.Errorf("chamadas ao juiz = %d, queria 2", n)
	}
}

// A banca conta quando o candidato manda de novo um link que o lead já tinha
// recebido ANTES do momento — o defeito que motivou o contexto de links. O
// link da resposta gravada no momento não conta como já recebido (o corte é
// estrito): é essa resposta que o candidato está reescrevendo.
func TestBancaContaLinkRepetido(t *testing.T) {
	s := novaSuite(t, comCatalogoMCP(catalogoComLink), comIA(
		chamarFerramentas(chamadaRoteirizada{Nome: "buscar_produtos", Args: `{"consulta":"Orthosono molas"}`}),
		"Não, é de espuma D33. Link: https://loja.exemplo/produtos/orthosono",
	))
	ctx := context.Background()
	mustExec(t, s.DB, `UPDATE accounts SET name='Sonhar Colchões' WHERE id=$1`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a Sonhar.')`, s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Karol Carvalho','5583911180002')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'out','ai','text','Link e detalhes: https://loja.exemplo/produtos/orthosono', now() - interval '3 hours'),
		($1,$2,'in','lead','text','Ele é de molas? quanto custa o colchão?', now() - interval '2 hours'),
		($1,$2,'out','ai','text','Não, é de espuma. O preço está no link: https://loja.exemplo/produtos/orthosono', now() - interval '2 hours' + interval '10 seconds')`,
		s.ContaID, conv)

	var saida bytes.Buffer
	if err := s.Srv.RodarBanca(ctx, configDaBanca(s, "atual"), &saida); err != nil {
		t.Fatalf("banca: %v", err)
	}
	ev, _, err := banca.LerEventos(&saida)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Candidatos) != 1 {
		t.Fatalf("candidatos = %d, queria 1 momento reencenado", len(ev.Candidatos))
	}
	if r := ev.Candidatos[0].Sinais.LinksRepetidos; len(r) != 1 || r[0] != "https://loja.exemplo/produtos/orthosono" {
		t.Errorf("links repetidos = %q, queria o link que o lead já tinha recebido", r)
	}
	if ev.Candidatos[0].Sinais.Inventou() {
		t.Errorf("repetir um link verdadeiro não é inventar: %+v", ev.Candidatos[0].Sinais)
	}
}
