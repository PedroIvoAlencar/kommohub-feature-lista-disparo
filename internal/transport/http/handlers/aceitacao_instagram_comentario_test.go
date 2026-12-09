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
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// comentarioNoPost é o corpo que a Meta entrega quando alguém comenta.
func comentarioNoPost(id, igsid, usuario, midia, texto string) map[string]any {
	return map[string]any{"object": "instagram", "entry": []any{map[string]any{
		"id": igDaLoja, "time": time.Now().UnixMilli(),
		"changes": []any{map[string]any{"field": "comments", "value": map[string]any{
			"id": id, "text": texto,
			"from":  map[string]any{"id": igsid, "username": usuario},
			"media": map[string]any{"id": midia, "media_product_type": "REELS"},
		}}},
	}}}
}

func respostasPrivadas(s *suite) []requisicao {
	var out []requisicao
	for _, r := range s.Instagram.Em("/v25.0/" + igDaLoja + "/messages") {
		if strings.Contains(string(r.Corpo), "comment_id") {
			out = append(out, r)
		}
	}
	return out
}

// TestComentarioViraConversa_Aceitacao: com uma regra de comentário ativa, o
// comentário no reels da regra, com a palavra-chave, recebe UMA resposta
// privada no Direct e vira conversa sem card — o comentário não abre a janela.
// Comentário da própria conta, de outro post ou sem a palavra não dispara.
// Quando o lead responde no Direct, o card nasce.
func TestComentarioViraConversa_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram(), comKommo(cenarioKommo{}))
	ctx := context.Background()
	instagramConectado(t, s)
	conta := s.ContaID.String()

	// Sem regra de comentário ATIVA, comentário não vira conversa: nem com a
	// regra de comentário desligada, nem com regra ativa de outro gatilho.
	for _, regra := range []map[string]any{
		{"name": "Comentário, desligada", "trigger_type": "comentario_instagram", "active": false,
			"trigger_config": map[string]any{"trigger_type": "comentario_instagram"}, "conditions": []any{},
			"actions": []any{map[string]any{"type": "responder_comentario_no_direct", "text": "oi"}}},
		{"name": "Outro gatilho", "trigger_type": "mensagem_recebida",
			"trigger_config": map[string]any{"trigger_type": "mensagem_recebida"},
			"conditions":     []any{map[string]any{"field": "mensagem", "operator": "contains", "value": "frase-que-ninguém-escreve"}},
			"actions":        []any{map[string]any{"type": "enviar_mensagem", "text": "oi"}}},
	} {
		if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/automations", regra); st != http.StatusCreated {
			t.Fatalf("criar %q: %d — %s", regra["name"], st, corpo)
		}
	}
	if st := metaEntrega(t, s, comentarioNoPost("com-antes", "igsid-ana", "ana", "midia-9", "qual o preço?"), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	var n int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&n)
	if n != 0 {
		t.Fatalf("comentário sem regra virou %d conversa(s)", n)
	}

	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/automations", map[string]any{
		"name":           "Comentou no reels do colchão",
		"trigger_type":   "comentario_instagram",
		"trigger_config": map[string]any{"trigger_type": "comentario_instagram"},
		"conditions": []any{
			map[string]any{"field": "publicacao", "operator": "eq", "value": "https://www.instagram.com/reel/ABC123xyz/?igsh=MWx0"},
			map[string]any{"field": "mensagem", "operator": "contains", "value": "preço"},
		},
		"actions": []any{map[string]any{"type": "responder_comentario_no_direct", "text": "Oi, {{nome}}! Te chamei no Direct com os valores."}},
	})
	if st != http.StatusCreated {
		t.Fatalf("criar a regra: %d — %s", st, corpo)
	}

	for _, c := range []map[string]any{
		// Da própria conta — reconhecida pelo id ou, se a Meta mandar outro, pelo @.
		comentarioNoPost("com-proprio", igDaLoja, "", "midia-9", "obrigado pelo preço, pessoal"),
		comentarioNoPost("com-proprio-2", "outro-id-da-loja", "Loja", "midia-9", "o preço está no link"),
		comentarioNoPost("com-outro-post", "igsid-bia", "bia", "outra-9", "qual o preço?"), // outra publicação
		comentarioNoPost("com-sem-palavra", "igsid-caio", "caio", "midia-9", "que lindo!"), // sem a palavra
		comentarioNoPost("com-1", "igsid-ana", "ana", "midia-9", "qual o preço?"),
		comentarioNoPost("com-1", "igsid-ana", "ana", "midia-9", "qual o preço?"), // a Meta reentrega
	} {
		if st := metaEntrega(t, s, c, segredoDoAppDeTeste); st != http.StatusOK {
			t.Fatalf("webhook = %d", st)
		}
	}

	respostas := respostasPrivadas(s)
	if len(respostas) != 1 {
		t.Fatalf("respostas privadas = %d, queria 1 (só o comentário do reels com a palavra, uma vez)", len(respostas))
	}
	corpoResposta := respostas[0].JSON(t)
	if corpoResposta["recipient"].(map[string]any)["comment_id"] != "com-1" ||
		!strings.Contains(corpoResposta["message"].(map[string]any)["text"].(string), "Te chamei no Direct") {
		t.Errorf("resposta privada = %s", respostas[0].Corpo)
	}

	var ana uuid.UUID
	var lead *int64
	if err := s.DB.QueryRow(ctx, `SELECT id, external_lead_id FROM conversations WHERE instagram_usuario_id='igsid-ana'`).Scan(&ana, &lead); err != nil {
		t.Fatalf("o comentário não virou conversa: %v", err)
	}
	if lead != nil || len(s.Kommo.Em("/api/v4/leads/complex")) != 0 {
		t.Errorf("quem só comentou ganhou card: %v", lead)
	}
	var tipo, texto, link string
	_ = s.DB.QueryRow(ctx, `SELECT type, body, media_url FROM messages WHERE conversation_id=$1 AND direction='in'`, ana).Scan(&tipo, &texto, &link)
	if tipo != "comment" || texto != "qual o preço?" || link != "https://www.instagram.com/reel/ABC123xyz/" {
		t.Errorf("comentário na thread = %s %q %q", tipo, texto, link)
	}
	var respostaNaThread int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1 AND direction='out' AND author='ai' AND external_id IS NOT NULL`, ana).Scan(&respostaNaThread)
	if respostaNaThread != 1 {
		t.Errorf("a resposta privada não ficou na thread: %d", respostaNaThread)
	}

	// O comentário não abre a janela, não autoriza contato e chega à IA como
	// comentário, não como mensagem no Direct.
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations?per_page=50", nil)
	var pagina gen.ConversationPage
	if err := json.Unmarshal(corpo, &pagina); st != http.StatusOK || err != nil {
		t.Fatalf("lista de conversas: %d %v — %s", st, err, corpo)
	}
	for _, c := range pagina.Items {
		if c.ID == ana && c.ReplyWindow != nil {
			t.Errorf("quem só comentou aparece com janela na lista: %+v", c.ReplyWindow)
		}
	}
	var detalhe gen.Conversation
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations/"+ana.String(), nil)
	if _ = json.Unmarshal(corpo, &detalhe); st != http.StatusOK || detalhe.ReplyWindow != nil {
		t.Errorf("quem só comentou aparece com janela na conversa: %d %+v", st, detalhe.ReplyWindow)
	}
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/leads?per_page=50", nil)
	if st != http.StatusOK || !strings.Contains(string(corpo), `"consent":"not_authorized"`) || strings.Contains(string(corpo), `"consent":"authorized"`) {
		t.Errorf("consentimento na lista de leads = %d — %s", st, corpo)
	}
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/leads/"+ana.String(), nil)
	if st != http.StatusOK || !strings.Contains(string(corpo), `"consent":"not_authorized"`) {
		t.Errorf("consentimento de quem só comentou = %d — %s", st, corpo)
	}
	if falas := s.Srv.historicoParaLLM(ctx, s.ContaID, ana); len(falas) == 0 || !strings.Contains(falas[0].Texto, "[comentou num post do Instagram] qual o preço?") {
		t.Errorf("histórico da IA = %+v", falas)
	}

	// Nem a pessoa responde pelo painel.
	st, corpo = s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/conversations/"+ana.String()+"/messages", map[string]any{"body": "oi!"})
	if st != http.StatusBadRequest || !strings.Contains(string(corpo), "não inicia conversa") {
		t.Errorf("responder quem só comentou = %d — %s", st, corpo)
	}

	// O lead responde no Direct: a janela abre e o card nasce agora.
	if st := metaEntrega(t, s, dmDoLead("igsid-ana", mid(), "vi sua mensagem, quero saber mais", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	_ = s.DB.QueryRow(ctx, `SELECT external_lead_id FROM conversations WHERE id=$1`, ana).Scan(&lead)
	if lead == nil || len(s.Kommo.Em("/api/v4/leads/complex")) != 1 {
		t.Errorf("depois da primeira mensagem no Direct: card %v, %d criações", lead, len(s.Kommo.Em("/api/v4/leads/complex")))
	}
	if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/conversations/"+ana.String()+"/messages", map[string]any{"body": "oi, Ana!"}); st != http.StatusCreated {
		t.Errorf("responder depois da mensagem no Direct = %d — %s", st, corpo)
	}

	// Mensagens seguintes não tentam card de novo.
	if st := metaEntrega(t, s, dmDoLead("igsid-ana", mid(), "e o frete?", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	if n := len(s.Kommo.Em("/api/v4/leads/complex")); n != 1 {
		t.Errorf("criações de card = %d, queria 1", n)
	}
}

// TestCardDoComentarioSoNaPrimeiraMensagem_Aceitacao: quem só comentou não
// tem perfil liberado pela Meta, e a conversa leva o @ do comentário. Se o
// card não nasce na primeira mensagem no Direct (o Kommo recusou, ou demorou e
// não respondeu), as mensagens seguintes não tentam de novo — cada tentativa
// que dá timeout mas acontece seria um card a mais para a mesma pessoa.
func TestCardDoComentarioSoNaPrimeiraMensagem_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram(), comKommo(cenarioKommo{RecusarCard: true}))
	ctx := context.Background()
	instagramConectado(t, s)
	if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/automations", map[string]any{
		"name": "Comentou", "trigger_type": "comentario_instagram",
		"trigger_config": map[string]any{"trigger_type": "comentario_instagram"}, "conditions": []any{},
		"actions": []any{map[string]any{"type": "responder_comentario_no_direct", "text": "Te chamei no Direct!"}},
	}); st != http.StatusCreated {
		t.Fatalf("criar a regra: %d — %s", st, corpo)
	}
	if st := metaEntrega(t, s, comentarioNoPost("com-1", "igsid-so-comentou-ana", "ana", "midia-9", "quero"), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	var nome, usuario string
	_ = s.DB.QueryRow(ctx, `SELECT name, instagram_usuario FROM conversations WHERE instagram_usuario_id='igsid-so-comentou-ana'`).Scan(&nome, &usuario)
	if nome != "@ana" || usuario != "ana" {
		t.Errorf("quem só comentou = %q @%q; queria o @ do comentário", nome, usuario)
	}
	if st := metaEntrega(t, s, dmDoLead("igsid-so-comentou-ana", mid(), "oi, vi sua mensagem", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	tentativas := len(s.Kommo.Em("/api/v4/leads/complex"))
	if tentativas == 0 {
		t.Fatal("a primeira mensagem no Direct nem tentou o card")
	}
	if st := metaEntrega(t, s, dmDoLead("igsid-so-comentou-ana", mid(), "e o frete?", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	if n := len(s.Kommo.Em("/api/v4/leads/complex")); n != tentativas {
		t.Errorf("tentativas de card = %d depois da segunda mensagem; queria %d, as da primeira", n, tentativas)
	}
	var lead *int64
	_ = s.DB.QueryRow(ctx, `SELECT external_lead_id FROM conversations WHERE instagram_usuario_id='igsid-so-comentou-ana'`).Scan(&lead)
	if lead != nil {
		t.Errorf("card = %v com o Kommo recusando", *lead)
	}
}

// TestComentarioNaoDesfazOPedidoParaParar_Aceitacao: quem pediu para parar só
// volta a receber mensagem automática escrevendo de novo. Um comentário num
// post, feito depois do pedido, não é voltar a escrever — mesmo com a janela
// do Direct ainda aberta pela conversa de antes.
func TestComentarioNaoDesfazOPedidoParaParar_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	ctx := context.Background()
	instagramConectado(t, s)
	conv := leadDoInstagramQueEscreveuHa(t, s, "igsid-parou", time.Hour)
	mustExec(t, s.DB, `UPDATE conversations SET optout_em = now() - interval '30 minutes', contato_autorizado_em = NULL WHERE id=$1`, conv)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES ($1,$2,'in','lead','comment','que lindo',now() - interval '10 minutes')`,
		s.ContaID, conv)

	if _, err := s.Srv.enfileirarEnvio(ctx, s.ContaID, EnvioAutomatico{
		Conversa: buscarConv(t, s.DB, conv), Origem: "automacao", Chave: "parou:" + uuid.NewString(), Texto: "oi",
	}, time.Now()); !errors.Is(err, ErrPediuParaParar) {
		t.Errorf("automática para quem pediu para parar e depois comentou: %v; queria ErrPediuParaParar", err)
	}
}

