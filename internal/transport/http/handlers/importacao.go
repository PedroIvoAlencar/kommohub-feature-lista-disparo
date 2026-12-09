package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/importacao"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Importação de leads por planilha: envio, releitura, mapeamento e prévia.
// Nenhuma destas rotas cria lead — a execução é separada, e só roda depois
// que alguém viu a prévia.

// Delimitador: o contrato fala por nome (tab não se escreve num enum legível),
// o domínio pelo caractere.
var delimitadorPorNome = map[gen.ImportDelimiter]string{"semicolon": ";", "comma": ",", "tab": "\t", "pipe": "|"}

func nomeDoDelimitador(d string) gen.ImportDelimiter {
	for nome, c := range delimitadorPorNome {
		if c == d {
			return nome
		}
	}
	return "semicolon"
}

// autorizarImportacao: importar escreve em massa na base de leads — quem só lê
// a conta não importa (admin e operador sim).
func (s *Servidor) autorizarImportacao(ctx context.Context, contaID uuid.UUID) (*authClaims, error) {
	return s.autorizarEscritaNaConta(ctx, contaID)
}

// autorizarEscritaNaConta é o portão das escritas de cadastro (importar,
// cadastrar e editar lead): admin e operador passam; quem só lê recebe 403.
func (s *Servidor) autorizarEscritaNaConta(ctx context.Context, contaID uuid.UUID) (*authClaims, error) {
	claims, err := s.autorizarConta(ctx, contaID)
	if err != nil {
		return nil, err
	}
	if s.contas != nil {
		if err := s.contas.AutorizarEscrita(ctx, claims.UserID, contaID); err != nil {
			return nil, erroDeConta(err)
		}
	}
	return claims, nil
}

func (s *Servidor) UploadLeadImport(ctx context.Context, req gen.UploadLeadImportRequestObject) (gen.UploadLeadImportResponseObject, error) {
	claims, err := s.autorizarImportacao(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Envie o arquivo CSV no campo \"file\".")
	}
	dados, nome, err := lerArquivoDeImportacao(req.Body)
	if err != nil {
		return nil, err
	}
	tab, err := importacao.LerPlanilha(dados, importacao.Dica{})
	if err != nil {
		return nil, erroDeLeitura(err)
	}
	cat, err := s.catalogoDaImportacao(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	colunas := reconhecerColunas(tab.Cabecalhos, celulasDe(tab), cat)

	soma := sha256.Sum256(dados)
	var criada dbv1.LeadImport
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		criada, err = q.CriarImportacaoV1(ctx, dbv1.CriarImportacaoV1Params{
			AccountID:   req.AccountID,
			CreatedBy:   pgUUID(claims.UserID),
			FileName:    nome,
			FileSha256:  hex.EncodeToString(soma[:]),
			FileContent: dados,
			Encoding:    tab.Encoding,
			Delimiter:   tab.Delimitador,
			HeaderRow:   i32(tab.LinhaCabecalho),
			Columns:     jsonDe(colunas),
			Warnings:    jsonDe(avisosOuVazio(tab.Avisos)),
			TotalRows:   i32(len(tab.Linhas)),
		})
		if err != nil {
			return err
		}
		return gravarLinhasDaImportacao(ctx, q, req.AccountID, criada.ID, tab)
	})
	if err != nil {
		return nil, transport.Interno(fmt.Errorf("gravando a importação: %w", err))
	}
	return gen.UploadLeadImport201JSONResponse(paraImportacaoDoContrato(criada)), nil
}

func (s *Servidor) ListLeadImports(ctx context.Context, req gen.ListLeadImportsRequestObject) (gen.ListLeadImportsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	linhas, err := s.q().ListarImportacoesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.LeadImport, 0, len(linhas))
	for _, l := range linhas {
		itens = append(itens, paraImportacaoDoContrato(dbv1.LeadImport{
			ID: l.ID, AccountID: l.AccountID, CreatedBy: l.CreatedBy, FileName: l.FileName,
			FileSha256: l.FileSha256, Encoding: l.Encoding, Delimiter: l.Delimiter, HeaderRow: l.HeaderRow,
			Columns: l.Columns, Warnings: l.Warnings, Mapping: l.Mapping, Options: l.Options,
			PlanHash: l.PlanHash, Status: l.Status, TotalRows: l.TotalRows, Processed: l.Processed,
			Created: l.Created, Updated: l.Updated, Skipped: l.Skipped, Failed: l.Failed,
			LeaseUntil: l.LeaseUntil, StartedAt: l.StartedAt, FinishedAt: l.FinishedAt,
			CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
		}))
	}
	return gen.ListLeadImports200JSONResponse{Items: itens}, nil
}

