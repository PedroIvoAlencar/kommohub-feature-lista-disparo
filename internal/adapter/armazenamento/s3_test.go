package armazenamento

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// A conferência de dono é a tranca que separa um cliente do outro. Ela é testada
// sem AWS de propósito: é lógica pura, e é justamente a parte cujo defeito não
// aparece em teste de integração feliz — só quando um cliente vê o arquivo de
// outro.
func TestChaveDeOutraContaERecusada(t *testing.T) {
	s := &S3{bucket: "irrelevante"}
	a, b := uuid.New(), uuid.New()

	// As pastas passam pela mesma tranca: áudio e anexo de conversa são tão
	// dado de cliente quanto foto de produto.
	for _, pasta := range []string{pastaProdutos, pastaAudios, pastaAnexos} {
		minha := prefixoDaConta(pasta, a) + "arquivo.pdf"
		if err := s.conferirDono(a, minha); err != nil {
			t.Errorf("a conta foi recusada na própria chave em %s: %v", pasta, err)
		}
		if err := s.conferirDono(b, minha); err == nil {
			t.Errorf("a conta B assinaria a mídia da conta A em %s", pasta)
		}

		// Prefixo que só COMEÇA parecido não vale: sem a barra final, a conta
		// "abc" alcançaria a pasta de "abcd".
		if !strings.HasSuffix(prefixoDaConta(pasta, a), "/") {
			t.Errorf("o prefixo da conta em %s precisa terminar em barra", pasta)
		}
	}

	for _, torta := range []string{
		"produtos/../outra/arquivo.pdf",
		"audios/../outra/gravacao.ogg",
		prefixoDaConta(pastaProdutos, a) + "../" + b.String() + "/arquivo.pdf",
		prefixoDaConta(pastaAudios, a) + "../" + b.String() + "/gravacao.ogg",
		prefixoDaConta(pastaAnexos, a) + "../" + b.String() + "/contrato.pdf",
		"anexos/" + b.String() + "/contrato.pdf",
		"arquivo.pdf",
		"",
	} {
		if err := s.conferirDono(a, torta); err == nil {
			t.Errorf("chave torta aceita: %q", torta)
		}
	}
}

// TestExtensaoDeAudioSegueOFormato: o sufixo do arquivo é o que o provedor e o
// navegador olham para decidir se sabem tocar. Errar aqui é entregar uma nota
// de voz que ninguém abre.
func TestExtensaoDeAudioSegueOFormato(t *testing.T) {
	casos := map[string]string{
		"audio/ogg; codecs=opus":  ".ogg",
		"audio/webm;codecs=opus":  ".webm",
		"audio/mpeg":              ".mp3",
		"audio/mp4":               ".m4a",
		"audio/wav":               ".wav",
		"":                        ".ogg", // padrão: o WhatsApp manda ogg/opus
		"application/octet-strea": ".ogg",
	}
	for mime, querido := range casos {
		if got := extensaoDeAudio(mime); got != querido {
			t.Errorf("extensaoDeAudio(%q) = %q, queria %q", mime, got, querido)
		}
	}
}

// TestSoMidiaSeguraAbreNoNavegador: o anexo vem de quem quer que seja — o lead
// manda o que quiser. Só o que o navegador exibe sem executar nada abre
// inline; HTML e SVG (que carrega script) descem como download.
func TestSoMidiaSeguraAbreNoNavegador(t *testing.T) {
	for tipo, abre := range map[string]bool{
		"image/png":               true,
		"image/jpeg":              true,
		"video/mp4":               true,
		"application/pdf":         true,
		"image/svg+xml":           false,
		"text/html":               false,
		"application/xhtml+xml":   false,
		"application/zip":         false,
		"":                        false,
		"IMAGE/PNG; charset=bin":  true,
		"application/octet-strea": false,
	} {
		if got := abreNoNavegador(tipo); got != abre {
			t.Errorf("abreNoNavegador(%q) = %v, queria %v", tipo, got, abre)
		}
	}
}

// TestExtensaoDoAnexoSemNome: a foto colada no painel e a mídia do lead chegam
// sem nome — a extensão sai do tipo, e é por ela que o provedor e o navegador
// reconhecem o arquivo.
func TestExtensaoDoAnexoSemNome(t *testing.T) {
	for tipo, ext := range map[string]string{
		"image/jpeg":      ".jpg",
		"image/png":       ".png",
		"video/quicktime": ".mov",
		"application/pdf": ".pdf",
		"application/zip": "",
	} {
		if got := extensaoDoTipo(tipo); got != ext {
			t.Errorf("extensaoDoTipo(%q) = %q, queria %q", tipo, got, ext)
		}
	}
}
