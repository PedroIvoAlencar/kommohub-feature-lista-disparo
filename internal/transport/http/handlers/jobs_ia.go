package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Jobs de IA. Cada um existe em duas camadas:
//
//   - o método do contrato (GenerateSummary, RunDigest…) autoriza a conta e
//     embrulha a resposta HTTP;
//   - o núcleo exportado (GerarResumo, RodarDigest…) faz o trabalho sem conhecer
//     HTTP nem claims.
//
// A separação é o que deixa o worker (cmd/worker) rodar o mesmo job pela fila —
// ele chama o núcleo direto. Produção não tem Redis, então o caminho vivo hoje é
// o endpoint; quando a fila existir, o worker reusa exatamente este código.
//
// A chave da OpenAI é sempre da própria conta, decifrada na hora.

// resumoIA é o que se pede à OpenAI para um resumo.
type resumoIA struct {
	Intent      string   `json:"intent"`
	Objections  []string `json:"objections"`
	NextSteps   []string `json:"next_steps"`
	Sentiment   string   `json:"sentiment"`
	AuditStatus string   `json:"audit_status"`
	AuditNotes  []string `json:"audit_notes"`
}

// GenerateSummary lê a conversa, pede à OpenAI um resumo estruturado (com a
// auditoria contra as diretrizes da conta) e grava em summaries.
func (s *Servidor) GenerateSummary(ctx context.Context, req gen.GenerateSummaryRequestObject) (gen.GenerateSummaryResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	resumo, err := s.GerarResumo(ctx, req.AccountID, req.ConversationID)
	if err != nil {
		return nil, err
	}
	return gen.GenerateSummary201JSONResponse(resumo), nil
}

// GerarResumo é o núcleo do resumo por IA. Reusado pelo worker (job resumo:gerar).
func (s *Servidor) GerarResumo(ctx context.Context, contaID, conversaID uuid.UUID) (gen.Summary, error) {
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: conversaID, AccountID: contaID})
	if err != nil {
		return gen.Summary{}, transport.NotFound("Conversa não encontrada.")
	}
	rota, err := s.iaDaConta(ctx, contaID)
	if err != nil {
		return gen.Summary{}, err
	}

	msgs, _ := s.q().ListarMensagensV1(ctx, dbv1.ListarMensagensV1Params{
		ConversationID: conv.ID, AccountID: contaID, Lim: 60,
	})
	if len(msgs) == 0 {
		return gen.Summary{}, transport.BadRequest("Esta conversa ainda não tem mensagens para resumir.")
	}
	diretrizes, _ := s.q().BuscarDiretrizesV1(ctx, contaID)

	var r resumoIA
	if err := s.pedirJSON(ctx, rota, promptSistemaResumo(diretrizes), transcricaoDaConversa(msgs), 600, "resumo", &r); err != nil {
		return gen.Summary{}, transport.Interno(err)
	}

	linha, err := s.q().InserirResumoV1(ctx, linhaDoResumo(contaID, conv, r))
	if err != nil {
		return gen.Summary{}, transport.Interno(err)
	}

	// O resumo também vira NOTA no card: quem trabalha o lead vive no Kommo, não
	// no nosso painel — se o resumo só existe aqui, ele não é lido. Melhor-esforço
	// de propósito: falhar a nota não invalida o resumo, que já está gravado.
	s.anotarResumoNoCard(ctx, contaID, conv, r)

	return paraSummaryV1(linha), nil
}

