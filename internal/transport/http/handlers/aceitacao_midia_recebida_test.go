package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// cdnDeTeste serve arquivos como o CDN da Meta, contando quantas vezes cada
// um foi buscado. Caminho que não está no mapa é 404 — o link que expirou.
type cdnDeTeste struct {
	URL      string
	mu       sync.Mutex
	arquivos map[string][]byte
	buscas   map[string]int
}

func servidorCDN(t *testing.T, arquivos map[string][]byte) *cdnDeTeste {
	t.Helper()
	c := &cdnDeTeste{arquivos: arquivos, buscas: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.buscas[r.URL.Path]++
		dados, ok := c.arquivos[r.URL.Path]
		c.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(dados)
	}))
	t.Cleanup(srv.Close)
	c.URL = srv.URL
	return c
}

func (c *cdnDeTeste) Buscas(caminho string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buscas[caminho]
}

// midiaDaMensagem é o que a thread guarda do arquivo de uma mensagem.
type midiaDaMensagem struct {
	tipo, corpo, chave, url, mime, nome string
}

func midiaPorExterno(t *testing.T, s *suite, externo string) midiaDaMensagem {
	t.Helper()
	var m midiaDaMensagem
	if err := s.DB.QueryRow(context.Background(), `SELECT type, body, media_key, media_url, media_mime, media_name FROM messages WHERE external_id=$1`, externo).
		Scan(&m.tipo, &m.corpo, &m.chave, &m.url, &m.mime, &m.nome); err != nil {
		t.Fatalf("mensagem %s: %v", externo, err)
	}
	return m
}

