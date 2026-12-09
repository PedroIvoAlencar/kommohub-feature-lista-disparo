package handlers

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// Execução da importação de planilha.
//
// Roda em segundo plano, em lotes de 100 linhas, cada lote numa transação que
// escreve os leads E marca as linhas — se cair no meio, as linhas continuam
// pendentes e rodam de novo, e a escrita é idempotente (o lead existente é
// achado pelo telefone). Quem processa é quem segura o lease: a goroutine que
// o execute dispara pega na hora; se o processo morrer (deploy), o tick retoma
// quando o lease vence.
//
// A importação NÃO fala com ninguém: cria o lead e espera ele escrever. Até lá
// ele fica fora de toda automação por tempo (imported_leads.first_contact_at).

const (
	loteDaImportacao      = 100
	prazoDaImportacao     = 10 * time.Minute
	prazoDaRetomadaNoTick = 90 * time.Second
)

func (s *Servidor) ExecuteLeadImport(ctx context.Context, req gen.ExecuteLeadImportRequestObject) (gen.ExecuteLeadImportResponseObject, error) {
	if _, err := s.autorizarImportacao(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.PlanHash == "" {
		return nil, transport.BadRequest("Informe o plan_hash da prévia revisada.")
	}
	imp, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID)
	if err != nil {
		return nil, err
	}
	if imp.Status != "validated" {
		return nil, transport.Conflict("importacao_nao_revisada",
			"Revise a prévia antes de executar: confirme o mapeamento das colunas.")
	}
	iniciada, err := s.q().IniciarImportacaoV1(ctx, dbv1.IniciarImportacaoV1Params{
		ID: imp.ID, AccountID: req.AccountID, PlanHash: req.Body.PlanHash,
	})
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, transport.Conflict("plano_mudou",
			"O arquivo, o mapeamento ou as opções mudaram desde a prévia. Revise a prévia de novo.")
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		return nil, transport.Conflict("importacao_em_execucao",
			"Já há uma importação rodando nesta conta. Espere ela terminar ou cancele.")
	case err != nil:
		return nil, transport.Interno(err)
	}
	s.agendarImportacao(req.AccountID, imp.ID)
	return gen.ExecuteLeadImport202JSONResponse(paraImportacaoDoContrato(iniciada)), nil
}

func (s *Servidor) CancelLeadImport(ctx context.Context, req gen.CancelLeadImportRequestObject) (gen.CancelLeadImportResponseObject, error) {
	if _, err := s.autorizarImportacao(ctx, req.AccountID); err != nil {
		return nil, err
	}
	imp, err := s.q().CancelarImportacaoV1(ctx, dbv1.CancelarImportacaoV1Params{ID: req.ImportID, AccountID: req.AccountID})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID); err != nil {
			return nil, err
		}
		return nil, transport.Conflict("importacao_fechada", "Esta importação já terminou.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	s.publicarImportacao(ctx, req.AccountID, imp.ID)
	return gen.CancelLeadImport200JSONResponse(paraImportacaoDoContrato(imp)), nil
}