// anotarResumoNoCard escreve o resumo da conversa como nota no lead.
//
// Três portões, nesta ordem — e nenhum deles é opcional:
//
//  1. a conta LIGOU a ferramenta "registrar_nota" no agente. A tela de
//     Ferramentas é onde o operador decide o que a IA escreve no CRM dele, e
//     essa chave vale também para a nota do resumo;
//  2. o resumo tem substância (não vira nota só com cabeçalho);
//  3. a MESMA nota ainda não está no card — repetir o resumo não empilha nota
//     igual no histórico de quem trabalha o lead.
func (s *Servidor) anotarResumoNoCard(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, r resumoIA) {
	if !s.notaLiberadaNoAgente(ctx, contaID) {
		return
	}
	if !temSubstancia(r) {
		return
	}
	kc, err := s.clienteKommo(ctx, contaID)
	if err != nil {
		return // conta sem Kommo (modo solo): o resumo vive só no painel
	}
	alvo, ok := s.cardAlvo(ctx, conv, kc)
	if !ok {
		return
	}
	texto := notaDoResumo(r)
	if s.notaJaEstaNoCard(ctx, kc, alvo, texto) {
		s.log.InfoContext(ctx, "nota do resumo já estava no card; nada a escrever",
			"conta", contaID, "conversa", conv.ID, "lead", alvo)
		return
	}
	if err := kc.CriarNota(ctx, alvo, texto); err != nil {
		s.log.WarnContext(ctx, "resumo gravado, mas a nota no card falhou",
			"conta", contaID, "conversa", conv.ID, "lead", alvo, "err", err)
		return
	}
	s.log.InfoContext(ctx, "resumo anotado no card", "conta", contaID, "conversa", conv.ID, "lead", alvo)
}

// notaLiberadaNoAgente respeita a chave "registrar_nota" da tela de Ferramentas.
//
// A ferramenta é herdada do v1 e não tem esquema no nosso código — o modelo
// nunca a recebe, e é assim que o resumo continua MANUAL. Mas a chave segue
// sendo a declaração do operador sobre a IA escrever nota no CRM dele, e é ela
// que mandamos aqui. Conta que não tem a ferramenta declarada não é conta que
// disse "não": aí a nota sai.
func (s *Servidor) notaLiberadaNoAgente(ctx context.Context, contaID uuid.UUID) bool {
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return true
	}
	for _, t := range ferramentasDoAgente(agente.Tools) {
		if t.Name == "registrar_nota" {
			return t.Enabled
		}
	}
	return true
}

// notaJaEstaNoCard diz se a nota que iríamos escrever já está lá.
//
// Compara o texto normalizado: o resumo de uma conversa que não mudou produz o
// mesmo texto, e escrever de novo só polui o histórico. Resumo diferente (a
// conversa andou) NÃO é duplicata e entra normalmente.
//
// Na dúvida — se não der para ler as notas — assume que já está e NÃO escreve:
// entre repetir e faltar, repetir é o que o operador vê e reclama.
func (s *Servidor) notaJaEstaNoCard(ctx context.Context, kc account.KommoClient, alvo int64, texto string) bool {
	notas, err := kc.NotasDoLead(ctx, alvo, 50)
	if err != nil {
		s.log.WarnContext(ctx, "não consegui ler as notas do card; não escrevo para não duplicar",
			"lead", alvo, "err", err)
		return true
	}
	alvoNorm := normalizarProva(texto)
	for _, n := range notas {
		if normalizarProva(n) == alvoNorm {
			return true
		}
	}
	return false
}

// temSubstancia diz se há o que anotar. Resumo sem intenção e sem lista nenhuma
// produziria uma nota com o cabeçalho e mais nada.
func temSubstancia(r resumoIA) bool {
	return strings.TrimSpace(r.Intent) != "" ||
		len(naoVazias(r.Objections)) > 0 ||
		len(naoVazias(r.NextSteps)) > 0 ||
		len(naoVazias(r.AuditNotes)) > 0
}

