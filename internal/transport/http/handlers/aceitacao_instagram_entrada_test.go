package handlers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// instagramConectado deixa a conta da suíte com o app da Meta e a conta do
// Instagram da loja conectada.
func instagramConectado(t *testing.T, s *suite) uuid.UUID {
	t.Helper()
	s.Creds.valores[credencial.TipoInstagramAppID] = "app-de-teste"
	s.Creds.valores[credencial.TipoInstagramAppSecret] = segredoDoAppDeTeste
	return contaDoInstagramDeTeste(t, s)
}

func mid() string { return "mid-" + uuid.NewString() }

// dmDoLead é o corpo que a Meta entrega quando o lead escreve no Direct.
func dmDoLead(igsid, id, texto string, extra map[string]any) map[string]any {
	msg := map[string]any{"mid": id, "text": texto}
	for k, v := range extra {
		msg[k] = v
	}
	return map[string]any{"object": "instagram", "entry": []any{map[string]any{
		"id": igDaLoja, "time": time.Now().UnixMilli(),
		"messaging": []any{map[string]any{
			"sender": map[string]any{"id": igsid}, "recipient": map[string]any{"id": igDaLoja},
			"timestamp": time.Now().UnixMilli(), "message": msg,
		}},
	}}}
}

// metaEntrega faz o POST que a Meta faria, assinado com o segredo dado (vazio:
// sem assinatura).
func metaEntrega(t *testing.T, s *suite, corpo map[string]any, segredo string) int {
	t.Helper()
	b, _ := json.Marshal(corpo)
	req, _ := http.NewRequest(http.MethodPost, s.HTTP.URL+"/webhooks/instagram/"+s.ContaID.String(), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if segredo != "" {
		m := hmac.New(sha256.New, []byte(segredo))
		m.Write(b)
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func conversaDoLead(t *testing.T, s *suite, igsid string) (id uuid.UUID, nome, usuario, foto, fone, anuncio, titulo string, lead *int64) {
	t.Helper()
	if err := s.DB.QueryRow(context.Background(), `SELECT id, name, instagram_usuario, instagram_foto, phone, anuncio_id, anuncio_titulo, external_lead_id
		FROM conversations WHERE account_id=$1 AND canal='instagram' AND instagram_usuario_id=$2`, s.ContaID, igsid).
		Scan(&id, &nome, &usuario, &foto, &fone, &anuncio, &titulo, &lead); err != nil {
		t.Fatalf("conversa do lead %s: %v", igsid, err)
	}
	return
}

// TestWebhookDoInstagramVerificacaoEAssinatura_Aceitacao: a Meta confirma o
// webhook com o token que o painel mostrou, e só entra o que ela assinou com
// o segredo do app da conta — o do produto Instagram ou o do app da Meta.
func TestWebhookDoInstagramVerificacaoEAssinatura_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	app := appInstagramNaAPI(t, s)
	verificar := func(modo, token string) (int, string) {
		q := url.Values{"hub.mode": {modo}, "hub.verify_token": {token}, "hub.challenge": {"desafio-123"}}
		resp, err := http.Get(s.HTTP.URL + "/webhooks/instagram/" + s.ContaID.String() + "?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if st, corpo := verificar("subscribe", app.VerifyToken); st != http.StatusOK || corpo != "desafio-123" {
		t.Errorf("verificação com o token certo = %d %q", st, corpo)
	}
	if st, _ := verificar("subscribe", "token-errado"); st != http.StatusForbidden {
		t.Errorf("verificação com o token errado = %d", st)
	}
	if st, _ := verificar("", app.VerifyToken); st != http.StatusForbidden {
		t.Errorf("verificação sem hub.mode = %d", st)
	}

	instagramConectado(t, s)
	for nome, segredo := range map[string]string{"sem assinatura": "", "com outro segredo": "segredo-de-outro-app"} {
		if st := metaEntrega(t, s, dmDoLead("igsid-1", mid(), "oi", nil), segredo); st != http.StatusUnauthorized {
			t.Errorf("webhook %s = %d; queria 401", nome, st)
		}
	}
	var n int
	_ = s.DB.QueryRow(context.Background(), `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&n)
	if n != 0 {
		t.Fatalf("webhook sem assinatura válida criou %d conversa(s)", n)
	}
	if st := metaEntrega(t, s, dmDoLead("igsid-1", mid(), "oi", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Errorf("webhook assinado com o segredo do Instagram = %d", st)
	}
	s.Creds.valores[credencial.TipoMetaAppSecret] = "segredo-do-app-da-meta"
	if st := metaEntrega(t, s, dmDoLead("igsid-1", mid(), "de novo", nil), "segredo-do-app-da-meta"); st != http.StatusOK {
		t.Errorf("webhook assinado com o segredo do app da Meta = %d", st)
	}
	_ = s.DB.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE account_id=$1`, s.ContaID).Scan(&n)
	if n != 2 {
		t.Errorf("mensagens depois dos webhooks assinados = %d, queria 2", n)
	}
}

// TestDirectViraConversaComCardSemTelefone_Aceitacao: o lead que escreve pela
// primeira vez vira conversa com nome, @ e foto do perfil, e card no Kommo sem
// telefone, com a nota de origem e o anúncio. A Meta reentregando não duplica
// nada. Quando o lead informa o telefone, ele entra na conversa e no contato.
func TestDirectViraConversaComCardSemTelefone_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram(), comKommo(cenarioKommo{}))
	instagramConectado(t, s)

	primeira := dmDoLead("igsid-maria", mid(), "quero saber o preço", map[string]any{
		"referral": map[string]any{"ad_id": "120212", "source": "ADS", "type": "OPEN_THREAD",
			"ads_context_data": map[string]any{"ad_title": "Colchão em oferta"}},
	})
	for range 2 { // a Meta reentrega
		if st := metaEntrega(t, s, primeira, segredoDoAppDeTeste); st != http.StatusOK {
			t.Fatalf("webhook = %d", st)
		}
	}
	id, nome, usuario, foto, fone, anuncio, titulo, lead := conversaDoLead(t, s, "igsid-maria")
	if nome != "Maria Souza" || usuario != "maria.souza" || foto != "https://cdn.teste/maria.jpg" || fone != "" ||
		anuncio != "120212" || titulo != "Colchão em oferta" || lead == nil || *lead != 7700001 {
		t.Errorf("conversa = %s @%s %s fone=%q anúncio=%s/%s card=%v", nome, usuario, foto, fone, anuncio, titulo, lead)
	}
	if n := mensagensDaConversa(t, s, id); n != 1 {
		t.Errorf("mensagens depois da reentrega = %d, queria 1", n)
	}
	card := s.Kommo.UmaEm(t, "/api/v4/leads/complex")
	if strings.Contains(string(card.Corpo), "PHONE") || !strings.Contains(string(card.Corpo), "Maria Souza") {
		t.Errorf("card do lead do Instagram = %s; queria sem telefone, com o nome", card.Corpo)
	}
	nota := s.Kommo.UmaEm(t, "/api/v4/leads/7700001/notes")
	if !strings.Contains(string(nota.Corpo), "@maria.souza") || !strings.Contains(string(nota.Corpo), "Colchão em oferta") {
		t.Errorf("nota de origem = %s", nota.Corpo)
	}

	if st := metaEntrega(t, s, dmDoLead("igsid-maria", mid(), "pode me chamar no zap: (31) 98888-7777", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	id2, _, _, _, fone, _, _, _ := conversaDoLead(t, s, "igsid-maria")
	if id2 != id || fone != "5531988887777" {
		t.Errorf("segunda mensagem: conversa %s (queria %s), telefone %q", id2, id, fone)
	}
	s.Kommo.UmaEm(t, "/api/v4/leads/complex") // nenhum card novo
	contato := s.Kommo.UmaEm(t, "/api/v4/contacts/880001")
	if contato.Metodo != http.MethodPatch || !strings.Contains(string(contato.Corpo), "5531988887777") || !strings.Contains(string(contato.Corpo), "PHONE") {
		t.Errorf("telefone no contato do Kommo = %s %s", contato.Metodo, contato.Corpo)
	}

	// Vale a primeira origem: voltar por outro anúncio não troca a atribuição.
	if st := metaEntrega(t, s, dmDoLead("igsid-maria", mid(), "vi outro anúncio", map[string]any{
		"referral": map[string]any{"ad_id": "999", "source": "ADS", "ads_context_data": map[string]any{"ad_title": "Outro"}},
	}), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	if _, _, _, _, _, anuncio, _, _ := conversaDoLead(t, s, "igsid-maria"); anuncio != "120212" {
		t.Errorf("a origem mudou para %s; vale a primeira", anuncio)
	}

	// Quem já conversa e abre de novo por um link com referência, sem
	// escrever: a origem é anotada na conversa e no card.
	if st := metaEntrega(t, s, dmDoLead("igsid-jose", mid(), "oi", nil), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	notasAntes := len(s.Kommo.Em("/api/v4/leads/7700001/notes"))
	referencia := map[string]any{"object": "instagram", "entry": []any{map[string]any{"id": igDaLoja, "messaging": []any{map[string]any{
		"sender": map[string]any{"id": "igsid-jose"}, "recipient": map[string]any{"id": igDaLoja}, "timestamp": time.Now().UnixMilli(),
		"referral": map[string]any{"ref": "bio", "source": "SHORTLINK", "type": "OPEN_THREAD"},
	}}}}}
	if st := metaEntrega(t, s, referencia, segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	if _, _, _, _, _, anuncio, titulo, _ := conversaDoLead(t, s, "igsid-jose"); anuncio != "ref:bio" || !strings.Contains(titulo, "bio") {
		t.Errorf("origem do link = %s / %s", anuncio, titulo)
	}
	notas := s.Kommo.Em("/api/v4/leads/7700001/notes")
	if len(notas) != notasAntes+1 || !strings.Contains(string(notas[len(notas)-1].Corpo), "bio") {
		t.Errorf("a origem do link não foi anotada no card: %d notas", len(notas)-notasAntes)
	}
}

// TestConteudoDoDirect_Aceitacao: o que chega além de texto vira uma linha
// legível na thread — resposta a story, menção (sem guardar a mídia, regra da
// Meta), foto, publicação compartilhada e áudio transcrito.
func TestConteudoDoDirect_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram(), comIA())
	instagramConectado(t, s)
	audio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/ogg")
		_, _ = w.Write(oggDeTeste(4))
	}))
	t.Cleanup(audio.Close)

	anexo := func(tipo, endereco string) map[string]any {
		return map[string]any{"attachments": []any{map[string]any{"type": tipo, "payload": map[string]any{"url": endereco}}}}
	}
	casos := []struct {
		id, texto string
		extra     map[string]any
		tipo      string
		corpo     string
		midia     string
	}{
		{mid(), "que lindo!", map[string]any{"reply_to": map[string]any{"story": map[string]any{"url": "https://cdn.teste/story", "id": "s1"}}}, "text", "Respondeu ao seu story: que lindo!", ""},
		{mid(), "", anexo("story_mention", "https://cdn.teste/mencao"), "event", "Mencionou a conta num story.", ""},
		{mid(), "olha essa", anexo("image", "https://cdn.teste/foto.jpg"), "image", "olha essa", "https://cdn.teste/foto.jpg"},
		{mid(), "", anexo("ig_post", "https://instagram.com/p/abc"), "text", "Compartilhou uma publicação: https://instagram.com/p/abc", ""},
	}
	for _, c := range casos {
		if st := metaEntrega(t, s, dmDoLead("igsid-ana", c.id, c.texto, c.extra), segredoDoAppDeTeste); st != http.StatusOK {
			t.Fatalf("webhook = %d", st)
		}
		var tipo, corpo, midia string
		if err := s.DB.QueryRow(context.Background(), `SELECT type, body, media_url FROM messages WHERE external_id=$1`, c.id).Scan(&tipo, &corpo, &midia); err != nil {
			t.Fatalf("mensagem %s: %v", c.corpo, err)
		}
		if tipo != c.tipo || corpo != c.corpo || midia != c.midia {
			t.Errorf("mensagem = %s %q %q; queria %s %q %q", tipo, corpo, midia, c.tipo, c.corpo, c.midia)
		}
	}

	idAudio := mid()
	if st := metaEntrega(t, s, dmDoLead("igsid-ana", idAudio, "", anexo("audio", audio.URL+"/a.mp4")), segredoDoAppDeTeste); st != http.StatusOK {
		t.Fatalf("webhook = %d", st)
	}
	var tipo, transcricao, midia string
	_ = s.DB.QueryRow(context.Background(), `SELECT type, transcription, media_url FROM messages WHERE external_id=$1`, idAudio).Scan(&tipo, &transcricao, &midia)
	if tipo != "audio" || transcricao == "" || midia != "" {
		t.Errorf("áudio = %s, transcrição %q, url %q; queria transcrito e sem guardar o endereço da Meta", tipo, transcricao, midia)
	}
	if n := len(s.OpenAI.Em("/audio/transcriptions")); n != 1 {
		t.Errorf("transcrições pedidas = %d, queria 1", n)
	}
}

// TestIARespondeNoDirect_Aceitacao: a IA responde pela conta do Instagram por
// onde o lead escreveu — identificando-se como automática na primeira
// resposta, sem a formatação do WhatsApp e dentro do limite de 1000 bytes do
// Direct — e cada bolha fica na thread com o id da Meta.
func TestIARespondeNoDirect_Aceitacao(t *testing.T) {
	longa := "Temos o *colchão* em oferta! " + strings.Repeat("Condição especial de pagamento. ", 50)
	s := novaSuite(t, comInstagram(), comIA(longa, "Claro, te mando as fotos."))
	ctx := context.Background()
	instagramConectado(t, s)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','')`, s.ContaID)
	conv := conversaDoInstagram(t, s, "igsid-joao", "", "")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','tem colchão?')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatal(err)
	}
	enviadas := s.Instagram.Em("/v25.0/" + igDaLoja + "/messages")
	if len(enviadas) < 3 {
		t.Fatalf("mensagens pelo Direct = %d; queria o aviso e a resposta em mais de uma bolha", len(enviadas))
	}
	var textos []string
	for _, e := range enviadas {
		corpo := e.JSON(t)
		msg, _ := corpo["message"].(map[string]any)
		texto, _ := msg["text"].(string)
		if corpo["recipient"].(map[string]any)["id"] != "igsid-joao" || len(texto) > 1000 || strings.Contains(texto, "*") || corpo["tag"] != nil {
			t.Errorf("envio = %s", e.Corpo)
		}
		textos = append(textos, texto)
	}
	if !strings.HasPrefix(textos[0], "Aqui é o assistente virtual da ") || strings.Contains(textos[0], "{{empresa}}") {
		t.Errorf("primeira bolha = %q; queria o aviso de atendimento automático", textos[0])
	}
	if !strings.HasPrefix(textos[1], "Temos o colchão em oferta!") {
		t.Errorf("resposta = %q; queria sem os asteriscos", textos[1])
	}
	var gravadas, comID int
	_ = s.DB.QueryRow(ctx, `SELECT count(*), count(external_id) FROM messages WHERE conversation_id=$1 AND author='ai'`, conv).Scan(&gravadas, &comID)
	if gravadas != len(enviadas) || comID != gravadas {
		t.Errorf("na thread: %d falas da IA (%d com o id da Meta); enviadas %d", gravadas, comID, len(enviadas))
	}

	// O modelo soube por onde a conversa passa e de onde o lead veio.
	pedidos := s.OpenAI.Todas()
	if ultimo := string(pedidos[len(pedidos)-1].Corpo); !strings.Contains(ultimo, "Canal: Instagram Direct") || !strings.Contains(ultimo, "Este lead chegou por: Instagram") {
		t.Errorf("o prompt não disse o canal e a origem: %.300s…", ultimo)
	}

	// Segunda resposta, logo depois: sem se apresentar de novo.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','manda foto')`, s.ContaID, conv)
	antes := len(enviadas)
	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatal(err)
	}
	depois := s.Instagram.Em("/v25.0/" + igDaLoja + "/messages")
	if len(depois) != antes+1 || !strings.Contains(string(depois[antes].Corpo), "te mando as fotos") {
		t.Errorf("segunda resposta = %d envios novos; queria só a resposta, sem o aviso", len(depois)-antes)
	}

	// A IA desligada na conta do Instagram não responde.
	mustExec(t, s.DB, `UPDATE instagram_contas SET ia_ativa=false WHERE account_id=$1`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','e o frete?')`, s.ContaID, conv)
	_, _ = s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv)
	if n := len(s.Instagram.Em("/v25.0/" + igDaLoja + "/messages")); n != len(depois) {
		t.Errorf("com a IA desligada na conta do Instagram, saíram %d mensagens novas", n-len(depois))
	}
}