// TestMidiaRecebidaDoInstagram_Aceitacao: a foto, o vídeo e o PDF que o lead
// manda no Direct são guardados na pasta de anexos e deixam de depender do
// link do CDN, que expira. Cada anexo de uma DM vira uma mensagem — antes só o
// primeiro entrava. O link que não baixa fica como estava; a mídia da menção
// em story nunca é buscada (regra da Meta); a reentrega não baixa de novo.
func TestMidiaRecebidaDoInstagram_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram(), comMidia())
	ctx := context.Background()
	instagramConectado(t, s)
	cdn := servidorCDN(t, map[string][]byte{
		"/foto.jpg": jpegDeTeste, "/sala.png": pngDeTeste, "/tabela.pdf": pdfDeTeste,
		"/grande.jpg":    append(append([]byte{}, jpegDeTeste...), make([]byte, 16<<20)...),
		"/resposta1.jpg": jpegDeTeste, "/resposta2.png": pngDeTeste,
	})
	anexos := func(itens ...[2]string) map[string]any {
		var l []any
		for _, i := range itens {
			l = append(l, map[string]any{"type": i[0], "payload": map[string]any{"url": cdn.URL + i[1]}})
		}
		return map[string]any{"attachments": l}
	}
	entregar := func(id, texto string, extra map[string]any) {
		t.Helper()
		if st := metaEntrega(t, s, dmDoLead("igsid-fotos", id, texto, extra), segredoDoAppDeTeste); st != http.StatusOK {
			t.Fatalf("webhook = %d", st)
		}
		s.Srv.midiaRecebida.Wait()
	}

	duas := mid()
	entregar(duas, "olha essas", anexos([2]string{"image", "/foto.jpg"}, [2]string{"image", "/sala.png"}))
	primeira, segunda := midiaPorExterno(t, s, duas), midiaPorExterno(t, s, duas+":1")
	if primeira.tipo != "image" || primeira.corpo != "olha essas" || !strings.HasPrefix(primeira.chave, "anexos/"+s.ContaID.String()+"/") ||
		primeira.url != "" || primeira.mime != "image/jpeg" {
		t.Errorf("primeira foto = %+v", primeira)
	}
	if segunda.tipo != "image" || segunda.corpo != "" || segunda.mime != "image/png" || segunda.chave == "" {
		t.Errorf("segunda foto = %+v", segunda)
	}
	if o, ok := s.S3.Objeto(segunda.chave); !ok || !bytes.Equal(o.Dados, pngDeTeste) {
		t.Errorf("a segunda foto no bucket = %v", ok)
	}

	pdf := mid()
	entregar(pdf, "", anexos([2]string{"file", "/tabela.pdf"}))
	// O Direct não diz o nome do arquivo: a mensagem fica sem nome, e só o
	// download ganha um.
	if m := midiaPorExterno(t, s, pdf); m.tipo != "document" || m.chave == "" || m.nome != "" || m.mime != "application/pdf" {
		t.Errorf("PDF = %+v", m)
	}

	expirou := mid()
	entregar(expirou, "", anexos([2]string{"image", "/expirou.jpg"}))
	if m := midiaPorExterno(t, s, expirou); m.chave != "" || m.url != cdn.URL+"/expirou.jpg" {
		t.Errorf("link que não baixa = %+v; queria o link como estava", m)
	}

	grande := mid()
	entregar(grande, "", anexos([2]string{"image", "/grande.jpg"}))
	if m := midiaPorExterno(t, s, grande); m.chave != "" || m.url != cdn.URL+"/grande.jpg" {
		t.Errorf("foto acima de 16 MB = %+v; queria só o link", m)
	}

	mencao := mid()
	entregar(mencao, "", anexos([2]string{"story_mention", "/mencao.jpg"}, [2]string{"story_mention", "/mencao2.jpg"}))
	if n := cdn.Buscas("/mencao.jpg") + cdn.Buscas("/mencao2.jpg"); n != 0 {
		t.Errorf("a mídia da menção em story foi buscada %d vez(es)", n)
	}
	var linhasDaMencao int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE external_id LIKE $1 || '%'`, mencao).Scan(&linhasDaMencao)
	if linhasDaMencao != 1 {
		t.Errorf("a menção em story virou %d mensagens; queria só o aviso", linhasDaMencao)
	}

	// A equipe responde pelo app do Instagram com duas fotos: as duas entram.
	resposta := mid()
	if err := s.Srv.ProcessarEventoInstagram(ctx, s.ContaID, conversation.EventoInstagram{
		Tipo: conversation.EventoMensagemInstagram, ContaIG: igDaLoja, De: igDaLoja, Para: "igsid-fotos",
		IDExterno: conversation.IDExterno(resposta), Eco: true, Em: time.Now(),
		Anexos: []conversation.AnexoInstagram{{Tipo: "image", URL: cdn.URL + "/resposta1.jpg"}, {Tipo: "image", URL: cdn.URL + "/resposta2.png"}},
	}); err != nil {
		t.Fatal(err)
	}
	s.Srv.midiaRecebida.Wait()
	if a, b := midiaPorExterno(t, s, resposta), midiaPorExterno(t, s, resposta+":1"); a.chave == "" || b.chave == "" || b.mime != "image/png" {
		t.Errorf("resposta pelo app com duas fotos = %+v / %+v", a, b)
	}

	entregar(duas, "olha essas", anexos([2]string{"image", "/foto.jpg"}, [2]string{"image", "/sala.png"}))
	if n := cdn.Buscas("/foto.jpg"); n != 1 {
		t.Errorf("a reentrega baixou a foto de novo: %d buscas", n)
	}

	// Na thread, a foto sai pelo link assinado do bucket, que baixa de fato.
	var conv uuid.UUID
	_ = s.DB.QueryRow(ctx, `SELECT conversation_id FROM messages WHERE external_id=$1`, duas).Scan(&conv)
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/messages", nil)
	var pagina gen.MessagePage
	_ = json.Unmarshal(corpo, &pagina)
	achou := false
	for _, m := range pagina.Items {
		if m.ExternalID != nil && *m.ExternalID == duas && m.MediaURL != nil {
			achou = true
			resp, err := http.Get(*m.MediaURL)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if !bytes.Equal(b, jpegDeTeste) {
				t.Errorf("o link da thread baixou outra coisa (%d)", resp.StatusCode)
			}
		}
	}
	if st != http.StatusOK || !achou {
		t.Errorf("thread = %d; a foto não veio com link", st)
	}
}

// uazapiEntrega faz o webhook de uma mensagem com mídia, como o uazapi manda.
func uazapiEntrega(t *testing.T, s *suite, id, tipo, texto string, conteudo map[string]any) {
	t.Helper()
	msg := map[string]any{
		"id": id, "sender": "5583900160001@s.whatsapp.net", "senderName": "Lia",
		"messageType": tipo, "text": texto, "fromMe": false, "messageTimestamp": time.Now().UnixMilli(),
	}
	if conteudo != nil {
		msg["content"] = conteudo
	}
	b, _ := json.Marshal(map[string]any{"EventType": "messages", "message": msg})
	var p gen.WebhookPayload
	_ = json.Unmarshal(b, &p)
	if _, err := s.Srv.ProcessarEventoWhatsApp(context.Background(), s.ContaID, p); err != nil {
		t.Fatalf("ingestão: %v", err)
	}
	s.Srv.midiaRecebida.Wait()
}

// TestMidiaRecebidaDoWhatsApp_Aceitacao: a imagem, o vídeo e o documento que o
// lead manda pelo WhatsApp passam a aparecer na conversa — antes entravam sem
// arquivo, e o vídeo como texto vazio. O documento leva o nome com que o lead
// mandou, e a IA sabe o que chegou. O que o uazapi não entrega fica sem
// arquivo, como era.
func TestMidiaRecebidaDoWhatsApp_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comMidia())
	ctx := context.Background()
	prefixo := "wamid-" + s.ContaID.String()[:8] + "-"
	mp4 := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00-video")
	// O provedor nem sempre diz o tipo certo: o conteúdo decide.
	s.WhatsApp.oferecerMidia(prefixo+"img", jpegDeTeste, "application/octet-stream")
	s.WhatsApp.oferecerMidia(prefixo+"vid", mp4, "video/mp4")
	s.WhatsApp.oferecerMidia(prefixo+"doc", xlsxDeTeste, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	s.WhatsApp.oferecerMidia(prefixo+"fig", webpDeTeste, "image/webp")

	uazapiEntrega(t, s, prefixo+"img", "ImageMessage", "olha a parede", nil)
	uazapiEntrega(t, s, prefixo+"vid", "VideoMessage", "", nil)
	uazapiEntrega(t, s, prefixo+"doc", "DocumentMessage", "", map[string]any{"FileName": "Orçamento Março.xlsx", "mimetype": "application/vnd.ms-excel"})
	uazapiEntrega(t, s, prefixo+"sumiu", "DocumentMessage", "", map[string]any{"fileName": "contrato.pdf"})
	uazapiEntrega(t, s, prefixo+"fig", "StickerMessage", "", nil)
	if fig := midiaPorExterno(t, s, prefixo+"fig"); fig.tipo != "image" || fig.mime != "image/webp" || fig.chave == "" {
		t.Errorf("figurinha = %+v; queria imagem guardada", fig)
	}

	img, vid, doc, sumiu := midiaPorExterno(t, s, prefixo+"img"), midiaPorExterno(t, s, prefixo+"vid"), midiaPorExterno(t, s, prefixo+"doc"), midiaPorExterno(t, s, prefixo+"sumiu")
	if img.tipo != "image" || img.corpo != "olha a parede" || img.mime != "image/jpeg" || !strings.HasPrefix(img.chave, "anexos/") {
		t.Errorf("imagem = %+v", img)
	}
	if vid.tipo != "video" || vid.mime != "video/mp4" || vid.chave == "" {
		t.Errorf("vídeo = %+v", vid)
	}
	if doc.tipo != "document" || doc.nome != "Orçamento Março.xlsx" || doc.chave == "" {
		t.Errorf("documento = %+v", doc)
	}
	if o, ok := s.S3.Objeto(doc.chave); !ok || !bytes.Equal(o.Dados, xlsxDeTeste) || !strings.Contains(o.Disposicao, "attachment") {
		t.Errorf("documento no bucket = %v %+v", ok, o)
	}
	if sumiu.tipo != "document" || sumiu.chave != "" || sumiu.nome != "contrato.pdf" {
		t.Errorf("documento que o uazapi não entregou = %+v", sumiu)
	}

	var conv uuid.UUID
	_ = s.DB.QueryRow(ctx, `SELECT conversation_id FROM messages WHERE external_id=$1`, prefixo+"doc").Scan(&conv)
	var historico []string
	for _, f := range s.Srv.historicoParaLLM(ctx, s.ContaID, conv) {
		historico = append(historico, f.Texto)
	}
	junto := strings.Join(historico, "\n")
	if !strings.Contains(junto, "[o lead enviou um documento: Orçamento Março.xlsx]") || !strings.Contains(junto, "[o lead enviou um vídeo]") ||
		!strings.Contains(junto, "[o lead enviou uma imagem] olha a parede") {
		t.Errorf("a IA não vê o que chegou:\n%s", junto)
	}
}

// TestMidiaRecebidaAnonimizadaNoMeio_Aceitacao: se a conversa é anonimizada
// enquanto o arquivo baixa, o arquivo não fica no bucket sem ninguém apontar
// para ele — e a mensagem anonimizada não ganha o arquivo de volta.
func TestMidiaRecebidaAnonimizadaNoMeio_Aceitacao(t *testing.T) {
	s := novaSuite(t, comMidia())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Téo", "5583900160002")
	var msg dbv1.Message
	if err := s.DB.QueryRow(ctx, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body) VALUES ($1,$2,'in','lead','image','[conteúdo removido a pedido do titular]') RETURNING id, conversation_id`,
		s.ContaID, conv).Scan(&msg.ID, &msg.ConversationID); err != nil {
		t.Fatal(err)
	}
	s.Srv.guardarMidiaRecebida(ctx, s.ContaID, msg, func(context.Context) ([]byte, string, error) { return jpegDeTeste, "image/jpeg", nil })
	s.Srv.midiaRecebida.Wait()
	var chave string
	_ = s.DB.QueryRow(ctx, `SELECT media_key FROM messages WHERE id=$1`, msg.ID).Scan(&chave)
	if chave != "" || len(s.S3.Chaves()) != 0 {
		t.Errorf("mensagem anonimizada ganhou %q, bucket %v", chave, s.S3.Chaves())
	}
}