// TestCodigoDaPublicacao: o link que o cliente copia muda de forma; o código
// da publicação, não.
func TestCodigoDaPublicacao(t *testing.T) {
	for link, codigo := range map[string]string{
		"https://www.instagram.com/p/C8xYz12AbC/":                "C8xYz12AbC",
		"https://www.instagram.com/reel/C8xYz12AbC/?igsh=MWx0":   "C8xYz12AbC",
		"instagram.com/reels/C8xYz12AbC":                         "C8xYz12AbC",
		"https://instagram.com/loja.oficial/p/C8xYz12AbC/?img=1": "C8xYz12AbC",
		"https://www.instagram.com/tv/C8xYz12AbC#comentarios":    "C8xYz12AbC",
		"https://www.instagram.com/loja.oficial/":                "",
		"C8xYz12AbC": "",
	} {
		if got := codigoDaPublicacao(link); got != codigo {
			t.Errorf("codigoDaPublicacao(%q) = %q, queria %q", link, got, codigo)
		}
	}
	cond := func(op gen.ConditionOperator, v string) gen.AutomationCondition {
		return gen.AutomationCondition{Field: gen.ConditionFieldPublicacao, Operator: op, Value: &v}
	}
	comentada := "https://www.instagram.com/reel/C8xYz12AbC/"
	if !comparaPublicacao(comentada, cond(gen.Eq, "https://www.instagram.com/p/C8xYz12AbC/?igsh=1")) ||
		comparaPublicacao(comentada, cond(gen.Ne, "https://www.instagram.com/p/C8xYz12AbC/")) ||
		!comparaPublicacao(comentada, cond(gen.Ne, "https://www.instagram.com/p/OUTRO/")) ||
		comparaPublicacao("", cond(gen.Eq, "https://www.instagram.com/p/C8xYz12AbC/")) ||
		comparaPublicacao("", cond(gen.Ne, "https://www.instagram.com/p/C8xYz12AbC/")) ||
		comparaPublicacao("sem link", cond(gen.Eq, "também sem link")) {
		t.Error("comparaPublicacao não compara pelo código")
	}
}