// TestEcoDoInstagram_Aceitacao: o eco do que o KommoHub mandou não vira fala
// nova — pelo id, ou pelo texto quando o eco chega antes do id; o que alguém
// da equipe respondeu pelo app do Instagram vira fala humana e a conversa
// passa para a equipe.
func TestEcoDoInstagram_Aceitacao(t *testing.T) {
	s := novaSuite(t, comInstagram())
	ctx := context.Background()
	instagramConectado(t, s)
	conv := conversaDoInstagram(t, s, "igsid-bia", "", "")
	eco := func(id, texto string) {
		t.Helper()
		if err := s.Srv.ProcessarEventoInstagram(ctx, s.ContaID, conversation.EventoInstagram{
			Tipo: conversation.EventoMensagemInstagram, ContaIG: igDaLoja, De: igDaLoja, Para: "igsid-bia",
			IDExterno: conversation.IDExterno(id), Texto: texto, Eco: true, Em: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	humana := func() bool {
		var h bool
		_ = s.DB.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conv).Scan(&h)
		return h
	}

	jaEnviada := mid()
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, external_id) VALUES ($1,$2,'out','ai','Olá!',$3)`, s.ContaID, conv, jaEnviada)
	eco(jaEnviada, "Olá!")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'out','ai','Posso ajudar?')`, s.ContaID, conv)
	adotada := mid()
	eco(adotada, "Posso ajudar?")
	if n := mensagensDaConversa(t, s, conv); n != 2 || humana() {
		t.Fatalf("depois dos ecos da IA: %d mensagens, humana=%v; queria 2 e a IA no comando", n, humana())
	}
	var externo *string
	_ = s.DB.QueryRow(ctx, `SELECT external_id FROM messages WHERE conversation_id=$1 AND body='Posso ajudar?'`, conv).Scan(&externo)
	if externo == nil || *externo != adotada {
		t.Errorf("o eco não foi adotado pela fala da IA: %v", externo)
	}

	eco(mid(), "Oi, aqui é a Ana da loja!")
	var autor string
	_ = s.DB.QueryRow(ctx, `SELECT author FROM messages WHERE conversation_id=$1 AND body='Oi, aqui é a Ana da loja!'`, conv).Scan(&autor)
	if autor != "human" || !humana() {
		t.Errorf("resposta pelo app do Instagram: autor %q, humana=%v; queria humano e a conversa com a equipe", autor, humana())
	}

	if err := s.Srv.ProcessarEventoInstagram(ctx, s.ContaID, conversation.EventoInstagram{
		Tipo: conversation.EventoMensagemInstagram, ContaIG: igDaLoja, De: igDaLoja, Para: "igsid-desconhecido",
		IDExterno: conversation.IDExterno(mid()), Texto: "oi", Eco: true, Em: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE instagram_usuario_id='igsid-desconhecido'`).Scan(&n)
	if n != 0 {
		t.Error("o eco para quem nunca escreveu abriu conversa")
	}
}

// TestEcoDoEnvioPeloPainel_Aceitacao: o painel manda com chave de
// idempotência, e é ela que fica no external_id — o eco da Meta, que vem com o
// id da Meta, não pode virar uma segunda mensagem. O mesmo texto mandado pelo
// painel há mais tempo não engole uma resposta nova dada pelo app.
func TestEcoDoEnvioPeloPainel_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	ctx := context.Background()
	instagramConectado(t, s)
	conv := conversaDoInstagram(t, s, "igsid-cai", "", "")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','oi',now() - interval '1 minute')`, s.ContaID, conv)
	eco := func(texto string) {
		t.Helper()
		if err := s.Srv.ProcessarEventoInstagram(ctx, s.ContaID, conversation.EventoInstagram{
			Tipo: conversation.EventoMensagemInstagram, ContaIG: igDaLoja, De: igDaLoja, Para: "igsid-cai",
			IDExterno: conversation.IDExterno(mid()), Texto: texto, Eco: true, Em: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	saidas := func(texto string) int {
		var n int
		_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1 AND direction='out' AND body=$2`, conv, texto).Scan(&n)
		return n
	}

	for _, texto := range []string{"oi, Cai!", "tudo certo?"} {
		st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/messages",
			map[string]any{"body": texto, "idempotency_key": uuid.NewString()[:32]})
		if st != http.StatusCreated {
			t.Fatalf("enviar pelo painel: %d — %s", st, corpo)
		}
		eco(" " + texto + " ")
		if n := saidas(texto); n != 1 {
			t.Errorf("%q na thread %d vezes depois do eco; queria 1", texto, n)
		}
	}

	// Mandada pelo painel há 10 minutos: o mesmo texto agora é alguém
	// respondendo pelo app do Instagram.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, external_id, created_at) VALUES ($1,$2,'out','human','ok','idem:antiga',now() - interval '10 minutes')`, s.ContaID, conv)
	eco("ok")
	if n := saidas("ok"); n != 2 {
		t.Errorf("resposta pelo app com o texto de uma mensagem antiga do painel: %d na thread; queria 2", n)
	}
}

// TestJanelaDoInstagramNoEnvio_Aceitacao: a regra da Meta na hora de enviar —
// a pessoa responde com a marca HUMAN_AGENT até 7 dias; depois, a tela diz
// por quê; mensagem automática fora das 24 horas é cancelada com o motivo; a
// conta desconectada não envia; e o áudio do painel ainda não vai pelo Direct.
func TestJanelaDoInstagramNoEnvio_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	ctx := context.Background()
	ig := instagramConectado(t, s)
	conversaQueEscreveuHa := func(igsid string, ha time.Duration) uuid.UUID {
		conv := conversaDoInstagram(t, s, igsid, "", "")
		mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','oi',$3)`,
			s.ContaID, conv, time.Now().Add(-ha))
		return conv
	}
	enviar := func(conv uuid.UUID, texto string) (int, string) {
		st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/messages", map[string]any{"body": texto})
		return st, string(corpo)
	}

	agora := conversaQueEscreveuHa("igsid-agora", time.Hour)
	if st, corpo := enviar(agora, "oi, tudo bem?"); st != http.StatusCreated {
		t.Fatalf("resposta dentro das 24h = %d — %s", st, corpo)
	}
	if corpo := s.Instagram.Em("/v25.0/" + igDaLoja + "/messages")[0].JSON(t); corpo["tag"] != nil {
		t.Errorf("dentro das 24h a resposta saiu com marca: %v", corpo)
	}

	ontem := conversaQueEscreveuHa("igsid-ontem", 30*time.Hour)
	if st, corpo := enviar(ontem, "voltando ao seu pedido"); st != http.StatusCreated {
		t.Fatalf("resposta humana depois de 24h = %d — %s", st, corpo)
	}
	envios := s.Instagram.Em("/v25.0/" + igDaLoja + "/messages")
	if corpo := envios[len(envios)-1].JSON(t); corpo["tag"] != "HUMAN_AGENT" || corpo["messaging_type"] != "MESSAGE_TAG" {
		t.Errorf("resposta humana depois de 24h saiu sem a marca: %v", corpo)
	}

	semana := conversaQueEscreveuHa("igsid-semana", 8*24*time.Hour)
	if st, corpo := enviar(semana, "oi?"); st != http.StatusBadRequest || !strings.Contains(corpo, "7 dias") {
		t.Errorf("resposta depois de 7 dias = %d — %s", st, corpo)
	}

	// A mensagem automática que esperava na fila perde a janela: cancela na
	// vez dela. É outra conversa: a de "ontem" o atendente acabou de assumir,
	// e a fila cancelaria por isso antes de olhar a janela. Entra na fila
	// dentro da janela; recuar a fala do lead é o tempo passando enquanto ela
	// espera.
	semResposta := conversaQueEscreveuHa("igsid-sem-resposta", time.Hour)
	enfileirar(t, s, semResposta, "lembrete da promoção", time.Now())
	mustExec(t, s.DB, `UPDATE messages SET created_at = now() - interval '30 hours' WHERE conversation_id=$1`, semResposta)
	esvaziarFila(t, s, quintaDezHoras)
	var status, motivo string
	_ = s.DB.QueryRow(ctx, `SELECT status, motivo FROM envios_automaticos WHERE conversation_id=$1`, semResposta).Scan(&status, &motivo)
	if status != "cancelado" || !strings.Contains(motivo, "janela de 24 horas") {
		t.Errorf("automática fora da janela = %s (%s)", status, motivo)
	}

	st, corpo := s.fazerMultipart("/accounts/"+s.ContaID.String()+"/conversations/"+agora.String()+"/audio", "nota.ogg", oggDeTeste(2))
	if st != http.StatusBadRequest || !strings.Contains(string(corpo), "áudio pelo painel") {
		t.Errorf("áudio do painel no Instagram = %d — %s", st, corpo)
	}

	mustExec(t, s.DB, `UPDATE instagram_contas SET status='expirada' WHERE id=$1`, ig)
	if st, corpo := enviar(agora, "ainda aí?"); st != http.StatusBadRequest || !strings.Contains(corpo, "desconectado") {
		t.Errorf("envio com a conta expirada = %d — %s", st, corpo)
	}
}