func (s *Servidor) ListLeadImportRows(ctx context.Context, req gen.ListLeadImportRowsRequestObject) (gen.ListLeadImportRowsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if _, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID); err != nil {
		return nil, err
	}
	pagina, porPagina := paginacao(req.Params.Page, req.Params.PerPage)
	status := ""
	if req.Params.Status != nil {
		status = string(*req.Params.Status)
	}
	linhas, err := s.q().ListarLinhasImportacaoPorStatusV1(ctx, dbv1.ListarLinhasImportacaoPorStatusV1Params{
		ImportID: req.ImportID, AccountID: req.AccountID, Status: status,
		Lim: i32(porPagina), Deslocamento: i32((pagina - 1) * porPagina),
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	total, err := s.q().ContarLinhasImportacaoPorStatusV1(ctx, dbv1.ContarLinhasImportacaoPorStatusV1Params{
		ImportID: req.ImportID, AccountID: req.AccountID, Status: status,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.ImportRow, 0, len(linhas))
	for _, l := range linhas {
		item := gen.ImportRow{Line: int(l.LineNo), Status: gen.ImportRowStatus(l.Status), Phone: l.Phone, Problems: []gen.ImportProblem{}}
		_ = json.Unmarshal(l.Problems, &item.Problems)
		if l.ConversationID.Valid {
			id := uuid.UUID(l.ConversationID.Bytes)
			item.ConversationID = &id
		}
		itens = append(itens, item)
	}
	var out gen.ImportRowPage
	out.Items = itens
	out.Total = total
	out.Page = pagina
	out.PerPage = porPagina
	out.HasNext = pagina*porPagina < int(total)
	return gen.ListLeadImportRows200JSONResponse(out), nil
}

// GetLeadImportReport devolve o arquivo original com duas colunas a mais — o
// que aconteceu e o problema —, no MESMO delimitador, para abrir no Excel,
// corrigir e importar de novo só o que falhou.
func (s *Servidor) GetLeadImportReport(ctx context.Context, req gen.GetLeadImportReportRequestObject) (gen.GetLeadImportReportResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	imp, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID)
	if err != nil {
		return nil, err
	}
	linhas, err := s.q().RelatorioImportacaoV1(ctx, dbv1.RelatorioImportacaoV1Params{ImportID: imp.ID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	var colunas []gen.ImportColumn
	_ = json.Unmarshal(imp.Columns, &colunas)
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM: o Excel só lê acento em UTF-8 com ele
	w := csv.NewWriter(&buf)
	if imp.Delimiter != "" {
		w.Comma = []rune(imp.Delimiter)[0]
	}
	cab := []string{"Linha"}
	for _, c := range colunas {
		cab = append(cab, c.Header)
	}
	cab = append(cab, "Resultado", "Problema")
	_ = w.Write(cab)
	for _, l := range linhas {
		var cel []string
		_ = json.Unmarshal(l.Cells, &cel)
		var probs []gen.ImportProblem
		_ = json.Unmarshal(l.Problems, &probs)
		msgs := make([]string, 0, len(probs))
		for _, p := range probs {
			msgs = append(msgs, p.Message)
		}
		linha := append([]string{fmt.Sprint(l.LineNo)}, cel...)
		linha = append(linha, resultadoDaLinha(l.Status), strings.Join(msgs, " | "))
		_ = w.Write(linha)
	}
	w.Flush()
	return gen.GetLeadImportReport200TextCsvResponse{Body: &buf, ContentLength: int64(buf.Len())}, nil
}

func resultadoDaLinha(status string) string {
	switch status {
	case "created":
		return "Criado"
	case "updated":
		return "Atualizado"
	case "skipped":
		return "Pulado"
	case "error":
		return "Não importado"
	default:
		return "Pendente"
	}
}

// ---- motor ----

// agendarImportacao roda a importação fora do request: a resposta volta na
// hora, e o trabalho segue com vida própria (o ctx do request morre com ele).
//
//nolint:contextcheck // vida própria além da requisição — ver comentário acima
func (s *Servidor) agendarImportacao(contaID, importID uuid.UUID) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.log.Error("a importação de planilha entrou em pânico; o tick retoma quando o lease vencer",
					"conta", contaID, "importacao", importID, "panico", r)
			}
		}()
		ctx, cancelar := context.WithTimeout(context.Background(), prazoDaImportacao)
		defer cancelar()
		if err := s.rodarImportacao(ctx, contaID, importID, time.Now().Add(prazoDaImportacao-30*time.Second)); err != nil {
			s.log.WarnContext(ctx, "importação de planilha parou com erro; o tick retoma", "conta", contaID, "importacao", importID, "err", err)
		}
	}()
}