// TestRegraDeComentarioSoComOGatilhoDoComentario_Aceitacao: a resposta privada
// e a condição de publicação só existem no gatilho de comentário — fora dele a
// regra é recusada dizendo por quê, ao criar e ao editar; e a regra gravada
// volta com o gatilho certo, não trocado por "mensagem recebida".
func TestRegraDeComentarioSoComOGatilhoDoComentario_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	conta := s.ContaID.String()
	regra := func(gatilho string, condicoes, acoes []any) map[string]any {
		return map[string]any{
			"name": "regra", "trigger_type": gatilho, "trigger_config": map[string]any{"trigger_type": gatilho},
			"conditions": condicoes, "actions": acoes,
		}
	}
	criar := func(gatilho string, condicoes, acoes []any) (int, string) {
		st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/automations", regra(gatilho, condicoes, acoes))
		return st, string(corpo)
	}
	resposta := []any{map[string]any{"type": "responder_comentario_no_direct", "text": "oi"}}
	publicacao := []any{map[string]any{"field": "publicacao", "operator": "eq", "value": "https://www.instagram.com/p/X/"}}

	if st, corpo := criar("mensagem_recebida", []any{}, resposta); st != http.StatusBadRequest || !strings.Contains(corpo, "resposta privada") {
		t.Errorf("resposta privada fora do comentário = %d — %s", st, corpo)
	}
	if st, corpo := criar("mensagem_recebida", publicacao, []any{map[string]any{"type": "enviar_mensagem", "text": "oi"}}); st != http.StatusBadRequest || !strings.Contains(corpo, "publicação") {
		t.Errorf("condição de publicação fora do comentário = %d — %s", st, corpo)
	}
	// 600 letras acentuadas cabem nos 1000 caracteres do contrato, mas não nos
	// 1000 bytes do Direct.
	longa := []any{map[string]any{"type": "responder_comentario_no_direct", "text": strings.Repeat("é", 600)}}
	if st, corpo := criar("comentario_instagram", publicacao, longa); st != http.StatusBadRequest || !strings.Contains(corpo, "limite do Instagram") {
		t.Errorf("resposta privada acima de 1000 bytes = %d — %s", st, corpo)
	}
	st, corpo := criar("comentario_instagram", publicacao, resposta)
	if st != http.StatusCreated {
		t.Fatalf("regra de comentário = %d — %s", st, corpo)
	}
	var criada gen.Automation
	_ = json.Unmarshal([]byte(corpo), &criada)

	// Editar esbarra nas mesmas regras.
	editar := func(corpo map[string]any) (int, string) {
		st, resp := s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/automations/"+criada.ID.String(), corpo)
		return st, string(resp)
	}
	if st, corpo := editar(regra("mensagem_recebida", []any{}, resposta)); st != http.StatusBadRequest || !strings.Contains(corpo, "resposta privada") {
		t.Errorf("editar para outro gatilho com a resposta privada = %d — %s", st, corpo)
	}
	if st, corpo := editar(regra("comentario_instagram", publicacao, longa)); st != http.StatusBadRequest || !strings.Contains(corpo, "limite do Instagram") {
		t.Errorf("editar com resposta privada acima de 1000 bytes = %d — %s", st, corpo)
	}
	if st, corpo := editar(regra("comentario_instagram", []any{}, resposta)); st != http.StatusOK {
		t.Errorf("editar a regra de comentário = %d — %s", st, corpo)
	}

	// Chamada fora do comentário (sem ele no contexto), a ação não inventa um.
	res, ok := s.Srv.acaoResponderComentario(context.Background(), s.ContaID, dbv1.Conversation{},
		acaoDoContrato(t, map[string]any{"type": "responder_comentario_no_direct", "text": "oi"}))
	if ok || !strings.Contains(res, "só funciona com o gatilho de comentário") {
		t.Errorf("ação sem comentário = %v %q", ok, res)
	}
	st, lista := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/automations", nil)
	var regras gen.AutomationPage
	if err := json.Unmarshal(lista, &regras); st != http.StatusOK || err != nil || len(regras.Items) != 1 ||
		regras.Items[0].TriggerType != gen.TriggerTypeComentarioInstagram {
		t.Errorf("a regra voltou com outro gatilho: %d %v — %s", st, err, lista)
	}
}