// notaDoResumo formata o resumo para leitura humana no histórico do card.
//
// Sem markdown: o Kommo mostra a nota como texto puro, e asteriscos soltos só
// poluiriam. A ordem é a da leitura de quem vai atender — o que o lead quer,
// o que travou, o que fazer agora.
func notaDoResumo(r resumoIA) string {
	var b strings.Builder
	b.WriteString("Resumo do atendimento (IA)\n")
	if s := strings.TrimSpace(r.Intent); s != "" {
		b.WriteString("\nIntenção: " + s + "\n")
	}
	secao := func(titulo string, itens []string) {
		itens = naoVazias(itens)
		if len(itens) == 0 {
			return
		}
		b.WriteString("\n" + titulo + ":\n")
		for _, i := range itens {
			b.WriteString("- " + i + "\n")
		}
	}
	secao("Objeções", r.Objections)
	secao("Próximos passos", r.NextSteps)
	secao("Pontos de atenção da auditoria", r.AuditNotes)
	return strings.TrimSpace(b.String())
}

// ReauditSummaries reavalia os resumos do período contra as diretrizes atuais.
func (s *Servidor) ReauditSummaries(ctx context.Context, req gen.ReauditSummariesRequestObject) (gen.ReauditSummariesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	r, err := s.Reauditar(ctx, req.AccountID, req.Body)
	if err != nil {
		return nil, err
	}
	return gen.ReauditSummaries202JSONResponse(r), nil
}

// Reauditar é o núcleo da reauditoria em lote. Reusado pelo worker (resumo:reauditar).
func (s *Servidor) Reauditar(ctx context.Context, contaID uuid.UUID, filtro *gen.ReauditRequest) (gen.ReauditResponse, error) {
	rota, err := s.iaDaConta(ctx, contaID)
	if err != nil {
		return gen.ReauditResponse{}, err
	}
	diretrizes, _ := s.q().BuscarDiretrizesV1(ctx, contaID)

	desde, ate, filtrarDesde, filtrarAte := periodoReaudit(filtro)
	if !filtrarDesde && !filtrarAte {
		// Sem período o lote pegava até 500 resumos — 500 chamadas de IA num
		// clique. O default honesto é a última semana; período maior é escolha
		// explícita de quem chama.
		desde, filtrarDesde = pgTimestamptz(time.Now().AddDate(0, 0, -7)), true
	}
	resumos, err := s.q().ListarResumosDoPeriodoV1(ctx, dbv1.ListarResumosDoPeriodoV1Params{
		AccountID: contaID, FiltrarDesde: filtrarDesde, Desde: desde, FiltrarAte: filtrarAte, Ate: ate,
	})
	if err != nil {
		return gen.ReauditResponse{}, transport.Interno(err)
	}

	var soStatus map[string]bool
	if filtro != nil && len(filtro.OnlyStatus) > 0 {
		soStatus = map[string]bool{}
		for _, st := range filtro.OnlyStatus {
			soStatus[string(st)] = true
		}
	}

	var reaudit, alertas, violacoes int
	for _, r := range resumos {
		if soStatus != nil && !soStatus[string(auditStatusDoContrato(r.AuditStatus))] {
			continue
		}
		var res struct {
			AuditStatus string   `json:"audit_status"`
			AuditNotes  []string `json:"audit_notes"`
		}
		if err := s.pedirJSON(ctx, rota, promptSistemaAuditoria(diretrizes), resumoParaTexto(r), 300, "reauditoria", &res); err != nil {
			continue // um resumo que falha não aborta o lote
		}
		status := auditStatusDoContrato(res.AuditStatus)
		if err := s.q().AtualizarAuditoriaResumoV1(ctx, dbv1.AtualizarAuditoriaResumoV1Params{
			ID: r.ID, AccountID: contaID, AuditStatus: string(status), AuditNotes: strings.Join(res.AuditNotes, "\n"),
		}); err != nil {
			continue
		}
		reaudit++
		switch status {
		case gen.AuditStatusAlerta:
			alertas++
		case gen.AuditStatusViolacao:
			violacoes++
		}
	}

	return gen.ReauditResponse{Reaudited: reaudit, Alerts: alertas, Breaches: violacoes}, nil
}

