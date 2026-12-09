package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// prepararImportacao sobe a planilha, aplica o mapeamento sugerido e devolve o
// id e o plan_hash da prévia — o caminho que o painel faz.
func prepararImportacao(t *testing.T, s *suite, planilha []byte) (id, plano string) {
	t.Helper()
	conta := s.ContaID.String()
	st, corpo := s.fazerMultipart("/accounts/"+conta+"/lead-imports", "leads.csv", planilha)
	if st != http.StatusCreated {
		t.Fatalf("upload: %d — %s", st, corpo)
	}
	var imp importacaoLida
	_ = json.Unmarshal(corpo, &imp)
	var mapping []map[string]any
	for _, c := range imp.Columns {
		if c.Suggestion == nil {
			continue
		}
		alvo := map[string]any{"kind": c.Suggestion.Target.Kind}
		if c.Suggestion.Target.FieldID != "" {
			alvo["field_id"] = c.Suggestion.Target.FieldID
		}
		mapping = append(mapping, map[string]any{"column_index": c.Index, "target": alvo})
	}
	st, corpo = s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/lead-imports/"+imp.ID+"/mapping",
		map[string]any{"mapping": mapping, "options": map[string]any{}})
	if st != http.StatusOK {
		t.Fatalf("mapping: %d — %s", st, corpo)
	}
	var previa struct {
		Import struct {
			PlanHash string `json:"plan_hash"`
		} `json:"import"`
	}
	_ = json.Unmarshal(corpo, &previa)
	if previa.Import.PlanHash == "" {
		t.Fatal("a prévia não devolveu o plan_hash")
	}
	return imp.ID, previa.Import.PlanHash
}

type estadoDaImportacao struct {
	Status   string `json:"status"`
	Counters struct {
		Processed, Created, Updated, Skipped, Failed int
	} `json:"counters"`
}

