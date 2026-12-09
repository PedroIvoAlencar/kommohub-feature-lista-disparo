package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// leadDoInstagramQueEscreveuHa cria a conversa do Instagram cuja última fala do
// lead foi há `ha`, no relógio de verdade — a janela da Meta conta dele.
func leadDoInstagramQueEscreveuHa(t *testing.T, s *suite, igsid string, ha time.Duration) uuid.UUID {
	t.Helper()
	conv := conversaDoInstagram(t, s, igsid, "", "")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','oi',$3)`,
		s.ContaID, conv, time.Now().Add(-ha))
	return conv
}

// TestJanelaDoInstagramNaFilaENaCadencia_Aceitacao: no Instagram, a mensagem
// automática só entra na fila dentro das 24 horas da última fala do lead — e
// entra na fila da conta do Instagram, não na do WhatsApp. Fora disso a
// cadência encerra a inscrição com o motivo e a automação diz por quê. A
// conversa do Instagram sem telefone não é pulada pela cadência.
func TestJanelaDoInstagramNaFilaENaCadencia_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	ctx := context.Background()
	ig := instagramConectado(t, s)

	dentro := leadDoInstagramQueEscreveuHa(t, s, "igsid-dentro", time.Hour)
	fora := leadDoInstagramQueEscreveuHa(t, s, "igsid-fora", 30*time.Hour)

	if _, err := s.Srv.enfileirarEnvio(ctx, s.ContaID, EnvioAutomatico{
		Conversa: buscarConv(t, s.DB, fora), Origem: "automacao", Chave: "ig:" + uuid.NewString(), Texto: "oi",
	}, time.Now()); !errors.Is(err, conversation.ErrForaDaJanela) || !strings.Contains(err.Error(), "janela de 24 horas") {
		t.Errorf("automática fora da janela entrou na fila: %v", err)
	}
	if _, err := s.Srv.enfileirarEnvio(ctx, s.ContaID, EnvioAutomatico{
		Conversa: buscarConv(t, s.DB, dentro), Origem: "automacao", Chave: "ig:" + uuid.NewString(), Texto: "oi",
	}, time.Now()); err != nil {
		t.Fatalf("automática dentro da janela: %v", err)
	}
	var fila string
	_ = s.DB.QueryRow(ctx, `SELECT numero FROM envios_automaticos WHERE conversation_id=$1`, dentro).Scan(&fila)
	if fila != "ig:"+ig.String() {
		t.Errorf("fila da conversa do Instagram = %q; queria a da conta do Instagram", fila)
	}

	// A tela do ritmo mostra a fila do Instagram pelo nome, não como número removido.
	nomes := map[string]string{}
	for _, r := range ritmosNaAPI(t, s) {
		nomes[r.Lane] = r.Name
	}
	if nomes["ig:"+ig.String()] != "Instagram @loja" {
		t.Errorf("filas no ritmo = %v", nomes)
	}

	// A automação diz o motivo.
	res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, fora), nil,
		acaoDoContrato(t, map[string]any{"type": "enviar_mensagem", "text": "voltou?"}))
	if ok || !strings.HasPrefix(res, "mensagem não enviada: ") || !strings.Contains(res, "janela de 24 horas") {
		t.Errorf("automação fora da janela = %v %q", ok, res)
	}

	// A cadência: fora da janela encerra com window_closed; dentro, enfileira
	// na fila do Instagram — a conversa sem telefone não é pulada.
	cad := uuid.New()
	mustExec(t, s.DB, `INSERT INTO followup_cadences (id, account_id, name) VALUES ($1,$2,'Reengajar')`, cad, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO followup_steps (cadence_id, sort, wait_minutes, message_template) VALUES ($1,0,0,'oi, {{nome}}')`, cad)
	for _, c := range []uuid.UUID{dentro, fora} {
		mustExec(t, s.DB, `INSERT INTO followup_enrollments (account_id, cadence_id, conversation_id, next_run_at) VALUES ($1,$2,$3, now() - interval '1 minute')`, s.ContaID, cad, c)
	}
	mustExec(t, s.DB, `DELETE FROM envios_automaticos WHERE account_id=$1`, s.ContaID)
	if _, err := s.Srv.RodarTickCadencia(ctx, s.ContaID); err != nil {
		t.Fatal(err)
	}
	var status, motivo string
	_ = s.DB.QueryRow(ctx, `SELECT status, coalesce(stop_reason,'') FROM followup_enrollments WHERE conversation_id=$1`, fora).Scan(&status, &motivo)
	if status != "stopped" || motivo != "window_closed" {
		t.Errorf("inscrição fora da janela = %s/%s; queria stopped/window_closed", status, motivo)
	}
	var n int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM envios_automaticos WHERE conversation_id=$1 AND numero=$2`, dentro, "ig:"+ig.String()).Scan(&n)
	if n != 1 {
		t.Errorf("passo da cadência na fila do Instagram = %d, queria 1", n)
	}
}