// RunDigest agrega os números do dia, pede à OpenAI o relatório e o guarda.
func (s *Servidor) RunDigest(ctx context.Context, req gen.RunDigestRequestObject) (gen.RunDigestResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	dryRun := req.Body != nil && req.Body.DryRun != nil && *req.Body.DryRun
	d, err := s.RodarDigest(ctx, req.AccountID, dryRun)
	if err != nil {
		return nil, err
	}
	return gen.RunDigest200JSONResponse(d), nil
}

// RodarDigest é o núcleo do digest. Sem dry_run e com WhatsApp conectado, envia
// aos destinatários. Reusado pelo worker (digest:enviar).
func (s *Servidor) RodarDigest(ctx context.Context, contaID uuid.UUID, dryRun bool) (gen.DigestRunResponse, error) {
	rota, err := s.iaDaConta(ctx, contaID)
	if err != nil {
		return gen.DigestRunResponse{}, err
	}

	m, _ := s.q().MetricasOverviewV1(ctx, dbv1.MetricasOverviewV1Params{AccountID: contaID, Dias: 1})
	cfg, _ := s.q().BuscarDigestConfigV1(ctx, contaID)

	numeros := fmt.Sprintf(
		"Conversas: %d\nMensagens: %d\nRespostas da IA: %d\nHandoffs: %d\nResumos: %d\nAlertas de auditoria: %d\nViolações: %d",
		m.Conversas, m.Mensagens, m.RespostasIa, m.Handoffs, m.Resumos, m.Alertas, m.Violacoes)

	relatorio, err := s.pedirTexto(ctx, rota, promptSistemaDigest(cfg.ReportInstruction, secoesParaPrompt(cfg.ReportSections)), numeros, 900, "digest")
	if err != nil {
		return gen.DigestRunResponse{}, transport.Interno(err)
	}
	_ = s.q().SalvarRelatorioDigestV1(ctx, dbv1.SalvarRelatorioDigestV1Params{AccountID: contaID, LastReport: relatorio})

	destinatarios, _ := s.q().ListarDigestRecipientsV1(ctx, contaID)

	enviados := 0
	if !dryRun && len(destinatarios) > 0 {
		if creds, err := s.credenciaisWhatsApp(ctx, contaID); err == nil {
			for _, d := range destinatarios {
				if d.Phone == "" {
					continue
				}
				if _, err := s.whatsapp.EnviarTexto(ctx, creds, d.Phone, relatorio, uuid.NewString()); err == nil {
					enviados++
				}
			}
		}
	}

	agora := time.Now()
	return gen.DigestRunResponse{
		Report: relatorio, Recipients: len(destinatarios), Sent: enviados, GeneratedAt: &agora,
	}, nil
}

// ------------------------------------------------ varreduras de plataforma

// RodarDigestDeTodasAsContas roda o digest de cada conta cuja hora configurada
// bate com o instante agora. É o que o worker chama no cron de hora em hora.
//
// Cross-tenant de propósito (job de plataforma): lê a lista de contas inteira.
// A idempotência aqui é limitada pela cadência — o schema v1 não tem coluna de
// "último envio" para gravar, e não a criamos; o cron de hora em hora é a trava.
func (s *Servidor) RodarDigestDeTodasAsContas(ctx context.Context, agora time.Time) (rodados int, err error) {
	contas, err := s.q().ListarTodasAsContasV1(ctx)
	if err != nil {
		return 0, err
	}
	for _, c := range contas {
		cfg, e := s.q().BuscarDigestConfigV1(ctx, c.ID)
		if e != nil || !cfg.Enabled {
			continue
		}
		h, ok := horaDoDia(cfg.Hour)
		if !ok || agora.In(s.localDaConta(ctx, c.ID)).Hour() != h {
			continue
		}
		if _, e := s.RodarDigest(ctx, c.ID, false); e != nil {
			s.log.WarnContext(ctx, "digest da conta falhou", "conta", c.ID, "err", e)
			continue
		}
		rodados++
	}
	return rodados, nil
}

