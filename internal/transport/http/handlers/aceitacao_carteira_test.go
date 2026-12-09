package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// O filtro de carteira no inbox: cada pessoa consegue abrir a lista no que
// responde por ela, e a fila de quem ainda não tem dono é visível como tal.
//
// A asserção que importa é a do TOTAL junto com a dos itens: lista e contagem
// aplicam o mesmo WHERE em queries diferentes, e divergir faz a paginação
// prometer páginas que a lista não entrega.
func TestInboxFiltraPelaCarteiraDeCadaUm_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()

	karol := uuid.New()
	mustExec(t, s.DB, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Karol','x')`,
		karol, "karol-"+karol.String()[:8]+"@suite.teste")
	t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, karol) })
	mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'operator')`, s.ContaID, karol)

	semDono := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, assignee_user_id) VALUES
		($1,$2,'Lead da Karol','5583911130001',$3),
		($4,$2,'Lead do Admin','5583911130002',$5),
		($6,$2,'Lead sem dono','5583911130003',NULL)`,
		uuid.New(), s.ContaID, karol, uuid.New(), s.UsuarioID, semDono)

	lista := func(consulta string) (int, []string) {
		t.Helper()
		status, corpo := s.fazerJSON(http.MethodGet,
			"/accounts/"+s.ContaID.String()+"/conversations"+consulta, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s: status %d — %s", consulta, status, corpo)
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
		nomes := make([]string, 0, len(pagina.Items))
		for _, i := range pagina.Items {
			nomes = append(nomes, i.Name)
		}
		return pagina.Total, nomes
	}

	// Sem filtro, a conta inteira — o padrão não esconde nada de ninguém.
	if total, nomes := lista(""); total != 3 || len(nomes) != 3 {
		t.Fatalf("sem filtro: total=%d itens=%v, queria as 3 conversas", total, nomes)
	}

	// A carteira da Karol.
	total, nomes := lista("?assignee_user_id=" + karol.String())
	if total != 1 || len(nomes) != 1 || nomes[0] != "Lead da Karol" {
		t.Errorf("carteira da Karol: total=%d itens=%v, queria só o lead dela", total, nomes)
	}

	// A fila de quem ainda não foi distribuído.
	total, nomes = lista("?unassigned=true")
	if total != 1 || len(nomes) != 1 || nomes[0] != "Lead sem dono" {
		t.Errorf("fila sem dono: total=%d itens=%v, queria só o lead órfão", total, nomes)
	}

	// Pedir os dois é contradição: "sem dono" vence, em vez de devolver vazio
	// e fazer a tela parecer quebrada.
	total, nomes = lista("?unassigned=true&assignee_user_id=" + karol.String())
	if total != 1 || len(nomes) != 1 || nomes[0] != "Lead sem dono" {
		t.Errorf("filtros contraditórios: total=%d itens=%v, queria a fila sem dono", total, nomes)
	}

	// Responsável que não tem lead nenhum devolve vazio — e não a conta toda.
	if total, nomes := lista("?assignee_user_id=" + uuid.NewString()); total != 0 || len(nomes) != 0 {
		t.Errorf("responsável sem leads: total=%d itens=%v, queria vazio", total, nomes)
	}
}

// TestPermissoesDizemQuemEstaAutenticado_Aceitacao: sem o id de quem entrou, o
// painel não tem como oferecer "meus leads" — o token é opaco para ele.
func TestPermissoesDizemQuemEstaAutenticado_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())

	status, corpo := s.fazerJSON(http.MethodGet, "/me/permissions", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /me/permissions: status %d — %s", status, corpo)
	}
	var resp struct {
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		t.Fatalf("resposta ilegível: %v", err)
	}
	if resp.UserID != s.UsuarioID.String() {
		t.Errorf("user_id = %q, queria o usuário do token (%s)", resp.UserID, s.UsuarioID)
	}
}