// RetomarImportacoesDeTodasAsContas é o passo do tick: pega as importações
// rodando que ninguém segura (processo morreu no meio) e anda com elas até o
// prazo. Cross-tenant de propósito.
func (s *Servidor) RetomarImportacoesDeTodasAsContas(ctx context.Context) (int, error) {
	pendentes, err := s.q().ListarImportacoesParaRetomarV1(ctx)
	if err != nil {
		return 0, err
	}
	prazo := time.Now().Add(prazoDaRetomadaNoTick)
	for _, p := range pendentes {
		if time.Now().After(prazo) {
			break
		}
		if err := s.rodarImportacao(ctx, p.AccountID, p.ID, prazo); err != nil {
			s.log.WarnContext(ctx, "retomada de importação falhou", "conta", p.AccountID, "importacao", p.ID, "err", err)
		}
	}
	return len(pendentes), nil
}

// FaxinaDasImportacoes é o passo de limpeza do tick: expira o que ficou
// esquecido em rascunho e tira a planilha original das importações que
// terminaram há mais de 30 dias. Cross-tenant de propósito.
func (s *Servidor) FaxinaDasImportacoes(ctx context.Context) (expiradas, linhasLimpas int, err error) {
	q := s.q()
	exp, err := q.ExpirarImportacoesAbandonadasV1(ctx)
	if err != nil {
		return 0, 0, err
	}
	limpas, err := q.LimparPlanilhasAntigasV1(ctx)
	if err != nil {
		return int(exp.Importacoes), 0, err
	}
	return int(exp.Importacoes), int(limpas), nil
}

// contadoresDoLote é o que um lote fez.
type contadoresDoLote struct{ processadas, criadas, atualizadas, puladas, falhas int }

// rodarImportacao processa lotes até acabar, ser cancelada ou chegar ao prazo.
// Chegando ao prazo, solta o lease para outro processo continuar.
func (s *Servidor) rodarImportacao(ctx context.Context, contaID, importID uuid.UUID, prazo time.Time) error {
	q := s.q()
	imp, err := q.ReivindicarImportacaoV1(ctx, dbv1.ReivindicarImportacaoV1Params{ID: importID, AccountID: contaID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // outro processo segura, ou já não está rodando
	}
	if err != nil {
		return err
	}
	var mapeamento []gen.ImportColumnMapping
	var opcoes gen.ImportOptions
	var colunas []gen.ImportColumn
	_ = json.Unmarshal(imp.Mapping, &mapeamento)
	_ = json.Unmarshal(imp.Options, &opcoes)
	_ = json.Unmarshal(imp.Columns, &colunas)

	cat, err := s.catalogoDaImportacao(ctx, contaID)
	if err != nil {
		return err
	}
	mapa, errMapa := resolverMapeamento(mapeamento, opcoes, len(colunas), cat)
	if errMapa != nil {
		// O catálogo mudou entre a prévia e a execução (campo ou etapa apagados).
		// É um desfecho da importação, não um erro do processo: ela vira
		// `failed` com o motivo, e o tick não deve tentar de novo.
		if err := q.FalharImportacaoV1(ctx, dbv1.FalharImportacaoV1Params{ID: importID, AccountID: contaID,
			Motivo: "A conta mudou depois da prévia: " + errMapa.Error() + ". Revise e importe de novo."}); err != nil {
			return err
		}
		s.publicarImportacao(ctx, contaID, importID)
		return nil
	}
	_, errKommo := s.clienteKommo(ctx, contaID)
	temKommo := errKommo == nil

	for {
		linhas, err := q.ProximasLinhasPendentesV1(ctx, dbv1.ProximasLinhasPendentesV1Params{
			ImportID: importID, AccountID: contaID, Lim: loteDaImportacao,
		})
		if err != nil {
			return err
		}
		if len(linhas) == 0 {
			if _, err := q.ConcluirImportacaoV1(ctx, dbv1.ConcluirImportacaoV1Params{ID: importID, AccountID: contaID}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			s.publicarImportacao(ctx, contaID, importID)
			s.log.InfoContext(ctx, "importação de planilha concluída", "conta", contaID, "importacao", importID)
			return nil
		}
		// Cancelada entre um lote e outro: para aqui.
		if atual, err := q.BuscarImportacaoV1(ctx, dbv1.BuscarImportacaoV1Params{ID: importID, AccountID: contaID}); err != nil || atual.Status != "running" {
			return err
		}

		var soma contadoresDoLote
		err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
			// Todo lead que o lote cria ou muda de etapa entra no histórico
			// como da importação.
			qLote := dbv1.New(tx)
			if err := movidoPelaImportacao.marcar(ctx, qLote); err != nil {
				return err
			}
			var errLote error
			soma, errLote = s.processarLoteDaImportacao(ctx, qLote, contaID, importID, linhas, mapa, cat, opcoes, temKommo)
			return errLote
		})
		if err != nil {
			return fmt.Errorf("lote da importação: %w", err)
		}
		if err := q.SomarContadoresImportacaoV1(ctx, dbv1.SomarContadoresImportacaoV1Params{
			ID: importID, AccountID: contaID,
			Processed: i32(soma.processadas), Created: i32(soma.criadas), Updated: i32(soma.atualizadas),
			Skipped: i32(soma.puladas), Failed: i32(soma.falhas),
		}); err != nil {
			return err
		}
		_, _ = q.RenovarLeaseImportacaoV1(ctx, dbv1.RenovarLeaseImportacaoV1Params{ID: importID, AccountID: contaID})
		s.publicarImportacao(ctx, contaID, importID)

		if time.Now().After(prazo) {
			// Solta o lease: o próximo tick continua de onde parou.
			_, _ = s.pool.Exec(ctx, `UPDATE lead_imports SET lease_until = now() WHERE id = $1 AND status = 'running'`, importID)
			return nil
		}
	}
}