func esperarImportacao(t *testing.T, s *suite, id string) estadoDaImportacao {
	t.Helper()
	limite := time.Now().Add(15 * time.Second)
	for {
		st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/lead-imports/"+id, nil)
		if st != http.StatusOK {
			t.Fatalf("consultar a importação: %d — %s", st, corpo)
		}
		var e estadoDaImportacao
		_ = json.Unmarshal(corpo, &e)
		if e.Status != "running" {
			return e
		}
		if time.Now().After(limite) {
			t.Fatalf("a importação não terminou: %s", corpo)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestImportacaoExecuta_Aceitacao: a execução cria o que a prévia prometeu,
// sobrescreve com o que a linha TEM (célula vazia não apaga), acha o lead
// existente sem o nono dígito, não cria lead para número da equipe — e o lead
// importado fica fora das automações por tempo até escrever.
func TestImportacaoExecuta_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	conta := s.ContaID.String()

	funil, etapa, campo := uuid.New(), uuid.New(), uuid.New()
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, name) VALUES ($1,$2,'Vendas')`, funil, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name) VALUES ($1,$2,$3,'Proposta')`, etapa, s.ContaID, funil)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, enums) VALUES ($1,$2,'lead','Tipo de imóvel','select','["Casa","Apartamento"]')`, campo, s.ContaID)
	maria := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage) VALUES ($1,$2,'Maria antiga','553188887777','Vendas','Proposta')`, maria, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO custom_field_values (account_id, conversation_id, field_id, value, filled_by) VALUES ($1,$2,$3,'Apartamento','human')`, s.ContaID, maria, campo)
	mustExec(t, s.DB, `INSERT INTO digest_recipients (account_id, name, phone) VALUES ($1,'Gerente','5583999990000')`, s.ContaID)
	// Lead com card no Kommo: o Kommo manda na etapa e nos campos.
	pedro := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage, external_lead_id) VALUES ($1,$2,'Pedro','5583966665555','Vendas','Novo',9001)`, pedro, s.ContaID)

	planilha := cp1252("Nome;Celular;Etapa;Imóvel\n" +
		"Maria Conceição;(31) 98888-7777;;Casa\n" + // atualiza nome e campo; etapa vazia não apaga
		"João;83 97777-6666;Proposta;Casa\n" + // novo
		"Sem telefone;;Proposta;Casa\n" + // erro
		"Gerente;83 99999-0000;;\n" + // da equipe
		"Pedro Kommo;83 96666-5555;Proposta;Casa\n" + // tem card: só o nome muda
		"João de novo;(83) 97777-6666;;Apartamento\n") // mesmo João: a última vence onde tem valor

	id, plano := prepararImportacao(t, s, planilha)

	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/lead-imports/"+id+"/execute", map[string]any{"plan_hash": plano})
	if st != http.StatusAccepted {
		t.Fatalf("execute: %d — %s", st, corpo)
	}
	e := esperarImportacao(t, s, id)
	if e.Status != "done" {
		t.Fatalf("status final = %s", e.Status)
	}
	c := e.Counters
	if c.Processed != 6 || c.Created != 1 || c.Updated != 3 || c.Skipped != 1 || c.Failed != 1 {
		t.Errorf("contadores = %+v; queria 6 processadas, 1 criada, 3 atualizadas (Maria, Pedro e o João repetido), 1 pulada, 1 com erro", c)
	}

	// João: um lead só, com o nome da última linha, a etapa da primeira e o
	// campo da última.
	var joao uuid.UUID
	var nome, etapaJoao, funilJoao string
	if err := s.DB.QueryRow(ctx, `SELECT id, name, stage, funnel FROM conversations WHERE account_id=$1 AND phone='5583977776666'`, s.ContaID).
		Scan(&joao, &nome, &etapaJoao, &funilJoao); err != nil {
		t.Fatalf("o João não foi criado: %v", err)
	}
	if nome != "João de novo" || etapaJoao != "Proposta" || funilJoao != "Vendas" {
		t.Errorf("João = %q em %s/%s", nome, funilJoao, etapaJoao)
	}
	var valor, autor string
	if err := s.DB.QueryRow(ctx, `SELECT value, filled_by FROM custom_field_values WHERE conversation_id=$1 AND field_id=$2`, joao, campo).Scan(&valor, &autor); err != nil || valor != "Apartamento" || autor != "import" {
		t.Errorf("campo do João = %q por %q (%v)", valor, autor, err)
	}
	var cardStatus string
	var primeiro *time.Time
	if err := s.DB.QueryRow(ctx, `SELECT card_status, first_contact_at FROM imported_leads WHERE conversation_id=$1`, joao).Scan(&cardStatus, &primeiro); err != nil {
		t.Fatalf("o João não foi marcado como importado: %v", err)
	}
	if cardStatus != "no_kommo" || primeiro != nil {
		t.Errorf("marca do João = %s, primeiro contato %v", cardStatus, primeiro)
	}
	// O histórico de etapa conta que o João entrou no funil pela planilha.
	if movs := s.movimentos(joao); len(movs) != 1 || movs[0].origem != "importacao" || movs[0].etapaPara != "Proposta" {
		t.Errorf("caminho do João = %+v; queria uma entrada em Proposta pela importação", movs)
	}

	// Maria: achada sem o nono dígito, nome e campo sobrescritos, etapa
	// intocada (a célula estava vazia), e NÃO vira "importada".
	var etapaMaria string
	_ = s.DB.QueryRow(ctx, `SELECT name, stage FROM conversations WHERE id=$1`, maria).Scan(&nome, &etapaMaria)
	if nome != "Maria Conceição" || etapaMaria != "Proposta" {
		t.Errorf("Maria = %q em %q", nome, etapaMaria)
	}
	_ = s.DB.QueryRow(ctx, `SELECT value, filled_by FROM custom_field_values WHERE conversation_id=$1 AND field_id=$2`, maria, campo).Scan(&valor, &autor)
	if valor != "Casa" || autor != "import" {
		t.Errorf("campo da Maria = %q por %q", valor, autor)
	}
	var marcada int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM imported_leads WHERE conversation_id=$1`, maria).Scan(&marcada)
	if marcada != 0 {
		t.Error("lead que já existia foi marcado como importado")
	}
	var total int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&total)
	if total != 3 {
		t.Errorf("conversas na conta = %d, queria 3 (Maria, Pedro e João; nada para a equipe nem para a linha sem telefone)", total)
	}

	// Pedro: nome novo, etapa e campos como o Kommo deixou, e a linha diz por quê.
	var etapaPedro string
	var camposPedro int
	_ = s.DB.QueryRow(ctx, `SELECT name, stage FROM conversations WHERE id=$1`, pedro).Scan(&nome, &etapaPedro)
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM custom_field_values WHERE conversation_id=$1`, pedro).Scan(&camposPedro)
	if nome != "Pedro Kommo" || etapaPedro != "Novo" || camposPedro != 0 {
		t.Errorf("Pedro = %q em %q com %d campos; queria o nome novo, a etapa do Kommo e nenhum campo", nome, etapaPedro, camposPedro)
	}
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/lead-imports/"+id+"/rows?status=updated", nil)
	if st != http.StatusOK {
		t.Fatalf("linhas: %d — %s", st, corpo)
	}
	var linhas struct {
		Items []struct {
			Line     int
			Problems []struct{ Code string }
		} `json:"items"`
	}
	_ = json.Unmarshal(corpo, &linhas)
	avisouPedro := false
	for _, l := range linhas.Items {
		for _, p := range l.Problems {
			if l.Line == 6 && p.Code == "vinculado_ao_kommo" {
				avisouPedro = true
			}
		}
	}
	if len(linhas.Items) != 3 || !avisouPedro {
		t.Errorf("linhas atualizadas = %+v; queria 3, com a do Pedro avisando vinculado_ao_kommo", linhas.Items)
	}

	// Rodar de novo o mesmo plano é recusado.
	if st, _ := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/lead-imports/"+id+"/execute", map[string]any{"plan_hash": plano}); st != http.StatusConflict {
		t.Errorf("segunda execução = %d, queria 409", st)
	}

	// O inbox esconde o importado que não escreveu; o quadro vê todo mundo.
	contarConversas := func(filtro string) (int, bool) {
		st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations"+filtro, nil)
		if st != http.StatusOK {
			t.Fatalf("listar conversas%s: %d — %s", filtro, st, corpo)
		}
		var p struct {
			Items []struct {
				ID      uuid.UUID `json:"id"`
				Waiting *bool     `json:"waiting_first_contact"`
			} `json:"items"`
		}
		_ = json.Unmarshal(corpo, &p)
		temJoaoAguardando := false
		for _, i := range p.Items {
			if i.ID == joao && i.Waiting != nil && *i.Waiting {
				temJoaoAguardando = true
			}
		}
		return len(p.Items), temJoaoAguardando
	}
	if n, _ := contarConversas("?imported_waiting=false"); n != 2 {
		t.Errorf("inbox com importados escondidos = %d conversas, queria 2 (Maria e Pedro)", n)
	}
	if n, joaoAguardando := contarConversas("?imported_waiting=true"); n != 1 || !joaoAguardando {
		t.Errorf("só importados = %d, João marcado %v", n, joaoAguardando)
	}
	if n, _ := contarConversas(""); n != 3 {
		t.Errorf("sem filtro = %d, queria 3", n)
	}

	// Automações por tempo não alcançam quem não escreveu…
	q := s.Srv.q()
	idsDe := func(convs []dbv1.Conversation) []uuid.UUID {
		var out []uuid.UUID
		for _, c := range convs {
			out = append(out, c.ID)
		}
		return out
	}
	periodico, _ := q.ListarConversasDaContaV1(ctx, dbv1.ListarConversasDaContaV1Params{AccountID: s.ContaID, Apos: uuid.Nil, Lim: 100})
	janela := dbv1.ListarConversasCriadasEntreV1Params{AccountID: s.ContaID, De: pgTimestamptz(time.Now().Add(-time.Hour)), Ate: pgTimestamptz(time.Now().Add(time.Hour))}
	agendado, _ := q.ListarConversasCriadasEntreV1(ctx, janela)
	if slices.Contains(idsDe(periodico), joao) || slices.Contains(idsDe(agendado), joao) {
		t.Errorf("lead importado que não escreveu entrou em automação: periódica %v, agendada %v",
			slices.Contains(idsDe(periodico), joao), slices.Contains(idsDe(agendado), joao))
	}
	// …e passam a alcançar depois do primeiro contato (ancorado nele).
	mustExec(t, s.DB, `UPDATE imported_leads SET first_contact_at = now() WHERE conversation_id=$1`, joao)
	periodico, _ = q.ListarConversasDaContaV1(ctx, dbv1.ListarConversasDaContaV1Params{AccountID: s.ContaID, Apos: uuid.Nil, Lim: 100})
	agendado, _ = q.ListarConversasCriadasEntreV1(ctx, janela)
	if !slices.Contains(idsDe(periodico), joao) || !slices.Contains(idsDe(agendado), joao) {
		t.Error("depois de escrever, o lead importado devia entrar nas automações")
	}

	// O relatório devolve o arquivo com o resultado de cada linha.
	req, _ := http.NewRequest(http.MethodGet, s.HTTP.URL+"/accounts/"+conta+"/lead-imports/"+id+"/report", nil)
	req.Header.Set("Authorization", "Bearer "+s.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("relatório: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	rel := sb.String()
	for _, trecho := range []string{"Resultado", "Criado", "Atualizado", "Pulado", "Não importado", "sem telefone"} {
		if !strings.Contains(rel, trecho) {
			t.Errorf("relatório sem %q:\n%s", trecho, rel)
		}
	}
}

// TestImportacaoRetoma_Aceitacao: um processo que morre no meio não perde nem
// duplica nada — o tick retoma de onde parou quando o lease vence, e quem
// segura o lease não é atropelado.
func TestImportacaoRetoma_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()

	var b strings.Builder
	b.WriteString("Nome;Celular\n")
	for i := range 150 {
		fmt.Fprintf(&b, "Lead %d;83 9%04d-%04d\n", i, 7000+i, 1000+i)
	}
	id, plano := prepararImportacao(t, s, []byte(b.String()))
	importID := uuid.MustParse(id)

	// Inicia SEM a goroutine do execute: é o estado de um processo que caiu.
	if _, err := s.Srv.q().IniciarImportacaoV1(ctx, dbv1.IniciarImportacaoV1Params{ID: importID, AccountID: s.ContaID, PlanHash: plano}); err != nil {
		t.Fatalf("iniciar: %v", err)
	}
	// Um lote e o prazo acaba: 100 linhas, lease solto.
	if err := s.Srv.rodarImportacao(ctx, s.ContaID, importID, time.Now()); err != nil {
		t.Fatalf("primeiro lote: %v", err)
	}
	var processadas int
	_ = s.DB.QueryRow(ctx, `SELECT processed FROM lead_imports WHERE id=$1`, importID).Scan(&processadas)
	if processadas != 100 {
		t.Fatalf("depois do primeiro lote: %d processadas, queria 100", processadas)
	}

	// Outro processo segura o lease: o tick não atropela.
	mustExec(t, s.DB, `UPDATE lead_imports SET lease_until = now() + interval '1 minute' WHERE id=$1`, importID)
	if _, err := s.Srv.RetomarImportacoesDeTodasAsContas(ctx); err != nil {
		t.Fatalf("retomada: %v", err)
	}
	_ = s.DB.QueryRow(ctx, `SELECT processed FROM lead_imports WHERE id=$1`, importID).Scan(&processadas)
	if processadas != 100 {
		t.Fatalf("o tick processou com o lease de outro: %d", processadas)
	}

	// Lease vencido: o tick termina o trabalho.
	mustExec(t, s.DB, `UPDATE lead_imports SET lease_until = now() - interval '1 second' WHERE id=$1`, importID)
	if _, err := s.Srv.RetomarImportacoesDeTodasAsContas(ctx); err != nil {
		t.Fatalf("retomada: %v", err)
	}
	var status string
	_ = s.DB.QueryRow(ctx, `SELECT status, processed FROM lead_imports WHERE id=$1`, importID).Scan(&status, &processadas)
	if status != "done" || processadas != 150 {
		t.Errorf("depois da retomada: %s com %d processadas, queria done com 150", status, processadas)
	}
	var leads int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&leads)
	if leads != 150 {
		t.Errorf("leads = %d, queria 150 (sem duplicar o primeiro lote)", leads)
	}
}

