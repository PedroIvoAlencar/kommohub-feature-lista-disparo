package handlers

import (
	"fmt"
	"mime"
	"mime/multipart"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// O que a equipe pode mandar pelo painel, e como cada arquivo sai por canal.

const (
	// maximoDeAnexos por envio: o bastante para "a proposta, o contrato e a
	// foto", pouco para virar despejo de arquivos na conversa do lead.
	maximoDeAnexos = 3

	// tetoDeAnexo é o mesmo teto do áudio e do catálogo, e cabe no limite de
	// vídeo do WhatsApp.
	tetoDeAnexo = tetoDeUpload

	// tetoDeImagemNoInstagram é regra da Meta: imagem no Direct vai até 8 MB.
	tetoDeImagemNoInstagram = 8 << 20

	// tetoDaLegenda é o limite de legenda do WhatsApp. No Instagram o texto
	// sai como mensagem própria, dividido em partes de 1000 bytes.
	tetoDaLegenda = 1024

	// tetoDoNome em caracteres: nome maior que isso é caminho colado, não nome.
	tetoDoNome = 120
)

// anexoClassificado é como um arquivo sai: o tipo de mídia para o provedor e o
// tipo de mensagem na thread.
type anexoClassificado struct {
	midia    conversation.TipoMidia
	mensagem gen.MessageType
}

// tipoDoAnexo diz o tipo do arquivo e se foi o CONTEÚDO que disse. Imagem,
// vídeo e PDF só são reconhecidos pelo conteúdo — o content-type da
// requisição é texto que qualquer um escreve, e um .zip declarado como imagem
// iria para o lead como foto quebrada. O que o conteúdo não reconhece é
// documento, com o tipo declarado (ou o da extensão) só para o download.
func tipoDoAnexo(p *multipart.Part, nome string, dados []byte) (tipo string, doConteudo bool) {
	if t := detectarTipo(dados); t != "" {
		return t, true
	}
	if t := detectarAudio(dados); t != "" {
		return t, true
	}
	declarado, _, _ := strings.Cut(p.Header.Get("Content-Type"), ";")
	declarado = strings.ToLower(strings.TrimSpace(declarado))
	if declarado == "" || declarado == "application/octet-stream" {
		declarado, _, _ = strings.Cut(mime.TypeByExtension(strings.ToLower(path.Ext(nome))), ";")
	}
	switch {
	case declarado == "":
		return "application/octet-stream", false
	case strings.HasPrefix(declarado, "image/"), strings.HasPrefix(declarado, "video/"),
		strings.HasPrefix(declarado, "audio/"), declarado == "application/pdf":
		// Diz que é mídia e o conteúdo não confirma: vai como arquivo genérico.
		return "application/octet-stream", false
	}
	return declarado, false
}

// classificarAnexo decide como o arquivo sai pelo canal, ou por que não sai.
//
// WhatsApp: JPG e PNG vão como imagem e MP4 como vídeo — os formatos que o
// WhatsApp exibe em qualquer celular; todo o resto (inclusive HEIC, WebP, MOV)
// vai como documento, que o lead abre com o nome do arquivo.
//
// Instagram: a Meta só aceita imagem JPG ou PNG de até 8 MB, vídeo e PDF.
func classificarAnexo(canal janela.Canal, tipo string, doConteudo bool, tamanho int, nome string) (anexoClassificado, error) {
	imagem := anexoClassificado{conversation.MidiaImagem, gen.MessageTypeImage}
	video := anexoClassificado{conversation.MidiaVideo, gen.MessageTypeVideo}
	documento := anexoClassificado{conversation.MidiaDocumento, gen.MessageTypeDocument}

	if canal == janela.Instagram {
		switch {
		case doConteudo && (tipo == "image/jpeg" || tipo == "image/png"):
			if tamanho > tetoDeImagemNoInstagram {
				return anexoClassificado{}, transport.BadRequest(fmt.Sprintf("No Instagram a imagem vai até 8 MB, e '%s' tem %s. Diminua a foto ou mande pelo WhatsApp.", nome, tamanhoLegivel(tamanho)))
			}
			return imagem, nil
		case doConteudo && (tipo == "video/mp4" || tipo == "video/quicktime" || tipo == "video/webm"):
			return video, nil
		case doConteudo && tipo == "application/pdf":
			return documento, nil
		}
		return anexoClassificado{}, transport.BadRequest(fmt.Sprintf("No Instagram só vão imagens JPG ou PNG, vídeos e PDF. Mande '%s' em PDF ou pelo WhatsApp.", nome))
	}

	switch {
	case doConteudo && (tipo == "image/jpeg" || tipo == "image/png"):
		return imagem, nil
	case doConteudo && tipo == "video/mp4":
		return video, nil
	}
	return documento, nil
}

// nomeParaExibir é o nome que a bolha mostra e com que o arquivo é baixado:
// sem caminho (navegador antigo manda "C:\pasta\foto.jpg"), sem caractere de
// controle e cortado por caractere — cortar por byte partia o "ç" ao meio.
func nomeParaExibir(bruto, tipo string) string {
	nome := strings.TrimSpace(bruto)
	if i := strings.LastIndexAny(nome, `/\`); i >= 0 {
		nome = nome[i+1:]
	}
	nome = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7F {
			return -1
		}
		return r
	}, nome)
	nome = strings.ToValidUTF8(nome, "")
	if utf8.RuneCountInString(nome) > tetoDoNome {
		ext := path.Ext(nome)
		if utf8.RuneCountInString(ext) > 10 {
			ext = ""
		}
		corpo := []rune(strings.TrimSuffix(nome, ext))
		nome = string(corpo[:tetoDoNome-utf8.RuneCountInString(ext)]) + ext
	}
	if nome == "" {
		return "arquivo" + extensaoPadrao(tipo)
	}
	return nome
}

// extensaoPadrao é o sufixo do arquivo que chegou sem nome.
func extensaoPadrao(tipo string) string {
	switch tipo {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "video/mp4":
		return ".mp4"
	case "application/pdf":
		return ".pdf"
	}
	return ""
}

// tamanhoLegivel escreve o tamanho como a equipe lê: "9,2 MB".
func tamanhoLegivel(bytes int) string {
	mb := float64(bytes) / (1 << 20)
	return strings.Replace(fmt.Sprintf("%.1f MB", mb), ".", ",", 1)
}
