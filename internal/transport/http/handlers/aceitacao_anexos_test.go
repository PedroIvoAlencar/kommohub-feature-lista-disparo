package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// TestAnexoNaThreadENaLGPD_Aceitacao: o anexo mora na pasta de anexos da
// conta, com o nome original no download; só imagem, vídeo e PDF abrem no
// navegador. A thread devolve o nome e um link assinado que de fato baixa o
// arquivo. Anonimizar tira o nome e o arquivo do bucket; apagar a conversa
// também tira o arquivo.
func TestAnexoNaThreadENaLGPD_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comMidia())
	ctx := context.Background()
	conta := s.ContaID.String()
	pdf := []byte("%PDF-1.7 proposta")

	chave, err := s.Srv.midia.GuardarAnexo(ctx, s.ContaID, "Proposta de Março.pdf", "application/pdf", pdf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(chave, "anexos/"+conta+"/") || !strings.HasSuffix(chave, ".pdf") {
		t.Errorf("chave do anexo = %q; queria anexos/<conta>/….pdf", chave)
	}
	o, ok := s.S3.Objeto(chave)
	if !ok || string(o.Dados) != string(pdf) || o.Tipo != "application/pdf" ||
		o.Disposicao != `inline; filename*=utf-8''Proposta%20de%20Mar%C3%A7o.pdf` {
		t.Errorf("objeto no bucket = %v %+v", ok, o)
	}
	pagina, err := s.Srv.midia.GuardarAnexo(ctx, s.ContaID, "pagina.html", "text/html", []byte("<script>alert(1)</script>"))
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := s.S3.Objeto(pagina); o.Disposicao != `attachment; filename=pagina.html` {
		t.Errorf("HTML abriria no navegador: %q", o.Disposicao)
	}

	anonimizar := novaConversaDeTeste(t, s, "Ana", "5583900140001")
	apagar := novaConversaDeTeste(t, s, "Bia", "5583900140002")
	outra, _ := s.Srv.midia.GuardarAnexo(ctx, s.ContaID, "foto.png", "image/png", []byte("png"))
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, media_key, media_mime, media_name) VALUES ($1,$2,'in','lead','document',$3,'application/pdf','Proposta de Março.pdf')`,
		s.ContaID, anonimizar, chave)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, media_key, media_mime, media_name) VALUES ($1,$2,'in','lead','image',$3,'image/png','foto.png')`,
		s.ContaID, apagar, outra)

	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations/"+anonimizar.String()+"/messages", nil)
	var msgs gen.MessagePage
	if err := json.Unmarshal(corpo, &msgs); st != http.StatusOK || err != nil || len(msgs.Items) != 1 {
		t.Fatalf("thread: %d %v — %s", st, err, corpo)
	}
	m := msgs.Items[0]
	if m.MediaName == nil || *m.MediaName != "Proposta de Março.pdf" || m.MediaURL == nil {
		t.Fatalf("mensagem do anexo = %+v", m)
	}
	resp, err := http.Get(*m.MediaURL)
	if err != nil {
		t.Fatal(err)
	}
	baixado, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(baixado) != string(pdf) {
		t.Errorf("o link assinado da thread baixou %d %q", resp.StatusCode, baixado)
	}

	if st, corpo := s.fazerJSON(http.MethodDelete, "/accounts/"+conta+"/conversations/"+anonimizar.String()+"/personal-data",
		map[string]any{"confirm": "+5583900140001", "reason": "pedido do titular"}); st != http.StatusOK {
		t.Fatalf("anonimizar: %d — %s", st, corpo)
	}
	var nome string
	_ = s.DB.QueryRow(ctx, `SELECT media_name FROM messages WHERE conversation_id=$1`, anonimizar).Scan(&nome)
	if nome != "" {
		t.Errorf("o nome do arquivo ficou depois de anonimizar: %q", nome)
	}
	if _, ok := s.S3.Objeto(chave); ok {
		t.Error("o anexo ficou no bucket depois de anonimizar")
	}

	if st, corpo := s.fazerJSON(http.MethodDelete, "/accounts/"+conta+"/conversations/"+apagar.String()+"/data", nil); st >= 300 {
		t.Fatalf("apagar a conversa: %d — %s", st, corpo)
	}
	if _, ok := s.S3.Objeto(outra); ok {
		t.Error("o anexo ficou no bucket depois de apagar a conversa")
	}
}