// TestImportacaoExecucaoRecusas_Aceitacao: executar exige a prévia que a
// pessoa viu, uma importação por vez na conta, e nada depois de cancelar.
func TestImportacaoExecucaoRecusas_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	conta := s.ContaID.String()
	executar := func(id, plano string) (int, string) {
		st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/lead-imports/"+id+"/execute", map[string]any{"plan_hash": plano})
		return st, string(corpo)
	}

	primeira, planoPrimeira := prepararImportacao(t, s, []byte("Nome;Celular\nAna;83 98888-7777\n"))
	if st, corpo := executar(primeira, "outro-plano"); st != http.StatusConflict || !strings.Contains(corpo, "plano_mudou") {
		t.Errorf("plano que não é o da prévia = %d — %s; queria 409 plano_mudou", st, corpo)
	}

	// Outra rodando na conta (iniciada sem a goroutine, para continuar rodando).
	segunda, planoSegunda := prepararImportacao(t, s, []byte("Nome;Celular\nBia;83 97777-1111\n"))
	if _, err := s.Srv.q().IniciarImportacaoV1(ctx, dbv1.IniciarImportacaoV1Params{ID: uuid.MustParse(segunda), AccountID: s.ContaID, PlanHash: planoSegunda}); err != nil {
		t.Fatalf("iniciar a segunda: %v", err)
	}
	if st, corpo := executar(primeira, planoPrimeira); st != http.StatusConflict || !strings.Contains(corpo, "importacao_em_execucao") {
		t.Errorf("com outra rodando = %d — %s; queria 409 importacao_em_execucao", st, corpo)
	}

	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/lead-imports/"+primeira+"/cancel", nil)
	if st != http.StatusOK || !strings.Contains(string(corpo), `"cancelled"`) {
		t.Fatalf("cancelar: %d — %s", st, corpo)
	}
	mustExec(t, s.DB, `UPDATE lead_imports SET status = 'done' WHERE id = $1`, segunda)
	if st, corpo := executar(primeira, planoPrimeira); st != http.StatusConflict {
		t.Errorf("executar cancelada = %d — %s; queria 409", st, corpo)
	}
	var leads int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&leads)
	if leads != 0 {
		t.Errorf("recusas criaram %d leads", leads)
	}
}