func (s *Servidor) GetLeadImport(ctx context.Context, req gen.GetLeadImportRequestObject) (gen.GetLeadImportResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	imp, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID)
	if err != nil {
		return nil, err
	}
	return gen.GetLeadImport200JSONResponse(paraImportacaoDoContrato(imp)), nil
}

func (s *Servidor) DeleteLeadImport(ctx context.Context, req gen.DeleteLeadImportRequestObject) (gen.DeleteLeadImportResponseObject, error) {
	if _, err := s.autorizarImportacao(ctx, req.AccountID); err != nil {
		return nil, err
	}
	imp, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID)
	if err != nil {
		return nil, err
	}
	if imp.Status == "running" {
		return nil, transport.Conflict("importacao_em_execucao",
			"Esta importação está rodando. Cancele antes de descartar.")
	}
	if _, err := s.q().ApagarImportacaoV1(ctx, dbv1.ApagarImportacaoV1Params{ID: imp.ID, AccountID: req.AccountID}); err != nil {
		return nil, transport.Interno(err)
	}
	return gen.DeleteLeadImport204Response{}, nil
}

func (s *Servidor) ReparseLeadImport(ctx context.Context, req gen.ReparseLeadImportRequestObject) (gen.ReparseLeadImportResponseObject, error) {
	if _, err := s.autorizarImportacao(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe como reler o arquivo.")
	}
	imp, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID)
	if err != nil {
		return nil, err
	}
	if imp.Status != "draft" && imp.Status != "validated" {
		return nil, transport.Conflict("importacao_fechada",
			"Esta importação já rodou ou foi descartada; envie o arquivo de novo para uma nova importação.")
	}
	dica := importacao.Dica{}
	if req.Body.Encoding != nil {
		dica.Encoding = string(*req.Body.Encoding)
	}
	if req.Body.Delimiter != nil {
		dica.Delimitador = delimitadorPorNome[*req.Body.Delimiter]
	}
	if req.Body.HeaderRow != nil {
		dica.LinhaCabecalho = *req.Body.HeaderRow
	}
	tab, err := importacao.LerPlanilha(imp.FileContent, dica)
	if err != nil {
		return nil, erroDeLeitura(err)
	}
	cat, err := s.catalogoDaImportacao(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	colunas := reconhecerColunas(tab.Cabecalhos, celulasDe(tab), cat)
	var atual dbv1.LeadImport
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		atual, err = q.AtualizarLeituraImportacaoV1(ctx, dbv1.AtualizarLeituraImportacaoV1Params{
			ID: imp.ID, AccountID: req.AccountID,
			Encoding: tab.Encoding, Delimiter: tab.Delimitador, HeaderRow: i32(tab.LinhaCabecalho),
			Columns: jsonDe(colunas), Warnings: jsonDe(avisosOuVazio(tab.Avisos)), TotalRows: i32(len(tab.Linhas)),
		})
		if err != nil {
			return err
		}
		if err := q.ApagarLinhasImportacaoV1(ctx, dbv1.ApagarLinhasImportacaoV1Params{ImportID: imp.ID, AccountID: req.AccountID}); err != nil {
			return err
		}
		return gravarLinhasDaImportacao(ctx, q, req.AccountID, imp.ID, tab)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.Conflict("importacao_fechada", "Esta importação começou a rodar enquanto era relida.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ReparseLeadImport200JSONResponse(paraImportacaoDoContrato(atual)), nil
}

func (s *Servidor) SetLeadImportMapping(ctx context.Context, req gen.SetLeadImportMappingRequestObject) (gen.SetLeadImportMappingResponseObject, error) {
	if _, err := s.autorizarImportacao(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o mapeamento das colunas.")
	}
	imp, err := s.buscarImportacao(ctx, req.AccountID, req.ImportID)
	if err != nil {
		return nil, err
	}
	if imp.Status != "draft" && imp.Status != "validated" {
		return nil, transport.Conflict("importacao_fechada",
			"Esta importação já rodou ou foi descartada; envie o arquivo de novo para uma nova importação.")
	}
	var colunas []gen.ImportColumn
	_ = json.Unmarshal(imp.Columns, &colunas)
	cat, err := s.catalogoDaImportacao(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	mapa, err := resolverMapeamento(req.Body.Mapping, req.Body.Options, len(colunas), cat)
	if err != nil {
		return nil, transport.Invalido(map[string]string{"mapping": primeiraMaiuscula(err.Error()) + "."})
	}
	if id := req.Body.Options.WhatsappNumberID; id != nil {
		if !s.numeroDaConta(ctx, req.AccountID, *id) {
			return nil, transport.Invalido(map[string]string{"options.whatsapp_number_id": "O número de WhatsApp escolhido não é desta conta."})
		}
	}

	linhas, err := s.q().ListarLinhasImportacaoV1(ctx, dbv1.ListarLinhasImportacaoV1Params{ImportID: imp.ID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	existentes, err := s.leadsPorChave(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	previa := calcularPrevia(linhas, mapa, cat, existentes)

	hash := hashDoPlano(imp.FileSha256, req.Body.Mapping, req.Body.Options)
	salva, err := s.q().SalvarMapeamentoImportacaoV1(ctx, dbv1.SalvarMapeamentoImportacaoV1Params{
		ID: imp.ID, AccountID: req.AccountID,
		Mapping: jsonDe(req.Body.Mapping), Options: jsonDe(req.Body.Options), PlanHash: hash,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.Conflict("importacao_fechada", "Esta importação começou a rodar enquanto era revisada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	previa.Import = paraImportacaoDoContrato(salva)
	return gen.SetLeadImportMapping200JSONResponse(previa), nil
}

// ---- prévia ----

// leadExistente é o lead que a conta já tem para uma chave de telefone.
type leadExistente struct {
	id             uuid.UUID
	comCardNoKommo bool
}

// leadsPorChave é o mapa chave-do-telefone → lead mais antigo, lido numa
// consulta só (não uma busca por linha).
func (s *Servidor) leadsPorChave(ctx context.Context, contaID uuid.UUID) (map[string]leadExistente, error) {
	linhas, err := s.q().ListarTelefonesDaContaV1(ctx, contaID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]leadExistente, len(linhas))
	for _, l := range linhas {
		k := account.ChaveTelefone(l.Phone)
		if _, ja := out[k]; !ja { // a lista vem do mais antigo ao mais novo
			out[k] = leadExistente{id: l.ID, comCardNoKommo: l.ExternalLeadID != nil}
		}
	}
	return out, nil
}

// calcularPrevia interpreta todas as linhas e resume o que a execução fará.
// Linhas repetidas no arquivo contam um lead só (a última vence onde tiver
// valor); quem já tem card no Kommo muda só nome e responsável.
func calcularPrevia(linhas []dbv1.ListarLinhasImportacaoV1Row, mapa mapeamentoResolvido, cat catalogoDaImportacao, existentes map[string]leadExistente) gen.ImportPreview {
	var p gen.ImportPreview
	p.Counts.Rows = len(linhas)
	desconhecidos := map[string]*gen.ImportUnknownValue{}
	problemasPorCampo := map[uuid.UUID]*gen.ImportFieldIssue{}
	vistas := map[string]int{} // chave → primeira linha
	var comProblema, sem []gen.ImportPreviewRow

	for _, l := range linhas {
		var cel []string
		_ = json.Unmarshal(l.Cells, &cel)
		li := interpretarLinha(cel, int(l.LineNo), mapa, cat)

		linha := gen.ImportPreviewRow{Line: li.Linha, Phone: li.Telefone, Name: li.Nome, Problems: li.Problemas}
		if linha.Problems == nil {
			linha.Problems = []gen.ImportProblem{}
		}
		switch {
		case li.Invalida:
			p.Counts.Invalid++
			linha.Action = "invalid"
		case li.DaCasa:
			p.Counts.Skipped++
			linha.Action = "skipped"
		default:
			if primeira, repetida := vistas[li.Chave]; repetida {
				p.Counts.DuplicatesInFile++
				linha.Problems = append(linha.Problems, problema("linha_repetida",
					fmt.Sprintf("O telefone já apareceu na linha %d; as duas atualizam o mesmo lead, e a última vence onde tiver valor.", primeira), -1))
			} else {
				vistas[li.Chave] = li.Linha
			}
			if ex, ok := existentes[li.Chave]; ok {
				linha.Action = "existing_lead"
				if vistas[li.Chave] == li.Linha { // cada lead conta uma vez
					p.Counts.ToUpdate++
					if ex.comCardNoKommo {
						p.Counts.LinkedToKommo++
					}
				}
				if ex.comCardNoKommo && (li.Etapa != nil || len(li.Campos) > 0) {
					linha.Problems = append(linha.Problems, problema("vinculado_ao_kommo",
						"Este lead já tem card no Kommo: a planilha muda só nome e responsável. Etapa e campos continuam como estão no Kommo.", -1))
				}
			} else {
				linha.Action = "new_lead"
				if vistas[li.Chave] == li.Linha {
					p.Counts.ToCreate++
				}
			}
		}
		for _, d := range li.desconhecidos {
			k := string(d.Kind) + "|" + normalizarRotulo(d.Value)
			if atual, ok := desconhecidos[k]; ok {
				atual.Count++
			} else {
				v := d
				desconhecidos[k] = &v
			}
		}
		for id, valor := range li.camposInvalidos {
			atual, ok := problemasPorCampo[id]
			if !ok {
				campo, _ := campoDoCatalogo(cat, id)
				atual = &gen.ImportFieldIssue{FieldID: id, Name: campo.Name, Examples: []string{}}
				problemasPorCampo[id] = atual
			}
			atual.InvalidCount++
			if len(atual.Examples) < 3 && !slices.Contains(atual.Examples, valor) {
				atual.Examples = append(atual.Examples, valor)
			}
		}
		if len(linha.Problems) > 0 {
			comProblema = append(comProblema, linha)
		} else {
			sem = append(sem, linha)
		}
	}

	p.Sample = append(comProblema, sem...)
	if len(p.Sample) > 50 {
		p.Sample = p.Sample[:50]
	}
	if p.Sample == nil {
		p.Sample = []gen.ImportPreviewRow{}
	}
	p.UnknownValues = []gen.ImportUnknownValue{}
	for _, d := range desconhecidos {
		p.UnknownValues = append(p.UnknownValues, *d)
	}
	slices.SortFunc(p.UnknownValues, func(a, b gen.ImportUnknownValue) int { return b.Count - a.Count })
	p.FieldIssues = []gen.ImportFieldIssue{}
	for _, f := range problemasPorCampo {
		p.FieldIssues = append(p.FieldIssues, *f)
	}
	slices.SortFunc(p.FieldIssues, func(a, b gen.ImportFieldIssue) int { return b.InvalidCount - a.InvalidCount })
	return p
}

// hashDoPlano amarra a execução ao que foi revisado: arquivo, mapeamento e
// opções. Mudou qualquer um, a prévia que a pessoa viu não vale mais.
func hashDoPlano(arquivo string, m []gen.ImportColumnMapping, op gen.ImportOptions) string {
	h := sha256.New()
	h.Write([]byte(arquivo))
	h.Write(jsonDe(m))
	h.Write(jsonDe(op))
	return hex.EncodeToString(h.Sum(nil))
}

// ---- catálogo e leitura ----

func (s *Servidor) catalogoDaImportacao(ctx context.Context, contaID uuid.UUID) (catalogoDaImportacao, error) {
	q := s.q()
	cat := catalogoDaImportacao{numerosDaCasa: numerosDaCasa(ctx, q, contaID), local: s.fusoDoPainel(ctx, contaID)}
	var err error
	if cat.funis, err = q.ListarFunisV1(ctx, contaID); err != nil {
		return cat, err
	}
	if cat.etapas, err = q.ListarTodasEtapasV1(ctx, contaID); err != nil {
		return cat, err
	}
	if cat.campos, err = q.ListarCamposV1(ctx, dbv1.ListarCamposV1Params{AccountID: contaID, Entity: "lead"}); err != nil {
		return cat, err
	}
	if cat.membros, err = q.ListarElegiveisV1(ctx, contaID); err != nil {
		return cat, err
	}
	return cat, nil
}

// numerosDaCasa são os números que nunca viram lead: a equipe (destinatários do
// resumo) e os próprios WhatsApps da conta. Pela chave canônica, para casar com
// e sem o nono dígito.
func numerosDaCasa(ctx context.Context, q *dbv1.Queries, contaID uuid.UUID) map[string]bool {
	out := map[string]bool{}
	if destinatarios, err := q.ListarDigestRecipientsV1(ctx, contaID); err == nil {
		for _, d := range destinatarios {
			out[account.ChaveTelefone(d.Phone)] = true
		}
	}
	if numeros, err := q.ListarInstanciasWhatsappV1(ctx, contaID); err == nil {
		for _, n := range numeros {
			if n.Phone != "" {
				out[account.ChaveTelefone(n.Phone)] = true
			}
		}
	}
	return out
}

func (s *Servidor) numeroDaConta(ctx context.Context, contaID, id uuid.UUID) bool {
	numeros, err := s.q().ListarInstanciasWhatsappV1(ctx, contaID)
	if err != nil {
		return false
	}
	for _, n := range numeros {
		if n.ID == id {
			return true
		}
	}
	return false
}

func (s *Servidor) buscarImportacao(ctx context.Context, contaID, id uuid.UUID) (dbv1.LeadImport, error) {
	imp, err := s.q().BuscarImportacaoV1(ctx, dbv1.BuscarImportacaoV1Params{ID: id, AccountID: contaID})
	if errors.Is(err, pgx.ErrNoRows) {
		return imp, transport.NotFound("Importação não encontrada.")
	}
	if err != nil {
		return imp, transport.Interno(err)
	}
	return imp, nil
}

// lerArquivoDeImportacao lê a primeira parte com arquivo, até o teto. O
// excedente vira 413 — o arquivo inteiro nunca fica em memória além disso.
func lerArquivoDeImportacao(r *multipart.Reader) ([]byte, string, error) {
	parte, err := proximoArquivo(r)
	if err != nil {
		return nil, "", transport.BadRequest("Envie o arquivo CSV no campo \"file\".")
	}
	defer func() { _ = parte.Close() }()
	dados, err := io.ReadAll(io.LimitReader(parte, importacao.TetoBytes+1))
	if err != nil {
		return nil, "", transport.BadRequest("Não foi possível ler o arquivo enviado. Tente de novo.")
	}
	if len(dados) > importacao.TetoBytes {
		return nil, "", &transport.ErroAPI{Status: http.StatusRequestEntityTooLarge, Code: "arquivo_grande_demais",
			Msg: "O arquivo passa de 5 MB. Divida a planilha em partes e importe uma de cada vez."}
	}
	nome := filepath.Base(strings.ReplaceAll(parte.FileName(), "\\", "/"))
	if len([]rune(nome)) > 120 {
		nome = string([]rune(nome)[:120])
	}
	return dados, nome, nil
}

// erroDeLeitura traduz a recusa do leitor: arquivo que não é CSV é 400; vazio
// ou grande demais é 422 — o arquivo é legível, só não serve.
func erroDeLeitura(err error) error {
	msg := primeiraMaiuscula(err.Error()) + "."
	switch {
	case errors.Is(err, importacao.ErrVazia), errors.Is(err, importacao.ErrLinhasDemais), errors.Is(err, importacao.ErrColunasDemais):
		return &transport.ErroAPI{Status: http.StatusUnprocessableEntity, Code: "planilha_recusada", Msg: msg}
	default:
		return transport.BadRequest(msg)
	}
}

func gravarLinhasDaImportacao(ctx context.Context, q *dbv1.Queries, contaID, importID uuid.UUID, tab importacao.Tabela) error {
	linhas := make([]dbv1.InserirLinhasImportacaoV1Params, 0, len(tab.Linhas))
	for _, l := range tab.Linhas {
		linhas = append(linhas, dbv1.InserirLinhasImportacaoV1Params{
			ImportID: importID, LineNo: i32(l.Numero), AccountID: contaID, Cells: jsonDe(l.Celulas),
		})
	}
	_, err := q.InserirLinhasImportacaoV1(ctx, linhas)
	return err
}

func celulasDe(tab importacao.Tabela) [][]string {
	out := make([][]string, len(tab.Linhas))
	for i, l := range tab.Linhas {
		out[i] = l.Celulas
	}
	return out
}

func paraImportacaoDoContrato(i dbv1.LeadImport) gen.LeadImport {
	out := gen.LeadImport{
		ID:        i.ID,
		Status:    gen.LeadImportStatus(i.Status),
		FileName:  i.FileName,
		Encoding:  gen.LeadImportEncoding(i.Encoding),
		Delimiter: nomeDoDelimitador(i.Delimiter),
		HeaderRow: int(i.HeaderRow),
		TotalRows: int(i.TotalRows),
		Counters: gen.LeadImportCounters{
			Processed: int(i.Processed), Created: int(i.Created), Updated: int(i.Updated),
			Skipped: int(i.Skipped), Failed: int(i.Failed),
		},
		CreatedAt: quandoContrato(i.CreatedAt),
	}
	_ = json.Unmarshal(i.Columns, &out.Columns)
	_ = json.Unmarshal(i.Warnings, &out.Warnings)
	_ = json.Unmarshal(i.Mapping, &out.Mapping)
	_ = json.Unmarshal(i.Options, &out.Options)
	if out.Columns == nil {
		out.Columns = []gen.ImportColumn{}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	if out.Mapping == nil {
		out.Mapping = []gen.ImportColumnMapping{}
	}
	if i.PlanHash != "" {
		h := i.PlanHash
		out.PlanHash = &h
	}
	if t := quandoContrato(i.StartedAt); !t.IsZero() {
		out.StartedAt = &t
	}
	if t := quandoContrato(i.FinishedAt); !t.IsZero() {
		out.FinishedAt = &t
	}
	return out
}

func avisosOuVazio(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

func jsonDe(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func primeiraMaiuscula(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}