// processarLoteDaImportacao escreve os leads de um lote e fecha cada linha, na
// transação de quem chama.
func (s *Servidor) processarLoteDaImportacao(
	ctx context.Context, q *dbv1.Queries, contaID, importID uuid.UUID,
	linhas []dbv1.ProximasLinhasPendentesV1Row, mapa mapeamentoResolvido,
	cat catalogoDaImportacao, opcoes gen.ImportOptions, temKommo bool,
) (contadoresDoLote, error) {
	var soma contadoresDoLote
	aoResponder := opcoes.OnReply != nil && *opcoes.OnReply == "team"
	for _, l := range linhas {
		var cel []string
		_ = json.Unmarshal(l.Cells, &cel)
		li := interpretarLinha(cel, int(l.LineNo), mapa, cat)
		soma.processadas++

		status := "error"
		var conversa *uuid.UUID
		aplicado := map[string]any{}

		switch {
		case li.Invalida:
			soma.falhas++
		case li.DaCasa:
			status = "skipped"
			soma.puladas++
		default:
			if err := q.TravarChaveConversaV1(ctx, contaID.String()+":"+li.Chave); err != nil {
				return soma, err
			}
			existente, err := buscarConversaPorTelefone(ctx, q, contaID, li.Telefone)
			switch {
			case err == nil:
				probs, err := s.atualizarLeadImportado(ctx, q, contaID, existente, li, cat, opcoes, aplicado)
				if err != nil {
					return soma, err
				}
				li.Problemas = append(li.Problemas, probs...)
				id := existente.ID
				conversa, status = &id, "updated"
				soma.atualizadas++
			case errors.Is(err, pgx.ErrNoRows):
				nova, err := s.criarLeadImportado(ctx, q, contaID, importID, li, mapa, cat, opcoes, aoResponder, temKommo, aplicado)
				if err != nil {
					return soma, err
				}
				conversa, status = &nova, "created"
				soma.criadas++
			default:
				return soma, err
			}
		}

		problemas := li.Problemas
		if problemas == nil {
			problemas = []gen.ImportProblem{}
		}
		if err := q.MarcarLinhaImportacaoV1(ctx, dbv1.MarcarLinhaImportacaoV1Params{
			ImportID: importID, LineNo: l.LineNo, AccountID: contaID,
			Status: status, Phone: li.Telefone, ConversationID: pgUUIDPtr(conversa),
			Problems: jsonDe(problemas), Applied: jsonDe(aplicado),
		}); err != nil {
			return soma, err
		}
	}
	return soma, nil
}