// TestImportacaoLGPD_Aceitacao: apagar ou anonimizar o titular tira ele também
// da planilha importada — pelo vínculo e pelo número. As outras pessoas ficam.
//
// O caso "conversa antiga removida": uma conversa anterior do número foi
// apagada (a FK solta o vínculo das linhas), a pessoa voltou a escrever e
// agora pede para sumir. Só o telefone acha essas linhas.
func TestImportacaoLGPD_Aceitacao(t *testing.T) {
	for _, caso := range []struct {
		rota, nome             string
		conversaAntigaRemovida bool
	}{
		{"personal-data", "anonimizar", false},
		{"data", "apagar", false},
		{"personal-data", "conversa antiga removida", true},
	} {
		rota := caso.rota
		t.Run(caso.nome, func(t *testing.T) {
			s := novaSuite(t, comHTTP())
			ctx := context.Background()
			conta := s.ContaID.String()
			id, plano := prepararImportacao(t, s, []byte("Nome;Celular\nAna;83 98888-7777\nAna de novo;83 8888-7777\nBia;83 97777-1111\n"))
			if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/lead-imports/"+id+"/execute", map[string]any{"plan_hash": plano}); st != http.StatusAccepted {
				t.Fatalf("execute: %d — %s", st, corpo)
			}
			if e := esperarImportacao(t, s, id); e.Status != "done" {
				t.Fatalf("importação = %s", e.Status)
			}
			var ana uuid.UUID
			if err := s.DB.QueryRow(ctx, `SELECT id FROM conversations WHERE account_id=$1 AND phone='5583988887777'`, s.ContaID).Scan(&ana); err != nil {
				t.Fatalf("Ana: %v", err)
			}
			if caso.conversaAntigaRemovida {
				mustExec(t, s.DB, `DELETE FROM conversations WHERE id=$1`, ana)
				ana = uuid.New()
				mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Ana','558388887777')`, ana, s.ContaID)
			}

			var pedido any // o apagamento completo não leva corpo; a anonimização pede a dupla confirmação
			if rota == "personal-data" {
				pedido = map[string]any{"confirm": "+5583988887777", "reason": "pedido do titular"}
			}
			if st, corpo := s.fazerJSON(http.MethodDelete, "/accounts/"+conta+"/conversations/"+ana.String()+"/"+rota, pedido); st >= 300 {
				t.Fatalf("apagar o titular: %d — %s", st, corpo)
			}
			var daAna, daBia int
			_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM lead_import_rows WHERE import_id=$1 AND (cells::text LIKE '%Ana%' OR phone='5583988887777')`, id).Scan(&daAna)
			_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM lead_import_rows WHERE import_id=$1 AND cells::text LIKE '%Bia%'`, id).Scan(&daBia)
			if daAna != 0 || daBia != 1 {
				t.Errorf("linhas da planilha: %d da Ana (queria 0), %d da Bia (queria 1)", daAna, daBia)
			}
		})
	}
}