// TestConversaDoInstagramNaAPI_Aceitacao: a lista e a conversa dizem o canal,
// o @, a foto, o anúncio e até quando dá para responder; a busca acha pelo @;
// o cadastro de leads lista o lead do Instagram mesmo sem telefone, acha pelo
// @, filtra pela origem Instagram e mostra essa origem.
func TestConversaDoInstagramNaAPI_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	conta := s.ContaID.String()
	instagramConectado(t, s)
	conv := leadDoInstagramQueEscreveuHa(t, s, "igsid-api", 2*time.Hour)
	mustExec(t, s.DB, `UPDATE conversations SET instagram_foto='https://cdn.teste/foto.jpg', anuncio_id='120212', anuncio_titulo='Colchão em oferta' WHERE id=$1`, conv)
	wa := novaConversaDeTeste(t, s, "Do WhatsApp", "5583900120001")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','oi')`, s.ContaID, wa)

	var ultima time.Time
	_ = s.DB.QueryRow(context.Background(), `SELECT created_at FROM messages WHERE conversation_id=$1`, conv).Scan(&ultima)
	confere := func(onde string, c gen.Conversation) {
		t.Helper()
		if c.Channel == nil || *c.Channel != gen.ConversationChannelInstagram || c.InstagramUsername == nil || *c.InstagramUsername != "lead.ig" ||
			c.InstagramPhotoURL == nil || c.Ad == nil || c.Ad.ID != "120212" || c.Ad.Title == nil || *c.Ad.Title != "Colchão em oferta" {
			t.Errorf("%s: conversa do Instagram = %+v", onde, c)
		}
		if c.ReplyWindow == nil || c.ReplyWindow.AutomatedUntil == nil || c.ReplyWindow.HumanUntil == nil ||
			!c.ReplyWindow.AutomatedUntil.Equal(ultima.Add(24*time.Hour)) || !c.ReplyWindow.HumanUntil.Equal(ultima.Add(7*24*time.Hour)) {
			t.Errorf("%s: janela = %+v; queria 24h e 7 dias depois de %s", onde, c.ReplyWindow, ultima)
		}
	}

	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations?per_page=50", nil)
	if st != http.StatusOK {
		t.Fatalf("lista: %d — %s", st, corpo)
	}
	var pagina gen.ConversationPage
	_ = json.Unmarshal(corpo, &pagina)
	for _, c := range pagina.Items {
		switch c.ID {
		case conv:
			confere("lista", c)
			if c.Origin == nil || *c.Origin != gen.LeadOriginInstagram {
				t.Errorf("origem = %v", c.Origin)
			}
		case wa:
			if c.Channel == nil || *c.Channel != gen.ConversationChannelWhatsapp || c.ReplyWindow != nil || c.InstagramUsername != nil {
				t.Errorf("conversa do WhatsApp = %+v; queria sem janela e sem @", c)
			}
		}
	}

	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations/"+conv.String(), nil)
	if st != http.StatusOK {
		t.Fatalf("conversa: %d — %s", st, corpo)
	}
	var uma gen.Conversation
	_ = json.Unmarshal(corpo, &uma)
	confere("conversa", uma)

	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations?q=%40lead.ig", nil)
	_ = json.Unmarshal(corpo, &pagina)
	if st != http.StatusOK || len(pagina.Items) != 1 || pagina.Items[0].ID != conv {
		t.Errorf("busca pelo @ = %d, %d itens", st, len(pagina.Items))
	}

	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/leads/"+conv.String(), nil)
	if st != http.StatusOK || !strings.Contains(string(corpo), `"origin":"instagram"`) {
		t.Errorf("lead do Instagram no cadastro = %d — %s", st, corpo)
	}
	for _, busca := range []struct {
		filtro string
		quer   []uuid.UUID
	}{
		{"", []uuid.UUID{conv, wa}},
		{"q=%40lead.ig", []uuid.UUID{conv}},
		{"origin=instagram", []uuid.UUID{conv}},
		{"origin=whatsapp", []uuid.UUID{wa}},
	} {
		if ids := idsDosLeads(t, s, busca.filtro); !mesmosIDs(ids, busca.quer) {
			t.Errorf("cadastro de leads com %q = %v; queria %v", busca.filtro, ids, busca.quer)
		}
	}
}