// ---------------------------------------------------------------- auxiliares

// iaDaConta devolve a rota dos trabalhos mecânicos da conta — o provedor que
// ela escolheu para o agente, no modelo pequeno dele. Sem chave, orienta
// configurar — não 500.
func (s *Servidor) iaDaConta(ctx context.Context, contaID uuid.UUID) (rotaIA, error) {
	// Relatórios são extração/classificação — trabalho mecânico que o modelo
	// pequeno resolve igual. O modelo configurado no agente é o CONVERSACIONAL
	// (gpt-4o/4.1, 15–30× o preço) e usá-lo aqui era o grande multiplicador do
	// custo dos resumos: cada resumo/auditoria/digest saía no preço de uma
	// conversa premium. Ver modeloDaTarefa.
	rota, e := s.rotaDaConta(ctx, contaID, tarefaMecanica)
	if errors.Is(e, agent.ErrSemChave) {
		return rota, transport.BadRequest(rota.orientacaoSemChave())
	}
	if e != nil {
		return rota, transport.Interno(e)
	}
	return rota, nil
}

// modeloDeTarefas é o modelo dos trabalhos mecânicos (resumo, auditoria,
// digest) na OpenAI — deliberadamente fixo no pequeno.
const modeloDeTarefas = "gpt-4o-mini"

// localDaConta devolve o fuso do agente da conta; UTC se não houver.
func (s *Servidor) localDaConta(ctx context.Context, contaID uuid.UUID) *time.Location {
	if a, err := s.q().BuscarAgenteV1(ctx, contaID); err == nil && a.Timezone != "" {
		if tz, err := time.LoadLocation(a.Timezone); err == nil {
			return tz
		}
	}
	return time.UTC
}

// pedirTexto roda um turno de chat e devolve o texto.
func (s *Servidor) pedirTexto(ctx context.Context, rota rotaIA, sistema, usuario string, maxTokens int, tarefa string) (string, error) {
	resp, err := s.chatDireto(ctx, rota, 0.3, maxTokens, []chatMsg{
		{Role: "system", Content: sistema},
		{Role: "user", Content: usuario},
	})
	if err != nil {
		return "", err
	}
	// O uso vai para o log SEMPRE: custo invisível é custo que surpreende. É a
	// contabilidade mínima até a tabela ai_usage entrar (lacuna 8).
	s.log.InfoContext(ctx, "uso de IA",
		"tarefa", tarefa, "modelo", rota.Modelo, "provedor", rota.Provedor,
		"tokens_in", resp.tokensIn, "tokens_out", resp.tokensOut)
	return resp.reply, nil
}

// pedirJSON roda um turno pedindo JSON e o decodifica, tolerando cercas de
// markdown que alguns modelos insistem em colocar.
func (s *Servidor) pedirJSON(ctx context.Context, rota rotaIA, sistema, usuario string, maxTokens int, tarefa string, destino any) error {
	texto, err := s.pedirTexto(ctx, rota, sistema+"\n\nResponda SOMENTE com JSON válido, sem texto fora dele.", usuario, maxTokens, tarefa)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(limparJSON(texto)), destino)
}

func limparJSON(t string) string {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	return strings.TrimSpace(t)
}

// horaDoDia lê a hora de um "HH" ou "HH:MM"; devolve ok=false se não bater.
func horaDoDia(s string) (int, bool) {
	var h, m int
	if n, _ := fmt.Sscanf(strings.TrimSpace(s), "%d:%d", &h, &m); n >= 1 && h >= 0 && h <= 23 {
		return h, true
	}
	return 0, false
}

