package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// TestRodizioSoComQuemFoiEscolhido_Aceitacao: a conta escolhe quem entra no
// rodízio, e só essas pessoas recebem lead automaticamente. O dono da agência
// (admin que não atende) fica de fora sem precisar virar "leitor" — e continua
// podendo pegar um lead na mão, porque escolher o rodízio não é tirar alguém
// do atendimento.
func TestRodizioSoComQuemFoiEscolhido_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()

	// Fila na ordem de entrada: Admin da Suite (criado pela suíte), Ana, Bruno,
	// Carla. Vera só lê.
	ana, bruno, carla, vera := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pessoas := []uuid.UUID{ana, bruno, carla, vera}
	t.Cleanup(func() {
		_, _ = s.DB.Exec(ctx, `UPDATE conversations SET assignee_user_id = NULL WHERE account_id=$1`, s.ContaID)
		_, _ = s.DB.Exec(ctx, `DELETE FROM account_members WHERE user_id = ANY($1)`, pessoas)
		_, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, pessoas)
	})
	for _, p := range []struct {
		id    uuid.UUID
		nome  string
		papel string
	}{{ana, "Ana", "operator"}, {bruno, "Bruno", "admin"}, {carla, "Carla", "operator"}, {vera, "Vera", "viewer"}} {
		mustExec(t, s.DB, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,$3,'x')`,
			p.id, p.nome+"-"+p.id.String()[:8]+"@rodizio.teste", p.nome)
		mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,$3)`,
			s.ContaID, p.id, p.papel)
	}

	caminho := "/accounts/" + s.ContaID.String() + "/assignment/config"
	salvar := func(corpo map[string]any) (int, map[string]any) {
		t.Helper()
		status, bruto := s.fazerJSON(http.MethodPut, caminho, corpo)
		var resp map[string]any
		_ = json.Unmarshal(bruto, &resp)
		return status, resp
	}
	novoLead := func(n int) uuid.UUID {
		t.Helper()
		id := uuid.New()
		mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lead',$3)`,
			id, s.ContaID, "55839000000"+string(rune('0'+n)))
		return id
	}

	// 1. Só Ana e Carla no rodízio.
	status, cfg := salvar(map[string]any{
		"enabled": true, "participants": []string{ana.String(), carla.String()},
	})
	if status != http.StatusOK {
		t.Fatalf("salvar escolhidos: %d — %v", status, cfg)
	}
	if got, _ := cfg["participants"].([]any); len(got) != 2 || got[0] != ana.String() || got[1] != carla.String() {
		t.Fatalf("a resposta devia devolver [Ana, Carla], veio %v", cfg["participants"])
	}
	// A leitura devolve o mesmo que foi salvo.
	if st, corpo := s.fazerJSON(http.MethodGet, caminho, nil); st != http.StatusOK || !json.Valid(corpo) {
		t.Fatalf("GET config: %d — %s", st, corpo)
	} else {
		var lida map[string]any
		_ = json.Unmarshal(corpo, &lida)
		if got, _ := lida["participants"].([]any); len(got) != 2 {
			t.Errorf("GET devia trazer os 2 escolhidos, trouxe %v", lida["participants"])
		}
	}

	// 2. Quatro leads: Ana → Carla → Ana → Carla. O Admin da Suite e o Bruno,
	// que também podem receber lead, ficam de fora; a Vera nunca recebe.
	var donos []uuid.UUID
	for i := 0; i < 4; i++ {
		donos = append(donos, s.Srv.distribuirNoRodizio(ctx, s.ContaID, novoLead(i)))
	}
	queria := []uuid.UUID{ana, carla, ana, carla}
	for i := range queria {
		if donos[i] != queria[i] {
			t.Fatalf("o rodízio devia dar Ana → Carla → Ana → Carla, veio %v", donos)
		}
	}

	// 3. Fora do rodízio não é fora do atendimento: o Bruno ainda pega na mão.
	manual := novoLead(7)
	st, corpo := s.fazerJSON(http.MethodPatch,
		"/accounts/"+s.ContaID.String()+"/conversations/"+manual.String()+"/assignee",
		map[string]any{"assignee_user_id": bruno.String()})
	if st != http.StatusOK {
		t.Fatalf("atribuir na mão a quem está fora do rodízio: %d — %s", st, corpo)
	}

	// 4. Leitor não entra, e lista vazia não liga um rodízio para ninguém.
	if st, resp := salvar(map[string]any{"enabled": true, "participants": []string{vera.String()}}); st != http.StatusConflict || resp["code"] != "membro_inelegivel" {
		t.Errorf("leitor no rodízio devia dar 409 membro_inelegivel, deu %d %v", st, resp)
	}
	if st, resp := salvar(map[string]any{"enabled": true, "participants": []string{}}); st == http.StatusOK {
		t.Errorf("lista vazia devia ser recusada, deu 200 %v", resp)
	}

	// 5. Sem a lista, volta a ser todo mundo que recebe lead — e o cursor segue
	// de onde parou (a Carla recebeu por último, então vem o Admin da Suite,
	// que é o primeiro depois dela na volta completa).
	if st, resp := salvar(map[string]any{"enabled": true}); st != http.StatusOK {
		t.Fatalf("voltar para todos: %d %v", st, resp)
	} else if _, tem := resp["participants"]; tem {
		t.Errorf("sem lista, a resposta não devia trazer participants: %v", resp["participants"])
	}
	if dono := s.Srv.distribuirNoRodizio(ctx, s.ContaID, novoLead(8)); dono != s.UsuarioID {
		t.Errorf("de volta a todos, depois da Carla vinha o Admin da Suite, veio %v", dono)
	}
}

// TestProximoDoRodizio: a regra da fila sem banco. A volta conta sobre a ordem
// COMPLETA: quem saiu do rodízio não faz a fila recomeçar do primeiro (que
// levaria dois leads seguidos).
func TestProximoDoRodizio(t *testing.T) {
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ordem := []uuid.UUID{a, b, c, d}

	casos := []struct {
		nome       string
		escolhidos []uuid.UUID
		ultimo     uuid.UUID
		queria     uuid.UUID
	}{
		{"todos, sem cursor: o primeiro", nil, uuid.Nil, a},
		{"todos: quem vem depois do último", nil, b, c},
		{"todos: dá a volta", nil, d, a},
		{"restrito: pula quem está fora", []uuid.UUID{a, c, d}, a, c},
		{"o último saiu do rodízio: segue de onde ele estava, não do começo", []uuid.UUID{a, d}, c, d},
		{"o último saiu da conta: começa do primeiro do rodízio", []uuid.UUID{b, c}, uuid.New(), b},
		{"ninguém do rodízio ainda atende", []uuid.UUID{uuid.New()}, a, uuid.Nil},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if got := proximoDoRodizio(ordem, c.escolhidos, c.ultimo); got != c.queria {
				t.Errorf("proximoDoRodizio = %v, queria %v", got, c.queria)
			}
		})
	}
}