// idsDosLeads lê a página de leads do cadastro com o filtro e o total.
func idsDosLeads(t *testing.T, s *suite, filtro string) []uuid.UUID {
	t.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/leads?per_page=50&"+filtro, nil)
	var pagina gen.LeadPage
	if err := json.Unmarshal(corpo, &pagina); st != http.StatusOK || err != nil {
		t.Fatalf("leads com %q: %d — %s", filtro, st, corpo)
	}
	ids := make([]uuid.UUID, 0, len(pagina.Items))
	for _, l := range pagina.Items {
		ids = append(ids, l.ID)
	}
	if pagina.Total != int64(len(ids)) {
		t.Errorf("leads com %q: total %d, itens %d", filtro, pagina.Total, len(ids))
	}
	return ids
}

func mesmosIDs(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	vistos := map[uuid.UUID]bool{}
	for _, id := range a {
		vistos[id] = true
	}
	for _, id := range b {
		if !vistos[id] {
			return false
		}
	}
	return true
}

// TestAnonimizarConversaDoInstagram_Aceitacao: a anonimização tira o @, a foto
// e o IGSID (e o e-mail, em qualquer canal), duas conversas anonimizadas da
// mesma conta do Instagram convivem, e o titular sai do cadastro de leads.
func TestAnonimizarConversaDoInstagram_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	ctx := context.Background()
	instagramConectado(t, s)
	um := leadDoInstagramQueEscreveuHa(t, s, "igsid-um", time.Hour)
	dois := leadDoInstagramQueEscreveuHa(t, s, "igsid-dois", time.Hour)
	fica := leadDoInstagramQueEscreveuHa(t, s, "igsid-fica", time.Hour)
	mustExec(t, s.DB, `UPDATE conversations SET instagram_foto='https://cdn.teste/f.jpg', email='um@teste.com' WHERE id IN ($1,$2)`, um, dois)

	for _, c := range []uuid.UUID{um, dois} {
		st, corpo := s.fazerJSON(http.MethodDelete, "/accounts/"+s.ContaID.String()+"/conversations/"+c.String()+"/personal-data",
			map[string]any{"confirm": "@lead.ig", "reason": "pedido do titular"})
		if st != http.StatusOK {
			t.Fatalf("anonimizar: %d — %s", st, corpo)
		}
	}
	var usuario, foto, igsid, email string
	_ = s.DB.QueryRow(ctx, `SELECT instagram_usuario, instagram_foto, instagram_usuario_id, email FROM conversations WHERE id=$1`, dois).
		Scan(&usuario, &foto, &igsid, &email)
	if usuario != "" || foto != "" || igsid == "igsid-dois" || !strings.HasPrefix(igsid, "removido:") || email != "" {
		t.Errorf("anonimizada = @%q foto %q igsid %q email %q", usuario, foto, igsid, email)
	}
	if ids := idsDosLeads(t, s, ""); !mesmosIDs(ids, []uuid.UUID{fica}) {
		t.Errorf("cadastro de leads depois de anonimizar = %v; queria só %v", ids, fica)
	}
}