// criarLeadImportado cria a conversa (o lead), marca a origem e grava os
// campos. Sem etapa na planilha, cai na padrão da importação; sem padrão, na
// entrada do primeiro funil — a mesma regra de quem chega pelo WhatsApp.
func (s *Servidor) criarLeadImportado(
	ctx context.Context, q *dbv1.Queries, contaID, importID uuid.UUID, li linhaInterpretada,
	mapa mapeamentoResolvido, cat catalogoDaImportacao, opcoes gen.ImportOptions,
	equipeResponde, temKommo bool, aplicado map[string]any,
) (uuid.UUID, error) {
	etapa := li.Etapa
	if etapa == nil {
		etapa = mapa.etapaPadrao
	}
	funil, nomeEtapa := "", ""
	if etapa != nil {
		funil, nomeEtapa = nomeDoFunil(cat, etapa.PipelineID), etapa.Name
	} else if primeira, err := q.PrimeiraEtapaDaContaV1(ctx, contaID); err == nil {
		funil, nomeEtapa = primeira.Funil, primeira.Etapa
	}
	nome := li.Nome
	if nome == "" {
		nome = li.Telefone
	}
	conv, err := q.CriarConversaImportadaV1(ctx, dbv1.CriarConversaImportadaV1Params{
		AccountID: contaID, Name: nome, Phone: li.Telefone,
		Funnel: funil, Stage: nomeEtapa, Human: equipeResponde,
		AssigneeUserID: pgUUIDPtr(li.Responsavel),
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("criando o lead da linha %d: %w", li.Linha, err)
	}
	statusDoCard := "no_kommo"
	if temKommo {
		statusDoCard = "pending"
	}
	if err := q.InserirLeadImportadoV1(ctx, dbv1.InserirLeadImportadoV1Params{
		ConversationID: conv.ID, AccountID: contaID, ImportID: pgUUID(importID),
		LineNo: i32Ptr(li.Linha), CardStatus: statusDoCard, Origin: "import",
	}); err != nil {
		return uuid.Nil, err
	}
	if opcoes.WhatsappNumberID != nil {
		if err := q.VincularConversaAInstanciaV1(ctx, dbv1.VincularConversaAInstanciaV1Params{
			ConversationID: conv.ID, InstanceID: *opcoes.WhatsappNumberID,
		}); err != nil {
			return uuid.Nil, err
		}
	}
	if err := gravarCamposImportados(ctx, q, contaID, conv.ID, li.Campos); err != nil {
		return uuid.Nil, err
	}
	aplicado["name"] = nome
	aplicado["stage"] = nomeEtapa
	aplicado["pipeline"] = funil
	if li.Responsavel != nil {
		aplicado["assignee"] = li.Responsavel.String()
	}
	aplicado["fields"] = li.Campos
	if err := autorizarPelaPlanilha(ctx, q, contaID, conv.ID, opcoes, aplicado); err != nil {
		return uuid.Nil, err
	}
	return conv.ID, nil
}

// atualizarLeadImportado sobrescreve com o que a linha TEM: célula vazia não
// apaga nada. Lead com card no Kommo muda só nome e responsável — etapa e
// campos são do Kommo, e o próximo aviso dele desfaria o que a planilha
// escrevesse aqui.
func (s *Servidor) atualizarLeadImportado(
	ctx context.Context, q *dbv1.Queries, contaID uuid.UUID, conv dbv1.Conversation,
	li linhaInterpretada, cat catalogoDaImportacao, opcoes gen.ImportOptions, aplicado map[string]any,
) ([]gen.ImportProblem, error) {
	var problemas []gen.ImportProblem
	if err := autorizarPelaPlanilha(ctx, q, contaID, conv.ID, opcoes, aplicado); err != nil {
		return nil, err
	}
	if li.Nome != "" {
		if err := q.AtualizarNomeConversaV1(ctx, dbv1.AtualizarNomeConversaV1Params{Name: li.Nome, ID: conv.ID, AccountID: contaID}); err != nil {
			return nil, err
		}
		aplicado["name"] = li.Nome
	}
	if li.Responsavel != nil {
		if _, err := q.DefinirResponsavelV1(ctx, dbv1.DefinirResponsavelV1Params{
			ID: conv.ID, AccountID: contaID, AssigneeUserID: pgUUID(*li.Responsavel),
		}); err != nil {
			return nil, err
		}
		aplicado["assignee"] = li.Responsavel.String()
	}
	if conv.ExternalLeadID != nil {
		if li.Etapa != nil || len(li.Campos) > 0 {
			problemas = append(problemas, problema("vinculado_ao_kommo",
				"Este lead já tem card no Kommo: a planilha mudou só nome e responsável. Etapa e campos continuam como estão no Kommo.", -1))
		}
		return problemas, nil
	}
	if li.Etapa != nil {
		funil := nomeDoFunil(cat, li.Etapa.PipelineID)
		if err := q.AtualizarEtapaConversaV1(ctx, dbv1.AtualizarEtapaConversaV1Params{
			Funnel: funil, Stage: li.Etapa.Name, ID: conv.ID, AccountID: contaID,
		}); err != nil {
			return nil, err
		}
		aplicado["stage"], aplicado["pipeline"] = li.Etapa.Name, funil
	}
	if err := gravarCamposImportados(ctx, q, contaID, conv.ID, li.Campos); err != nil {
		return nil, err
	}
	if len(li.Campos) > 0 {
		aplicado["fields"] = li.Campos
	}
	return problemas, nil
}

func gravarCamposImportados(ctx context.Context, q *dbv1.Queries, contaID, conversaID uuid.UUID, campos map[uuid.UUID]string) error {
	for id, valor := range campos {
		if err := q.SalvarValorCampoV1(ctx, dbv1.SalvarValorCampoV1Params{
			AccountID: contaID, ConversationID: conversaID, FieldID: id, Value: valor, FilledBy: "import",
		}); err != nil {
			return fmt.Errorf("gravando um campo importado: %w", err)
		}
	}
	return nil
}

func nomeDoFunil(cat catalogoDaImportacao, id uuid.UUID) string {
	for _, f := range cat.funis {
		if f.ID == id {
			return f.Name
		}
	}
	return ""
}

// publicarImportacao avisa o painel que a importação andou. Um evento por
// lote, nunca um por lead: mil revalidações seguidas travariam a tela.
func (s *Servidor) publicarImportacao(ctx context.Context, contaID, importID uuid.UUID) {
	if s.eventos == nil {
		return
	}
	dados := map[string]any{"type": sse.EventoImportacaoAtualizada, "import_id": importID, "at": time.Now().UTC()}
	if err := s.eventos.Publicar(ctx, contaID.String(), sse.EventoImportacaoAtualizada, dados); err != nil {
		s.log.WarnContext(ctx, "não publiquei o andamento da importação", "conta", contaID, "err", err)
	}
}

// autorizarPelaPlanilha marca a pessoa como autorizada a receber mensagens
// quando quem importou declarou que a lista autorizou. Sem a declaração, nada
// muda: quem já tinha escrito continua autorizado pela própria conversa.
func autorizarPelaPlanilha(ctx context.Context, q *dbv1.Queries, contaID, conversaID uuid.UUID, opcoes gen.ImportOptions, aplicado map[string]any) error {
	if opcoes.ContactsOptedIn == nil || !*opcoes.ContactsOptedIn {
		return nil
	}
	if err := q.AutorizarContatoV1(ctx, dbv1.AutorizarContatoV1Params{
		Autorizar: true, Agora: time.Now(), Origem: "planilha", ID: conversaID, AccountID: contaID,
	}); err != nil {
		return err
	}
	aplicado["contact_opt_in"] = true
	return nil
}