func promptSistemaResumo(diretrizes string) string {
	base := "Você resume conversas de atendimento por WhatsApp para o time de vendas. " +
		"Devolva JSON com as chaves: intent (string, a intenção do lead), objections (array de strings), " +
		"next_steps (array de strings), sentiment (pos, neu ou neg), audit_status (ok, alerta ou violacao) " +
		"e audit_notes (array de strings apontando desvios)."
	if strings.TrimSpace(diretrizes) != "" {
		base += "\n\nAudite a atuação da IA contra estas diretrizes da conta:\n" + diretrizes
	}
	return base
}

func promptSistemaAuditoria(diretrizes string) string {
	base := "Você audita um resumo de atendimento. Devolva JSON com audit_status (ok, alerta ou violacao) " +
		"e audit_notes (array de strings com os desvios encontrados)."
	if strings.TrimSpace(diretrizes) != "" {
		base += "\n\nDiretrizes da conta:\n" + diretrizes
	}
	return base
}

func promptSistemaDigest(instrucao, secoes string) string {
	// O reforço de formato é deliberado: o gestor lê isto no painel/WhatsApp.
	// Antes as seções iam para o prompt como o jsonb cru ({"numeros":true,…}) e o
	// modelo devolvia JSON — texto ilegível para uma pessoa.
	base := "Você escreve o resumo diário da operação de atendimento para o gestor, em português, " +
		"curto e direto, a partir dos números fornecidos. Sem inventar dados além dos números. " +
		"Escreva um TEXTO para uma pessoa ler: frases curtas, títulos de seção em linha própria (texto simples, " +
		"SEM marcação como ** ou #) e itens com \"- \" quando ajudar. " +
		"NUNCA responda em JSON; não use chaves {}, colchetes [] nem pares no formato \"campo\": valor."
	if strings.TrimSpace(secoes) != "" {
		// As seções que o gestor ligou no painel estruturam o relatório — sem
		// isto os botões da tela eram decorativos.
		base += "\n\nEstruture o relatório com estas seções, nesta ordem, cada uma como um título curto seguido do texto: " + secoes + "."
	}
	if strings.TrimSpace(instrucao) != "" {
		base += "\n\nInstrução do gestor:\n" + instrucao
	}
	return base
}

// rotulosDeSecao traduz as chaves do digest para rótulos legíveis. É o que vai
// no prompt — a chave é em inglês/minúscula (contrato), não serve de título.
var rotulosDeSecao = map[gen.DigestSection]string{
	gen.DigestSectionNumeros:    "Números do dia",
	gen.DigestSectionSentimento: "Sentimento dos atendimentos",
	gen.DigestSectionAuditoria:  "Auditoria e conformidade",
	gen.DigestSectionDestaques:  "Destaques",
	gen.DigestSectionProblemas:  "Problemas e alertas",
}

// secoesParaPrompt transforma o jsonb de seções (report_sections) na lista
// legível que estrutura o relatório — nunca o JSON cru, que fazia o modelo
// espelhar JSON na resposta.
func secoesParaPrompt(raw string) string {
	nomes := make([]string, 0, 5)
	for _, s := range secoesDoDigest([]byte(raw)) {
		if r, ok := rotulosDeSecao[s]; ok {
			nomes = append(nomes, r)
		}
	}
	return strings.Join(nomes, ", ")
}

func transcricaoDaConversa(msgs []dbv1.Message) string {
	var b strings.Builder
	// As mensagens vêm da mais nova para a mais velha; inverte para ordem
	// cronológica, que é como a IA lê melhor.
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		quem := "Lead"
		if m.Author == "ai" || m.Author == "human" {
			quem = "Atendimento"
		}
		// Áudio entra pela transcrição — o corpo vem vazio. Sem este fallback, o
		// resumo de uma conversa falada saía com linhas em branco e o modelo
		// concluía o que quisesse; o turno do agente já lia assim.
		texto := strings.TrimSpace(m.Body)
		if texto == "" {
			texto = strings.TrimSpace(m.Transcription)
		}
		if texto == "" {
			continue // mídia sem texto nem transcrição não diz nada ao resumo
		}
		texto = encurtar(texto, 600)
		b.WriteString(quem)
		b.WriteString(": ")
		b.WriteString(texto)
		b.WriteString("\n")
	}
	return b.String()
}

