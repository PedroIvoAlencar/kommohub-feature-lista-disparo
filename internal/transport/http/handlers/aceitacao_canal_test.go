package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// contaDoInstagramDeTeste grava uma conta do Instagram conectada na conta da
// suíte e devolve o id dela.
func contaDoInstagramDeTeste(t *testing.T, s *suite) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.DB.QueryRow(context.Background(), `
		INSERT INTO instagram_contas (account_id, ig_user_id, usuario, token_ref)
		VALUES ($1, '17841400000000001', 'loja', 'token-ig-de-teste')
		ON CONFLICT (account_id, ig_user_id) DO UPDATE SET usuario = excluded.usuario
		RETURNING id`, s.ContaID).Scan(&id); err != nil {
		t.Fatalf("conta do Instagram: %v", err)
	}
	return id
}

// conversaDoInstagram cria a conversa de um lead do Instagram. chatID e fone
// simulam o que ela pode carregar depois (o telefone que o lead informou).
func conversaDoInstagram(t *testing.T, s *suite, igsid, chatID, fone string) uuid.UUID {
	t.Helper()
	conta := contaDoInstagramDeTeste(t, s)
	id := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, chat_id, canal, instagram_conta_id, instagram_usuario_id, instagram_usuario,
		contato_autorizado_em, contato_autorizado_origem)
		VALUES ($1,$2,'Lead do Instagram',$3,$4,'instagram',$5,$6,'lead.ig', now(), 'cadastro')`, id, s.ContaID, fone, chatID, conta, igsid)
	return id
}

func mensagensDaConversa(t *testing.T, s *suite, conv uuid.UUID) int {
	t.Helper()
	var n int
	_ = s.DB.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE conversation_id=$1`, conv).Scan(&n)
	return n
}

// TestWhatsAppNaoEntraNaConversaDoInstagram_Aceitacao: a conversa do Instagram
// que ganhou o telefone do lead não puxa o WhatsApp dele para dentro — pelo
// JID, pelo número exato ou pela grafia sem o nono dígito. A resposta sairia
// pelo Direct, fora da janela do Instagram.
func TestWhatsAppNaoEntraNaConversaDoInstagram_Aceitacao(t *testing.T) {
	casos := []struct {
		nome, chatDoIG, foneDoIG, jidQueEscreve string
	}{
		{"pelo JID", "558390011001@s.whatsapp.net", "", "558390011001@s.whatsapp.net"},
		{"pelo número exato", "", "5583900110002", "5583900110002@s.whatsapp.net"},
		{"pela grafia sem o nono dígito", "", "5583988110003", "558388110003@s.whatsapp.net"},
	}
	for i, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			s := novaSuite(t, comWhatsApp())
			ig := conversaDoInstagram(t, s, "igsid-"+string(rune('a'+i)), c.chatDoIG, c.foneDoIG)

			leadEscreve(t, s, c.jidQueEscreve, "Ana", "oi, agora pelo WhatsApp", false)

			if n := mensagensDaConversa(t, s, ig); n != 0 {
				t.Errorf("a mensagem do WhatsApp entrou na conversa do Instagram (%d mensagens)", n)
			}
			var wa uuid.UUID
			if err := s.DB.QueryRow(context.Background(),
				`SELECT id FROM conversations WHERE account_id=$1 AND canal='whatsapp'`, s.ContaID).Scan(&wa); err != nil {
				t.Fatalf("o WhatsApp não abriu conversa própria: %v", err)
			}
			if n := mensagensDaConversa(t, s, wa); n != 1 {
				t.Errorf("mensagens na conversa do WhatsApp = %d, queria 1", n)
			}
		})
	}
}

// TestConversaDoInstagramNuncaSaiPeloWhatsApp_Aceitacao: quem decide por onde
// a resposta sai é o canal da conversa, nunca o telefone. A conversa do
// Instagram que tem o telefone do lead não manda nada pelo WhatsApp — nem o
// atendente, nem a IA, nem a fila.
func TestConversaDoInstagramNuncaSaiPeloWhatsApp_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	conv := conversaDoInstagram(t, s, "igsid-1", "", "5583900110009")

	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/messages",
		map[string]any{"body": "oi, aqui é da loja"})
	if st != http.StatusBadRequest || !strings.Contains(string(corpo), "Instagram") {
		t.Errorf("atendente na conversa do Instagram = %d — %s; queria 400 dizendo que o Instagram ainda não envia", st, corpo)
	}

	s.Srv.enviarRespostaAgente(ctx, s.ContaID, buscarConv(t, s.DB, conv), "Olá! Posso ajudar?", false, "", ritmoInstantaneo)
	var gravada int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1 AND author='ai'`, conv).Scan(&gravada)
	if gravada != 1 {
		t.Errorf("a resposta da IA sem saída não ficou registrada na thread: %d", gravada)
	}

	// Dentro da janela do Instagram (o lead escreveu há uma hora), para a
	// mensagem entrar na fila e chegar à vez dela.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','oi', now() - interval '1 hour')`, s.ContaID, conv)
	enfileirar(t, s, conv, "promoção", time.Now())
	esvaziarFila(t, s, quintaDezHoras)
	var status, motivo string
	_ = s.DB.QueryRow(ctx, `SELECT status, motivo FROM envios_automaticos WHERE conversation_id=$1`, conv).Scan(&status, &motivo)
	if status != "cancelado" || !strings.Contains(motivo, "Instagram") {
		t.Errorf("fila da conversa do Instagram = %s (%s); queria cancelado pelo Instagram", status, motivo)
	}
	var falhas int
	_ = s.DB.QueryRow(ctx, `SELECT coalesce(max(falhas_seguidas), 0) FROM ritmo_dos_numeros WHERE account_id=$1`, s.ContaID).Scan(&falhas)
	if falhas != 0 {
		t.Errorf("o cancelamento contou como falha do número: %d", falhas)
	}

	if n := len(s.WhatsApp.Em("/send/text")) + len(s.WhatsApp.Em("/send/media")) + len(s.WhatsApp.Em("/message/presence")); n != 0 {
		t.Errorf("a conversa do Instagram saiu pelo WhatsApp: %d chamadas", n)
		for _, r := range s.WhatsApp.Todas() {
			t.Logf("chamada: %s %s %s", r.Metodo, r.Caminho, r.Corpo)
		}
	}
}
