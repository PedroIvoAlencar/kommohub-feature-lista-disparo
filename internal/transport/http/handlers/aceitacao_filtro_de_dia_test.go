package handlers

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// O filtro de período da lista de conversas é um dia do CALENDÁRIO de quem
// olha o painel. Lido como UTC, "até 23/09" acabava às 20:59:59 de Brasília:
// na Sonhar, em 23/09, a lista parou na conversa das 20h54, e tudo o que
// chegou depois das 21h (gravado, com a IA respondendo) sumiu do painel até a
// meia-noite — e voltaria a sumir toda noite.
//
// As quatro conversas cercam as duas bordas de 23/09 em Brasília: a das 21:30
// (o sumiço), a da manhã, a da madrugada do dia 24 e a das 22h do dia 22 — em
// UTC, as duas últimas caem DENTRO de 23/09, e é esse o desvio que se prova.
func TestFiltroDeDiaUsaORelogioDoPainel_Aceitacao(t *testing.T) {
	for _, c := range []struct {
		nome      string
		comAgente bool
	}{
		{"conta com agente", true},
		{"conta sem agente (fuso padrão)", false},
	} {
		t.Run(c.nome, func(t *testing.T) {
			s := novaSuite(t, comHTTP())
			if c.comAgente {
				mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, timezone) VALUES ($1,'gpt-4o-mini','America/Sao_Paulo')`, s.ContaID)
			}
			mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, last_message_at) VALUES
				($1,$2,'Às 21h30 do dia 23','5583911230001','2026-09-23 21:30:00-03'),
				($3,$2,'De manhã no dia 23','5583911230002','2026-09-23 10:00:00-03'),
				($4,$2,'Madrugada do dia 24','5583911230003','2026-09-24 00:30:00-03'),
				($5,$2,'Noite do dia 22','5583911230004','2026-09-22 22:00:00-03')`,
				uuid.New(), s.ContaID, uuid.New(), uuid.New(), uuid.New())

			status, corpo := s.fazerJSON(http.MethodGet,
				"/accounts/"+s.ContaID.String()+"/conversations?from=2026-09-23&to=2026-09-23&sort=last_message_desc", nil)
			if status != http.StatusOK {
				t.Fatalf("status %d — %s", status, corpo)
			}
			var pagina struct {
				Items []struct {
					Name string `json:"name"`
				} `json:"items"`
				Total int `json:"total"`
			}
			if err := json.Unmarshal(corpo, &pagina); err != nil {
				t.Fatalf("página ilegível: %v", err)
			}
			var nomes []string
			for _, i := range pagina.Items {
				nomes = append(nomes, i.Name)
			}
			sort.Strings(nomes)
			queria := []string{"De manhã no dia 23", "Às 21h30 do dia 23"}
			if strings.Join(nomes, " | ") != strings.Join(queria, " | ") || pagina.Total != 2 {
				t.Errorf("dia 23/09 em Brasília trouxe %v (total %d), queria %v — "+
					"a das 21h30 é a que sumia; a do dia 22 às 22h e a do dia 24 à 0h30 não são do dia 23",
					nomes, pagina.Total, queria)
			}
		})
	}
}
