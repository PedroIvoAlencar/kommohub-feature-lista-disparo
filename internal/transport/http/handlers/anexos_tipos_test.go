package handlers

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
)

// TestDetectarTipoPelaMarcaDoContainer: o mesmo contêiner ISO guarda o vídeo
// do celular, a foto do iPhone e o áudio M4A — a foto não pode ir como vídeo.
func TestDetectarTipoPelaMarcaDoContainer(t *testing.T) {
	ftyp := func(marca string) []byte { return []byte("\x00\x00\x00\x18ftyp" + marca + "\x00\x00\x00\x00") }
	for nome, c := range map[string]struct {
		dados []byte
		tipo  string
	}{
		"mp4 do celular": {ftyp("isom"), "video/mp4"},
		"mp4 mp42":       {ftyp("mp42"), "video/mp4"},
		"quicktime":      {ftyp("qt  "), "video/quicktime"},
		"foto do iPhone": {ftyp("heic"), "image/heic"},
		"heif mif1":      {ftyp("mif1"), "image/heic"},
		"avif":           {ftyp("avif"), "image/avif"},
		"áudio m4a":      {ftyp("M4A "), "audio/mp4"},
		"webm":           {[]byte("\x1a\x45\xdf\xa3-webm"), "video/webm"},
		"gif":            {[]byte("GIF89a-anima"), "image/gif"},
		"jpeg":           {jpegDeTeste, "image/jpeg"},
		"png":            {pngDeTeste, "image/png"},
		"pdf":            {pdfDeTeste, "application/pdf"},
		"planilha":       {xlsxDeTeste, ""},
	} {
		if got := detectarTipo(c.dados); got != c.tipo {
			t.Errorf("%s: detectarTipo = %q, queria %q", nome, got, c.tipo)
		}
	}
}

// TestClassificarAnexoPorCanal: como cada tipo sai em cada canal, e o que o
// Instagram recusa. Mídia só é mídia quando o CONTEÚDO confirma.
func TestClassificarAnexoPorCanal(t *testing.T) {
	for _, c := range []struct {
		canal      janela.Canal
		tipo       string
		doConteudo bool
		tamanho    int
		mensagem   gen.MessageType
		recusa     string
	}{
		{janela.WhatsApp, "image/png", true, 100, gen.MessageTypeImage, ""},
		{janela.WhatsApp, "image/jpeg", true, 100, gen.MessageTypeImage, ""},
		{janela.WhatsApp, "video/mp4", true, 100, gen.MessageTypeVideo, ""},
		{janela.WhatsApp, "video/quicktime", true, 100, gen.MessageTypeDocument, ""},
		{janela.WhatsApp, "image/heic", true, 100, gen.MessageTypeDocument, ""},
		{janela.WhatsApp, "image/webp", true, 100, gen.MessageTypeDocument, ""},
		{janela.WhatsApp, "application/pdf", true, 100, gen.MessageTypeDocument, ""},
		{janela.WhatsApp, "application/zip", false, 100, gen.MessageTypeDocument, ""},
		{janela.WhatsApp, "image/png", false, 100, gen.MessageTypeDocument, ""},
		{janela.Instagram, "image/jpeg", true, 8 << 20, gen.MessageTypeImage, ""},
		{janela.Instagram, "image/png", true, 8<<20 + 1, "", "até 8 MB"},
		{janela.Instagram, "video/quicktime", true, 100, gen.MessageTypeVideo, ""},
		{janela.Instagram, "video/webm", true, 100, gen.MessageTypeVideo, ""},
		{janela.Instagram, "application/pdf", true, 100, gen.MessageTypeDocument, ""},
		{janela.Instagram, "application/pdf", false, 100, "", "só vão imagens"},
		{janela.Instagram, "image/webp", true, 100, "", "só vão imagens"},
		{janela.Instagram, "application/zip", false, 100, "", "só vão imagens"},
	} {
		got, err := classificarAnexo(c.canal, c.tipo, c.doConteudo, c.tamanho, "arquivo")
		switch {
		case c.recusa != "" && (err == nil || !strings.Contains(err.Error(), c.recusa)):
			t.Errorf("%s %s (conteúdo %v): queria recusa %q, veio %v", c.canal, c.tipo, c.doConteudo, c.recusa, err)
		case c.recusa == "" && (err != nil || got.mensagem != c.mensagem):
			t.Errorf("%s %s (conteúdo %v) = %v %v; queria %s", c.canal, c.tipo, c.doConteudo, got.mensagem, err, c.mensagem)
		}
	}
}

// TestNomeParaExibir: sem caminho, sem controle, cortado por caractere — e o
// arquivo sem nome ganha um.
func TestNomeParaExibir(t *testing.T) {
	for bruto, quer := range map[string]string{
		`C:\Users\ana\Desktop\Proposta.pdf`: "Proposta.pdf",
		"pasta/sub/foto.png":                "foto.png",
		"  contrato\x00\x1f.pdf  ":          "contrato.pdf",
	} {
		if got := nomeParaExibir(bruto, ""); got != quer {
			t.Errorf("nomeParaExibir(%q) = %q, queria %q", bruto, got, quer)
		}
	}
	if got := nomeParaExibir("", "image/jpeg"); got != "arquivo.jpg" {
		t.Errorf("sem nome = %q", got)
	}
	longo := strings.Repeat("ç", 200) + ".pdf"
	got := nomeParaExibir(longo, "")
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != tetoDoNome || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("nome longo = %q (%d caracteres, válido %v)", got, utf8.RuneCountInString(got), utf8.ValidString(got))
	}
}
