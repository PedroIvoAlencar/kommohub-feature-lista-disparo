package handlers

import (
	"context"
	"testing"
	"time"
)

// O caso da Sonhar de 16/10/2026: o número volta a entregar depois de dias
// fora, e o João, que estava no meio de uma compra com a atendente pelo
// celular, escreve. Para nós a conversa é nova; o aparelho sabe que a equipe
// já falava com ele. A conversa precisa nascer com a equipe — a IA não entra.

func conversaDoTelefone(t *testing.T, s *suite, fone string) (humano bool, status string) {
	t.Helper()
	if err := s.DB.QueryRow(context.Background(),
		`SELECT human, status FROM conversations WHERE account_id=$1 AND phone=$2`, s.ContaID, fone).Scan(&humano, &status); err != nil {
		t.Fatalf("conversa de %s: %v", fone, err)
	}
	return humano, status
}

func falaNoAparelho(texto string, deNos, pelaAPI bool, quando time.Time) map[string]any {
	return map[string]any{
		"fromMe":           deNos,
		"wasSentByApi":     pelaAPI,
		"text":             texto,
		"messageTimestamp": quando.UnixMilli(),
	}
}

func TestEquipeQueJaAtendiaNoAparelhoFicaComAConversa_Aceitacao(t *testing.T) {
	agora := time.Now()

	t.Run("atendente falou pelo celular antes de a conversa existir para nós", func(t *testing.T) {
		s := novaSuite(t, comWhatsApp())
		const fone = "558396717986"
		// O que o aparelho guarda, do mais novo para o mais antigo: a atendente
		// mandou os preços pelo celular enquanto o webhook não entregava.
		s.WhatsApp.chatNoAparelho(fone+"@s.whatsapp.net",
			falaNoAparelho("Esse é o valor do Esquenta Black 🤩", true, false, agora.Add(-20*time.Minute)),
			falaNoAparelho("quanto fica o queen?", false, false, agora.Add(-25*time.Minute)),
		)

		leadEscreve(t, s, fone+"@s.whatsapp.net", "João", "esses valores já são do Esquenta Black?", false)

		if humano, status := conversaDoTelefone(t, s, fone); !humano || status != "human" {
			t.Fatalf("conversa human=%v status=%q; a equipe já atendia — a conversa devia ficar com ela", humano, status)
		}
		if len(s.Log.Linhas("a equipe já atendia este lead pelo aparelho")) != 1 {
			t.Error("a decisão precisa ficar no log, para o operador achar por que a IA não falou")
		}
		s.WhatsApp.NenhumaEm(t, "/send/text")
	})

	t.Run("aparelho sem fala da equipe: a IA segue atendendo", func(t *testing.T) {
		s := novaSuite(t, comWhatsApp())
		const fone = "558399990001"
		// A fala nossa que existe saiu pela API (a IA, o painel): não é a
		// equipe digitando.
		s.WhatsApp.chatNoAparelho(fone+"@s.whatsapp.net",
			falaNoAparelho("Oi! Posso te ajudar com o colchão?", true, true, agora.Add(-time.Hour)),
		)

		leadEscreve(t, s, fone+"@s.whatsapp.net", "Maria", "oi, quero um orçamento", false)

		if humano, _ := conversaDoTelefone(t, s, fone); humano {
			t.Fatal("sem fala da equipe no aparelho, a conversa é da IA")
		}
		s.WhatsApp.UmaEm(t, "/message/find")
	})

	t.Run("conversa ativa não pergunta ao aparelho a cada mensagem", func(t *testing.T) {
		s := novaSuite(t, comWhatsApp())
		const fone = "558399990002"
		leadEscreve(t, s, fone+"@s.whatsapp.net", "Ana", "oi", false)
		// Fala da equipe que o aparelho tem mas que é ANTERIOR ao que já
		// ouvimos não muda nada — e, com a conversa ativa há segundos, nem
		// chegamos a perguntar.
		s.WhatsApp.chatNoAparelho(fone+"@s.whatsapp.net",
			falaNoAparelho("bom dia!", true, false, agora.Add(-48*time.Hour)),
		)
		leadEscreve(t, s, fone+"@s.whatsapp.net", "Ana", "tem o casal?", false)

		if humano, _ := conversaDoTelefone(t, s, fone); humano {
			t.Fatal("fala antiga da equipe não pode tirar a conversa da IA")
		}
		s.WhatsApp.UmaEm(t, "/message/find") // só a da primeira mensagem
	})
}
