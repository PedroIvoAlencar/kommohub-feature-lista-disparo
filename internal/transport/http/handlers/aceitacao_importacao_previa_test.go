package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// cp1252 codifica o texto como o Excel em português salva "CSV separado por
// vírgulas": Windows-1252 (1 byte por letra acentuada).
func cp1252(s string) []byte {
	var b bytes.Buffer
	for _, r := range s {
		switch {
		case r < 0x80:
			b.WriteByte(byte(r))
		case r >= 0xA0 && r <= 0xFF:
			b.WriteByte(byte(r))
		default:
			b.WriteByte('?')
		}
	}
	return b.Bytes()
}

type importacaoLida struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Encoding string `json:"encoding"`
	Delim    string `json:"delimiter"`
	Total    int    `json:"total_rows"`
	Columns  []struct {
		Index      int    `json:"index"`
		Header     string `json:"header"`
		Suggestion *struct {
			Target struct {
				Kind    string `json:"kind"`
				FieldID string `json:"field_id"`
			} `json:"target"`
		} `json:"suggestion"`
	} `json:"columns"`
	Mapping []any `json:"mapping"`
}

// TestImportacaoPrevia_Aceitacao: a planilha do Excel em português sobe, as
// colunas são reconhecidas, a prévia diz exatamente o que vai acontecer — e
// NADA é criado até alguém executar.
func TestImportacaoPrevia_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	conta := s.ContaID.String()

	funil, etapa := uuid.New(), uuid.New()
	campoImovel := uuid.New()
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, name) VALUES ($1,$2,'Vendas')`, funil, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name) VALUES ($1,$2,$3,'Proposta')`, etapa, s.ContaID, funil)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, enums) VALUES ($1,$2,'lead','Tipo de imóvel','select','["Casa","Apartamento"]')`,
		campoImovel, s.ContaID)
	// Lead que já existe, gravado SEM o nono dígito: a planilha traz com.
	existente := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Maria antiga','553188887777')`, existente, s.ContaID)
	// Número da equipe: nunca vira lead.
	mustExec(t, s.DB, `INSERT INTO digest_recipients (account_id, name, phone) VALUES ($1,'Gerente','5583999990000')`, s.ContaID)

	planilha := cp1252("Nome;Celular;Etapa;Imóvel\n" +
		"Maria Conceição;(31) 98888-7777;Proposta;Casa\n" + // existe (sem o 9 no banco)
		"João;83 97777-6666;Fechado;Sítio\n" + // novo; etapa e opção desconhecidas
		"Sem telefone;;Proposta;Casa\n" + // inválida
		"Gerente;83 99999-0000;;\n" + // da equipe
		"João de novo;(83) 97777-6666;;Apartamento\n") // repetida no arquivo

	status, corpo := s.fazerMultipart("/accounts/"+conta+"/lead-imports", "leads.csv", planilha)
	if status != http.StatusCreated {
		t.Fatalf("upload: %d — %s", status, corpo)
	}
	var imp importacaoLida
	if err := json.Unmarshal(corpo, &imp); err != nil {
		t.Fatalf("resposta ilegível: %v", err)
	}
	if imp.Status != "draft" || imp.Encoding != "windows-1252" || imp.Delim != "semicolon" || imp.Total != 5 {
		t.Errorf("leitura = status %s encoding %s delim %s linhas %d", imp.Status, imp.Encoding, imp.Delim, imp.Total)
	}
	queria := map[string]string{"Nome": "name", "Celular": "phone", "Etapa": "stage", "Imóvel": "field"}
	var mapping []map[string]any
	for _, c := range imp.Columns {
		kind := ""
		if c.Suggestion != nil {
			kind = c.Suggestion.Target.Kind
			alvo := map[string]any{"kind": kind}
			if c.Suggestion.Target.FieldID != "" {
				alvo["field_id"] = c.Suggestion.Target.FieldID
			}
			mapping = append(mapping, map[string]any{"column_index": c.Index, "target": alvo})
		}
		if kind != queria[c.Header] {
			t.Errorf("coluna %q sugerida como %q, queria %q", c.Header, kind, queria[c.Header])
		}
	}

	// A prévia com o mapeamento sugerido.
	status, corpo = s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/lead-imports/"+imp.ID+"/mapping",
		map[string]any{"mapping": mapping, "options": map[string]any{}})
	if status != http.StatusOK {
		t.Fatalf("mapping: %d — %s", status, corpo)
	}
	var previa struct {
		Import struct {
			Status string `json:"status"`
		} `json:"import"`
		UnknownValues []struct {
			Kind, Value string
			Count       int
		} `json:"unknown_values"`
		FieldIssues []struct {
			Name         string
			InvalidCount int `json:"invalid_count"`
		} `json:"field_issues"`
		Sample []struct {
			Line     int
			Action   string
			Problems []struct{ Code string }
		} `json:"sample"`
	}
	if err := json.Unmarshal(corpo, &previa); err != nil {
		t.Fatalf("prévia ilegível: %v — %s", err, corpo)
	}
	var bruto struct {
		Counts map[string]int `json:"counts"`
	}
	_ = json.Unmarshal(corpo, &bruto)
	c := bruto.Counts
	if c["rows"] != 5 || c["to_create"] != 1 || c["to_update"] != 1 || c["invalid"] != 1 || c["skipped"] != 1 || c["duplicates_in_file"] != 1 {
		t.Errorf("contagens = %v; queria 5 linhas, 1 a criar (João, uma vez só), 1 a atualizar (Maria, achada sem o 9), 1 inválida, 1 da equipe, 1 repetida", c)
	}
	if previa.Import.Status != "validated" {
		t.Errorf("status depois da prévia = %s, queria validated", previa.Import.Status)
	}
	temDesconhecido := false
	for _, u := range previa.UnknownValues {
		if u.Kind == "stage" && u.Value == "Fechado" && u.Count == 1 {
			temDesconhecido = true
		}
	}
	if !temDesconhecido {
		t.Errorf("a etapa desconhecida \"Fechado\" não apareceu: %+v", previa.UnknownValues)
	}
	if len(previa.FieldIssues) != 1 || previa.FieldIssues[0].Name != "Tipo de imóvel" || previa.FieldIssues[0].InvalidCount != 1 {
		t.Errorf("problemas por campo = %+v, queria \"Sítio\" inválido em Tipo de imóvel", previa.FieldIssues)
	}
	if len(previa.Sample) == 0 || len(previa.Sample[0].Problems) == 0 {
		t.Errorf("a amostra devia começar pelas linhas com problema: %+v", previa.Sample)
	}

	// Nada foi criado nem mexido.
	var conversas int
	if err := s.DB.QueryRow(context.Background(), `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&conversas); err != nil || conversas != 1 {
		t.Errorf("a prévia criou leads: %d conversas, queria 1 (%v)", conversas, err)
	}
	var nome string
	if err := s.DB.QueryRow(context.Background(), `SELECT name FROM conversations WHERE id=$1`, existente).Scan(&nome); err != nil || nome != "Maria antiga" {
		t.Errorf("a prévia mexeu no lead existente: %q %v", nome, err)
	}

	// Releitura com outro delimitador: as colunas mudam, o mapeamento cai.
	status, corpo = s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/lead-imports/"+imp.ID+"/parse",
		map[string]any{"delimiter": "comma"})
	if status != http.StatusOK {
		t.Fatalf("releitura: %d — %s", status, corpo)
	}
	var relida importacaoLida
	_ = json.Unmarshal(corpo, &relida)
	if relida.Status != "draft" || relida.Delim != "comma" || len(relida.Columns) != 1 || len(relida.Mapping) != 0 {
		t.Errorf("releitura = status %s delim %s colunas %d mapeamento %d", relida.Status, relida.Delim, len(relida.Columns), len(relida.Mapping))
	}

	// Descartar: some da conta.
	if st, b := s.fazerJSON(http.MethodDelete, "/accounts/"+conta+"/lead-imports/"+imp.ID, nil); st != http.StatusNoContent {
		t.Fatalf("descartar: %d — %s", st, b)
	}
	if st, _ := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/lead-imports/"+imp.ID, nil); st != http.StatusNotFound {
		t.Errorf("importação descartada ainda responde: %d", st)
	}
}

// TestImportacaoRecusas_Aceitacao: quem só lê não importa; planilha do Excel,
// arquivo grande demais e arquivo vazio voltam com o que fazer.
func TestImportacaoRecusas_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	caminho := "/accounts/" + s.ContaID.String() + "/lead-imports"

	casos := []struct {
		nome    string
		arquivo []byte
		status  int
		trecho  string
	}{
		{"planilha do Excel", []byte("PK\x03\x04conteudo"), http.StatusBadRequest, "Salvar como"},
		{"arquivo grande demais", bytes.Repeat([]byte("a;b\n"), (5<<20)/4+10), http.StatusRequestEntityTooLarge, "5 MB"},
		{"só cabeçalho", []byte("Nome;Telefone\n"), http.StatusUnprocessableEntity, "vazio"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			st, corpo := s.fazerMultipart(caminho, "x.csv", c.arquivo)
			if st != c.status || !strings.Contains(string(corpo), c.trecho) {
				t.Errorf("status %d — %s; queria %d com %q", st, corpo, c.status, c.trecho)
			}
		})
	}

	t.Run("quem só lê não importa", func(t *testing.T) {
		mustExec(t, s.DB, `UPDATE account_members SET role='viewer' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
		st, corpo := s.fazerMultipart(caminho, "x.csv", []byte("Nome;Telefone\nAna;11988887777\n"))
		if st != http.StatusForbidden {
			t.Errorf("leitor importou: %d — %s", st, corpo)
		}
	})
}