// linhaDoResumo traduz o que o modelo devolveu na linha de summaries. Os campos
// do v1 são TEXTO, então as listas viram uma por linha; sentimento e status de
// auditoria passam pelos tradutores do contrato, que normalizam o que o modelo
// escreveu ("positivo", "POS") e caem num padrão seguro quando vem lixo.
func linhaDoResumo(contaID uuid.UUID, conv dbv1.Conversation, r resumoIA) dbv1.InserirResumoV1Params {
	return dbv1.InserirResumoV1Params{
		AccountID: contaID, ConversationID: pgUUID(conv.ID), LeadLabel: conv.Name,
		Intent:      strings.TrimSpace(r.Intent),
		Objections:  strings.Join(naoVazias(r.Objections), "\n"),
		NextSteps:   strings.Join(naoVazias(r.NextSteps), "\n"),
		Sentiment:   string(sentimentoDoContrato(r.Sentiment)),
		Via:         string(gen.SummaryViaManual),
		AuditStatus: string(auditStatusDoContrato(r.AuditStatus)),
		AuditNotes:  strings.Join(naoVazias(r.AuditNotes), "\n"),
	}
}

// naoVazias tira os itens em branco que o modelo às vezes inventa numa lista —
// eles viravam linhas vazias no meio do texto exibido na tela de Resumos.
func naoVazias(itens []string) []string {
	out := make([]string, 0, len(itens))
	for _, i := range itens {
		if s := strings.TrimSpace(i); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// encurtar corta a fala em `limite` CARACTERES, não bytes: cortar por byte no
// meio de um acento produz texto inválido, que o modelo recebe como lixo.
// Mensagem gigante (contrato colado) não melhora o resumo, só encarece o prompt.
func encurtar(s string, limite int) string {
	runas := []rune(s)
	if len(runas) <= limite {
		return s
	}
	return string(runas[:limite]) + "…"
}

func resumoParaTexto(r dbv1.Summary) string {
	return fmt.Sprintf("Lead: %s\nIntenção: %s\nObjeções: %s\nPróximos passos: %s\nSentimento: %s",
		r.LeadLabel, r.Intent, r.Objections, r.NextSteps, r.Sentiment)
}

func periodoReaudit(body *gen.ReauditRequest) (desde, ate pgtype.Timestamptz, filtrarDesde, filtrarAte bool) {
	if body == nil {
		return desde, ate, false, false
	}
	if body.From != nil {
		desde, filtrarDesde = pgTimestamptz(body.From.Time), true
	}
	if body.To != nil {
		// O fim é inclusivo por dia: soma 24h para pegar o dia inteiro do "to".
		ate, filtrarAte = pgTimestamptz(body.To.Add(24*time.Hour)), true
	}
	return desde, ate, filtrarDesde, filtrarAte
}

// paraSummaryV1 mapeia a linha do schema v1 para o contrato (mesma tradução do
// texto multilinha em arrays da tela de Resumos).
func paraSummaryV1(r dbv1.Summary) gen.Summary {
	sm := gen.Summary{
		ID:             r.ID,
		ConversationID: uuidDe(r.ConversationID),
		Sentiment:      sentimentoDoContrato(r.Sentiment),
		AuditStatus:    auditStatusDoContrato(r.AuditStatus),
		CreatedAt:      quandoContrato(r.CreatedAt),
		Objections:     linhasNaoVazias(r.Objections),
		NextSteps:      linhasNaoVazias(r.NextSteps),
		AuditNotes:     linhasNaoVazias(r.AuditNotes),
	}
	if r.LeadLabel != "" {
		ll := r.LeadLabel
		sm.LeadLabel = &ll
	}
	if r.Intent != "" {
		it := r.Intent
		sm.Intent = &it
	}
	return sm
}