// arquivoDeTeste é uma parte de arquivo do multipart.
type arquivoDeTeste struct {
	nome, tipo string
	dados      []byte
}

// Conteúdos com os bytes iniciais de cada formato — é pelo conteúdo que o
// servidor reconhece o tipo.
var (
	pngDeTeste  = []byte("\x89PNG\r\n\x1a\n-foto-da-sala")
	jpegDeTeste = []byte("\xff\xd8\xff\xe0-foto")
	pdfDeTeste  = []byte("%PDF-1.7 proposta")
	xlsxDeTeste = []byte("PK\x03\x04-planilha")
	webpDeTeste = []byte("RIFF\x00\x00\x00\x00WEBPVP8 -figura")
)

// enviarAnexos faz o POST multipart como o painel faz: a chave na query, os
// campos e os arquivos no corpo. camposDepois põe a legenda depois dos
// arquivos — a ordem das partes não é garantida.
func enviarAnexos(t *testing.T, s *suite, conv uuid.UUID, chave string, campos map[string]string, arquivos []arquivoDeTeste, camposDepois bool) (int, []byte) {
	t.Helper()
	var corpo bytes.Buffer
	w := multipart.NewWriter(&corpo)
	escreverCampos := func() {
		for k, v := range campos {
			if err := w.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !camposDepois {
		escreverCampos()
	}
	for _, a := range arquivos {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename=%q`, a.nome))
		h.Set("Content-Type", a.tipo)
		parte, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parte.Write(a.dados); err != nil {
			t.Fatal(err)
		}
	}
	if camposDepois {
		escreverCampos()
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	caminho := "/accounts/" + s.ContaID.String() + "/conversations/" + conv.String() + "/attachments?idempotency_key=" + url.QueryEscape(chave)
	req, err := http.NewRequest(http.MethodPost, s.HTTP.URL+caminho, &corpo)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", caminho, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func resultadoDeAnexos(t *testing.T, corpo []byte) gen.AttachmentSendResult {
	t.Helper()
	var r gen.AttachmentSendResult
	if err := json.Unmarshal(corpo, &r); err != nil {
		t.Fatalf("resposta do envio de anexos: %v — %s", err, corpo)
	}
	return r
}

// linhaDeAnexo é o que a thread guardou de cada parte do envio.
type linhaDeAnexo struct {
	tipo, corpo, chave, nome, externo, idem string
}

func linhasDoEnvio(t *testing.T, s *suite, conv uuid.UUID) []linhaDeAnexo {
	t.Helper()
	rows, err := s.DB.Query(context.Background(), `SELECT type, body, media_key, media_name, coalesce(external_id,''), idempotencia FROM messages
		WHERE conversation_id=$1 AND direction='out' ORDER BY created_at, id`, conv)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []linhaDeAnexo
	for rows.Next() {
		var l linhaDeAnexo
		if err := rows.Scan(&l.tipo, &l.corpo, &l.chave, &l.nome, &l.externo, &l.idem); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

// TestEnvioDeAnexosPeloWhatsApp_Aceitacao: três arquivos saem pelo uazapi na
// ordem — a foto como imagem, com a legenda; o PDF e a planilha como
// documento, com o nome. O uazapi baixa pela URL assinada exatamente o que
// subiu. Cada arquivo vira uma linha da thread com a chave em anexos/, o nome,
// o id do provedor e a chave do envio; a conversa passa para a equipe. O
// reenvio com a mesma chave não manda nada de novo. A IA vê o que foi.
func TestEnvioDeAnexosPeloWhatsApp_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comMidia())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Ana", "5583900150001")
	arquivos := []arquivoDeTeste{
		{"Foto da sala.png", "image/png", pngDeTeste},
		{"Proposta Março.pdf", "application/pdf", pdfDeTeste},
		{"planilha.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", xlsxDeTeste},
	}

	st, corpo := enviarAnexos(t, s, conv, "envio-0001", map[string]string{"caption": "Segue o material"}, arquivos, true)
	if st != http.StatusCreated {
		t.Fatalf("envio = %d — %s", st, corpo)
	}
	r := resultadoDeAnexos(t, corpo)
	if len(r.Messages) != 3 || len(r.Failed) != 0 {
		t.Fatalf("resultado = %d enviadas, %d falhas", len(r.Messages), len(r.Failed))
	}
	if r.Messages[1].MediaName == nil || *r.Messages[1].MediaName != "Proposta Março.pdf" || r.Messages[1].MediaURL == nil {
		t.Errorf("a resposta não traz o nome e a URL do PDF: %+v", r.Messages[1])
	}

	envios := s.WhatsApp.Em("/send/media")
	if len(envios) != 3 {
		t.Fatalf("envios de mídia = %d, queria 3", len(envios))
	}
	quer := []struct{ tipo, texto, doc string }{
		{"image", "Segue o material", ""},
		{"document", "", "Proposta Março.pdf"},
		{"document", "", "planilha.xlsx"},
	}
	for i, q := range quer {
		c := envios[i].JSON(t)
		texto, _ := c["text"].(string)
		doc, _ := c["docName"].(string)
		if c["type"] != q.tipo || texto != q.texto || doc != q.doc || c["number"] != "5583900150001" {
			t.Errorf("envio %d = %v; queria %+v", i, c, q)
		}
	}
	baixados := s.WhatsApp.Baixados()
	if len(baixados) != 3 || !bytes.Equal(baixados[0], pngDeTeste) || !bytes.Equal(baixados[1], pdfDeTeste) || !bytes.Equal(baixados[2], xlsxDeTeste) {
		t.Errorf("o uazapi baixou %d arquivos, não os enviados", len(baixados))
	}

	linhas := linhasDoEnvio(t, s, conv)
	if len(linhas) != 3 {
		t.Fatalf("linhas na thread = %d", len(linhas))
	}
	for i, l := range linhas {
		if !strings.HasPrefix(l.chave, "anexos/"+s.ContaID.String()+"/") || l.nome != arquivos[i].nome ||
			!strings.HasPrefix(l.externo, "wa-") || l.idem != fmt.Sprintf("envio-0001:%d", i) {
			t.Errorf("linha %d = %+v", i, l)
		}
		if _, ok := s.S3.Objeto(l.chave); !ok {
			t.Errorf("o arquivo da linha %d não está no bucket", i)
		}
	}
	if linhas[0].tipo != "image" || linhas[0].corpo != "Segue o material" || linhas[1].tipo != "document" || linhas[2].tipo != "document" {
		t.Errorf("tipos e legenda na thread = %+v", linhas)
	}
	var humana bool
	_ = s.DB.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conv).Scan(&humana)
	if !humana {
		t.Error("mandar arquivos pelo painel não passou a conversa para a equipe")
	}

	st, corpo = enviarAnexos(t, s, conv, "envio-0001", map[string]string{"caption": "Segue o material"}, arquivos, true)
	if st != http.StatusCreated || len(resultadoDeAnexos(t, corpo).Messages) != 3 || len(s.WhatsApp.Em("/send/media")) != 3 {
		t.Errorf("reenvio com a mesma chave = %d, %d envios de mídia; queria 201 e nada novo", st, len(s.WhatsApp.Em("/send/media")))
	}

	var historico []string
	for _, f := range s.Srv.historicoParaLLM(ctx, s.ContaID, conv) {
		historico = append(historico, f.Texto)
	}
	junto := strings.Join(historico, "\n")
	if !strings.Contains(junto, "[enviamos uma imagem: Foto da sala.png] Segue o material") ||
		!strings.Contains(junto, "[enviamos um documento: Proposta Março.pdf]") {
		t.Errorf("a IA não vê o que foi enviado:\n%s", junto)
	}
}

// TestEnvioDeAnexosRecusadoAntesDeSair_Aceitacao: o que recusa o envio é
// conferido antes do primeiro arquivo sair, e nada fica no bucket — mais de
// três arquivos, arquivo acima de 16 MB, arquivo vazio, legenda longa,
// conversa sem telefone, chave inválida e instalação sem armazenamento.
func TestEnvioDeAnexosRecusadoAntesDeSair_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comMidia())
	conv := novaConversaDeTeste(t, s, "Bia", "5583900150002")
	pdf := arquivoDeTeste{"a.pdf", "application/pdf", pdfDeTeste}

	for _, caso := range []struct {
		nome     string
		chave    string
		conv     uuid.UUID
		campos   map[string]string
		arquivos []arquivoDeTeste
		status   int
		trecho   string
	}{
		{"quatro arquivos", "recusa-0001", conv, nil, []arquivoDeTeste{pdf, pdf, pdf, pdf}, http.StatusBadRequest, "no máximo 3"},
		{"acima de 16 MB", "recusa-0002", conv, nil, []arquivoDeTeste{pdf, {"grande.pdf", "application/pdf", append([]byte("%PDF"), make([]byte, 16<<20)...)}}, http.StatusRequestEntityTooLarge, "passa de 16 MB"},
		{"vazio", "recusa-0003", conv, nil, []arquivoDeTeste{{"vazio.pdf", "application/pdf", nil}}, http.StatusBadRequest, "veio vazio"},
		{"legenda longa", "recusa-0004", conv, map[string]string{"caption": strings.Repeat("a", 1025)}, []arquivoDeTeste{pdf}, http.StatusBadRequest, "até 1024 caracteres"},
		{"sem arquivo", "recusa-0005", conv, map[string]string{"caption": "oi"}, nil, http.StatusBadRequest, "ao menos um arquivo"},
		{"chave inválida", "x", conv, nil, []arquivoDeTeste{pdf}, http.StatusBadRequest, ""},
		{"sem telefone", "recusa-0006", novaConversaDeTeste(t, s, "Sem fone", ""), nil, []arquivoDeTeste{pdf}, http.StatusBadRequest, "telefone"},
	} {
		st, corpo := enviarAnexos(t, s, caso.conv, caso.chave, caso.campos, caso.arquivos, false)
		if st != caso.status || !strings.Contains(string(corpo), caso.trecho) {
			t.Errorf("%s = %d — %s", caso.nome, st, corpo)
		}
	}
	if chaves := s.S3.Chaves(); len(chaves) != 0 {
		t.Errorf("recusas deixaram arquivos no bucket: %v", chaves)
	}
	s.WhatsApp.NenhumaEm(t, "/send/media")

	sem := novaSuite(t, comHTTP(), comWhatsApp())
	if st, corpo := enviarAnexos(t, sem, novaConversaDeTeste(t, sem, "Caio", "5583900150003"), "recusa-0007", nil, []arquivoDeTeste{pdf}, false); st != http.StatusFailedDependency ||
		!strings.Contains(string(corpo), "midia_sem_armazenamento") {
		t.Errorf("sem armazenamento = %d — %s", st, corpo)
	}
}

// TestEnvioDeAnexosComRecusaNoMeio_Aceitacao: o provedor recusa o segundo
// arquivo — o primeiro já saiu e fica; o recusado e o que vinha depois não
// saem, voltam em failed com o motivo e somem do bucket. Recusado o primeiro,
// nada saiu: é erro, sem linha na thread e sem arquivo no bucket.
func TestEnvioDeAnexosComRecusaNoMeio_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comMidia())
	conv := novaConversaDeTeste(t, s, "Duda", "5583900150004")
	recusado := arquivoDeTeste{"recusado.pdf", "application/pdf", []byte("%PDF-1.7 " + marcaDeArquivoRecusado)}

	st, corpo := enviarAnexos(t, s, conv, "meio-0001", nil, []arquivoDeTeste{
		{"foto.png", "image/png", pngDeTeste}, recusado, {"depois.pdf", "application/pdf", pdfDeTeste},
	}, false)
	if st != http.StatusCreated {
		t.Fatalf("envio = %d — %s", st, corpo)
	}
	r := resultadoDeAnexos(t, corpo)
	if len(r.Messages) != 1 || len(r.Failed) != 2 ||
		r.Failed[0].Index != 1 || r.Failed[0].FileName != "recusado.pdf" || !strings.Contains(r.Failed[0].Error, "não aceitou") ||
		r.Failed[1].Index != 2 || !strings.Contains(r.Failed[1].Error, "anterior") {
		t.Fatalf("resultado = %+v", r)
	}
	if n := len(s.WhatsApp.Em("/send/media")); n != 2 {
		t.Errorf("envios de mídia = %d; queria 2 (o terceiro não sai depois da recusa)", n)
	}
	if linhas := linhasDoEnvio(t, s, conv); len(linhas) != 1 || len(s.S3.Chaves()) != 1 || s.S3.Chaves()[0] != linhas[0].chave {
		t.Errorf("thread %v, bucket %v; queria só a foto nos dois", linhas, s.S3.Chaves())
	}

	outra := novaConversaDeTeste(t, s, "Edu", "5583900150005")
	st, corpo = enviarAnexos(t, s, outra, "meio-0002", nil, []arquivoDeTeste{recusado, {"depois.pdf", "application/pdf", pdfDeTeste}}, false)
	if st != http.StatusInternalServerError || !strings.Contains(string(corpo), "não aceitou o arquivo") {
		t.Errorf("recusa do primeiro = %d — %s", st, corpo)
	}
	if linhas := linhasDoEnvio(t, s, outra); len(linhas) != 0 || len(s.S3.Chaves()) != 1 {
		t.Errorf("recusa do primeiro deixou thread %v e bucket %v", linhas, s.S3.Chaves())
	}
}

// TestEnvioDeAnexosPeloInstagram_Aceitacao: no Instagram o texto sai antes,
// como mensagem, e cada arquivo sai como anexo que a Meta baixa. O eco de
// cada envio, com o id real, não duplica nada; e quando o eco chega e é
// gravado antes da resposta do envio, a linha do painel assume a dele em vez
// de falhar. Tipo que a Meta não aceita, imagem acima de 8 MB e janela
// fechada recusam antes de subir qualquer coisa.
func TestEnvioDeAnexosPeloInstagram_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram(), comMidia())
	ctx := context.Background()
	instagramConectado(t, s)
	conv := leadDoInstagramQueEscreveuHa(t, s, "igsid-anexo", time.Hour)
	mensagens := "/v25.0/" + igDaLoja + "/messages"

	st, corpo := enviarAnexos(t, s, conv, "insta-0001", map[string]string{"caption": "Olha só"}, []arquivoDeTeste{
		{"foto.jpg", "image/jpeg", jpegDeTeste}, {"contrato.pdf", "application/pdf", pdfDeTeste},
	}, false)
	if st != http.StatusCreated {
		t.Fatalf("envio = %d — %s", st, corpo)
	}
	if r := resultadoDeAnexos(t, corpo); len(r.Messages) != 3 || r.Messages[0].Type != gen.MessageTypeText {
		t.Fatalf("resultado = %+v", r)
	}
	chamadas := s.Instagram.Em(mensagens)
	if len(chamadas) != 3 {
		t.Fatalf("chamadas ao Direct = %d, queria 3", len(chamadas))
	}
	texto, _ := chamadas[0].JSON(t)["message"].(map[string]any)
	if texto["text"] != "Olha só" || texto["attachment"] != nil {
		t.Errorf("1ª chamada = %s; queria só o texto", chamadas[0].Corpo)
	}
	for i, tipo := range []string{"image", "file"} {
		m, _ := chamadas[i+1].JSON(t)["message"].(map[string]any)
		anexo, _ := m["attachment"].(map[string]any)
		if anexo == nil || anexo["type"] != tipo {
			t.Errorf("chamada %d = %s; queria anexo %s", i+2, chamadas[i+1].Corpo, tipo)
		}
	}
	if b := s.Instagram.Baixados(); len(b) != 2 || !bytes.Equal(b[0], jpegDeTeste) || !bytes.Equal(b[1], pdfDeTeste) {
		t.Errorf("a Meta baixou %d arquivos, não os enviados", len(b))
	}

	for _, l := range linhasDoEnvio(t, s, conv) {
		if err := s.Srv.ProcessarEventoInstagram(ctx, s.ContaID, conversation.EventoInstagram{
			Tipo: conversation.EventoMensagemInstagram, ContaIG: igDaLoja, De: igDaLoja, Para: "igsid-anexo",
			IDExterno: conversation.IDExterno(l.externo), Eco: true, Em: time.Now(),
			Anexos: []conversation.AnexoInstagram{{Tipo: "image", URL: "https://cdn.teste/eco.jpg"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(linhasDoEnvio(t, s, conv)); n != 3 {
		t.Errorf("depois dos ecos, %d mensagens de saída; queria as 3 do envio", n)
	}

	// A corrida: o eco do próximo envio chega e é gravado antes da resposta.
	proximo := fmt.Sprintf("ig-mid-%d", len(s.Instagram.Em(mensagens))+1)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, media_url, external_id) VALUES ($1,$2,'out','human','document','https://cdn.teste/eco.pdf',$3)`,
		s.ContaID, conv, proximo)
	if st, corpo := enviarAnexos(t, s, conv, "insta-0002", nil, []arquivoDeTeste{{"tabela.pdf", "application/pdf", pdfDeTeste}}, false); st != http.StatusCreated {
		t.Fatalf("envio com o eco já gravado = %d — %s", st, corpo)
	}
	var chave, nome, idem, cdn string
	var n int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE external_id=$1`, proximo).Scan(&n)
	_ = s.DB.QueryRow(ctx, `SELECT media_key, media_name, idempotencia, media_url FROM messages WHERE external_id=$1`, proximo).Scan(&chave, &nome, &idem, &cdn)
	if n != 1 || !strings.HasPrefix(chave, "anexos/") || nome != "tabela.pdf" || idem != "insta-0002:0" || cdn != "" {
		t.Errorf("linha do eco depois do envio: %d linhas, chave %q nome %q idem %q url %q", n, chave, nome, idem, cdn)
	}

	antes := len(s.S3.Chaves())
	for _, caso := range []struct {
		nome    string
		arquivo arquivoDeTeste
		trecho  string
	}{
		{"webp", arquivoDeTeste{"figura.webp", "image/webp", webpDeTeste}, "só vão imagens JPG ou PNG"},
		{"planilha", arquivoDeTeste{"planilha.xlsx", "application/vnd.ms-excel", xlsxDeTeste}, "Mande 'planilha.xlsx' em PDF"},
		// Diz que é JPEG, mas o conteúdo é uma planilha: o tipo declarado não vale.
		{"falsa imagem", arquivoDeTeste{"foto.jpg", "image/jpeg", xlsxDeTeste}, "só vão imagens JPG ou PNG"},
		{"imagem grande", arquivoDeTeste{"grande.jpg", "image/jpeg", append(append([]byte{}, jpegDeTeste...), make([]byte, 8<<20)...)}, "até 8 MB"},
	} {
		if st, corpo := enviarAnexos(t, s, conv, "insta-r-"+strings.ReplaceAll(caso.nome, " ", "-")+"-01", nil, []arquivoDeTeste{caso.arquivo}, false); st != http.StatusBadRequest ||
			!strings.Contains(string(corpo), caso.trecho) {
			t.Errorf("%s no Instagram = %d — %s", caso.nome, st, corpo)
		}
	}
	fechada := leadDoInstagramQueEscreveuHa(t, s, "igsid-fechada", 8*24*time.Hour)
	if st, corpo := enviarAnexos(t, s, fechada, "insta-0003", nil, []arquivoDeTeste{{"c.pdf", "application/pdf", pdfDeTeste}}, false); st != http.StatusBadRequest ||
		!strings.Contains(string(corpo), "7 dias") {
		t.Errorf("janela fechada = %d — %s", st, corpo)
	}
	if depois := len(s.S3.Chaves()); depois != antes {
		t.Errorf("recusas no Instagram deixaram %d arquivos no bucket", depois-antes)
	}
}

// TestEnvioDeAnexosSimultaneoComAMesmaChave_Aceitacao: o segundo pedido com a
// mesma chave, enquanto o primeiro ainda está saindo, não manda os arquivos de
// novo — ele não acharia nada gravado para devolver.
func TestEnvioDeAnexosSimultaneoComAMesmaChave_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comMidia())
	conv := novaConversaDeTeste(t, s, "Gil", "5583900150006")
	chegou, liberar := make(chan struct{}), make(chan struct{})
	s.WhatsApp.aoReceber = func(caminho string, n int) {
		if caminho == "/send/media" && n == 1 {
			close(chegou)
			<-liberar
		}
	}
	arquivos := []arquivoDeTeste{{"a.pdf", "application/pdf", pdfDeTeste}}
	primeiro := make(chan int, 1)
	go func() {
		st, _ := enviarAnexos(t, s, conv, "junto-0001", nil, arquivos, false)
		primeiro <- st
	}()
	<-chegou
	st, corpo := enviarAnexos(t, s, conv, "junto-0001", nil, arquivos, false)
	close(liberar)
	if st != http.StatusConflict || !strings.Contains(string(corpo), "envio_em_andamento") {
		t.Errorf("segundo pedido simultâneo = %d — %s", st, corpo)
	}
	if st := <-primeiro; st != http.StatusCreated {
		t.Errorf("primeiro pedido = %d", st)
	}
	if n := len(s.WhatsApp.Em("/send/media")); n != 1 {
		t.Errorf("envios de mídia = %d; queria 1", n)
	}
}

// pingaPingo entrega o corpo em pedaços com pausa — o upload pelo celular.
type pingaPingo struct {
	resto []byte
	pausa time.Duration
}

func (p *pingaPingo) Read(b []byte) (int, error) {
	if len(p.resto) == 0 {
		return 0, io.EOF
	}
	time.Sleep(p.pausa)
	n := copy(b, p.resto[:min(len(p.resto), 64)])
	p.resto = p.resto[n:]
	return n, nil
}

// TestUploadLentoPelaRotaDeAnexos_Aceitacao: com o servidor de produção lendo
// cada requisição por no máximo 300 ms, o envio de anexos que sobe devagar
// chega inteiro — a rota de verdade estende o prazo de quem sobe arquivo.
func TestUploadLentoPelaRotaDeAnexos_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comMidia())
	conv := novaConversaDeTeste(t, s, "Hel", "5583900150007")
	srv := httptest.NewUnstartedServer(s.HTTP.Config.Handler)
	srv.Config.ReadTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()

	var corpo bytes.Buffer
	w := multipart.NewWriter(&corpo)
	parte, _ := w.CreateFormFile("files", "lento.pdf")
	_, _ = parte.Write(append(append([]byte{}, pdfDeTeste...), bytes.Repeat([]byte("x"), 400)...))
	_ = w.Close()
	pausa := 800 * time.Millisecond / time.Duration(corpo.Len()/64+1)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/accounts/"+s.ContaID.String()+"/conversations/"+conv.String()+"/attachments?idempotency_key=lento-0001",
		&pingaPingo{resto: corpo.Bytes(), pausa: pausa})
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload lento: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("upload lento = %d — %s", resp.StatusCode, b)
	}
}