// TestImportacaoFaxina_Aceitacao: rascunho esquecido expira e perde o arquivo e
// as linhas; importação terminada há mais de 30 dias perde a planilha original
// e guarda o resultado. O que é recente fica intacto.
func TestImportacaoFaxina_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	planilha := []byte("Nome;Celular\nAna;83 98888-7777\n")

	velho, _ := prepararImportacao(t, s, planilha)
	novo, _ := prepararImportacao(t, s, planilha)
	mustExec(t, s.DB, `UPDATE lead_imports SET created_at = now() - interval '8 days' WHERE id=$1`, velho)

	terminadaVelha, _ := prepararImportacao(t, s, planilha)
	terminadaNova, _ := prepararImportacao(t, s, planilha)
	mustExec(t, s.DB, `UPDATE lead_imports SET status='done', finished_at = now() - interval '31 days' WHERE id=$1`, terminadaVelha)
	mustExec(t, s.DB, `UPDATE lead_imports SET status='cancelled', finished_at = now() - interval '1 day' WHERE id=$1`, terminadaNova)

	expiradas, limpas, err := s.Srv.FaxinaDasImportacoes(ctx)
	if err != nil {
		t.Fatalf("faxina: %v", err)
	}
	estado := func(id string) (status string, arquivo, linhas, celulasCheias int) {
		_ = s.DB.QueryRow(ctx, `SELECT status, octet_length(file_content) FROM lead_imports WHERE id=$1`, id).Scan(&status, &arquivo)
		_ = s.DB.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE cells <> '[]'::jsonb) FROM lead_import_rows WHERE import_id=$1`, id).Scan(&linhas, &celulasCheias)
		return
	}
	if st, arq, lin, _ := estado(velho); st != "expired" || arq != 0 || lin != 0 {
		t.Errorf("rascunho de 8 dias = %s, arquivo %d bytes, %d linhas; queria expirado sem arquivo nem linhas", st, arq, lin)
	}
	if st, arq, lin, _ := estado(novo); st != "validated" || arq == 0 || lin != 1 {
		t.Errorf("prévia recente = %s, arquivo %d bytes, %d linhas; queria intacta", st, arq, lin)
	}
	if _, arq, lin, cheias := estado(terminadaVelha); arq != 0 || lin != 1 || cheias != 0 {
		t.Errorf("terminada há 31 dias: arquivo %d bytes, %d linhas, %d com células; queria o resultado sem a planilha", arq, lin, cheias)
	}
	if _, arq, _, cheias := estado(terminadaNova); arq == 0 || cheias != 1 {
		t.Errorf("terminada ontem: arquivo %d bytes, %d com células; queria intacta", arq, cheias)
	}
	if expiradas != 1 || limpas != 1 {
		t.Errorf("faxina contou %d expiradas e %d linhas limpas; queria 1 e 1", expiradas, limpas)
	}
	// Segunda passada: nada a fazer, nada regravado.
	if e, l, _ := s.Srv.FaxinaDasImportacoes(ctx); e != 0 || l != 0 {
		t.Errorf("segunda faxina mexeu de novo: %d expiradas, %d linhas", e, l)
	}
}
