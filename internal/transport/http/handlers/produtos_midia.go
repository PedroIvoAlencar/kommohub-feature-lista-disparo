package handlers

import (
	"context"
	"io"
	"mime/multipart"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Upload da mídia dos produtos.
//
// O arquivo vai para um bucket PRIVADO, sob um prefixo da própria conta. Nada
// fica público: o endereço que o provedor de WhatsApp recebe é assinado na hora
// do envio e vale por minutos. Uma URL que vaze — num log, num print, no
// histórico de conversa de um lead — expira sozinha, em vez de virar acesso
// permanente ao arquivo.

// tetoDeUpload é o limite por arquivo. Vídeo de produto passa disso com
// facilidade, e o WhatsApp também tem limite próprio; recusar aqui dá uma
// mensagem clara em vez de um erro do provedor no meio do atendimento.
const tetoDeUpload = 16 << 20 // 16 MB

// validadeDaURLDeMidia é quanto tempo o endereço assinado vive. Curto porque o
// provedor busca o arquivo em segundos; longo o bastante para um reenvio.
const validadeDaURLDeMidia = 15 * time.Minute

// tiposAceitos limita o que entra. Não é só conveniência: um arquivo que o
// WhatsApp não sabe exibir vira erro na frente do lead, e aceitar qualquer coisa
// transformaria o bucket em hospedagem de arquivo arbitrário.
var tiposAceitos = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/webp": true,
	"video/mp4": true, "video/quicktime": true,
	"application/pdf": true,
}

// UploadProductMedia guarda o arquivo e devolve a chave para o produto usar.
func (s *Servidor) UploadProductMedia(ctx context.Context, req gen.UploadProductMediaRequestObject) (gen.UploadProductMediaResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if s.midia == nil {
		return gen.UploadProductMedia424JSONResponse{
			Code:  "midia_sem_armazenamento",
			Error: "Esta instalação não tem armazenamento de mídia configurado. Informe o endereço do arquivo em vez de enviá-lo.",
		}, nil
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Escolha um arquivo para enviar.")
	}

	parte, err := proximoArquivo(req.Body)
	if err != nil || parte == nil {
		return nil, transport.BadRequest("Escolha um arquivo para enviar.")
	}
	defer func() { _ = parte.Close() }()

	// Lê com um byte a mais que o teto: se vier algo, o arquivo passou do limite.
	dados, err := io.ReadAll(io.LimitReader(parte, tetoDeUpload+1))
	if err != nil {
		return nil, transport.Interno(err)
	}
	if len(dados) > tetoDeUpload {
		return gen.UploadProductMedia413JSONResponse{
			Code:  "arquivo_grande_demais",
			Error: "O arquivo passa de 16 MB. Reduza o tamanho ou hospede-o fora e informe o endereço.",
		}, nil
	}
	if len(dados) == 0 {
		return nil, transport.BadRequest("O arquivo veio vazio.")
	}

	nome := nomeDoArquivo(parte)
	tipo := tipoDoArquivo(parte, dados)
	if !tiposAceitos[tipo] {
		return nil, transport.BadRequest("Formato não aceito. Envie imagem (JPG, PNG, WebP), vídeo (MP4, MOV) ou PDF.")
	}

	// A chave é derivada da conta DENTRO do armazenamento — quem chama nunca a
	// escolhe. É o que impede uma conta de gravar na área de outra.
	chave, err := s.midia.Guardar(ctx, req.AccountID, nome, tipo, dados)
	if err != nil {
		s.log.ErrorContext(ctx, "não gravei a mídia do produto", "conta", req.AccountID, "err", err)
		return nil, transport.Interno(err)
	}
	return gen.UploadProductMedia201JSONResponse{MediaKey: chave, MediaName: nome}, nil
}

// proximoArquivo pega a primeira parte de arquivo do multipart.
func proximoArquivo(r *multipart.Reader) (*multipart.Part, error) {
	for {
		p, err := r.NextPart()
		if err != nil {
			return nil, err
		}
		if p.FileName() != "" {
			return p, nil
		}
		_ = p.Close()
	}
}

func nomeDoArquivo(p *multipart.Part) string {
	nome := strings.TrimSpace(p.FileName())
	if nome == "" {
		return "arquivo"
	}
	// Só o nome, sem caminho: navegador antigo manda "C:\\pasta\\foto.jpg".
	if i := strings.LastIndexAny(nome, `/\`); i >= 0 {
		nome = nome[i+1:]
	}
	if len(nome) > 120 {
		nome = nome[len(nome)-120:]
	}
	return nome
}

// tipoDoArquivo prefere o que o CONTEÚDO diz, não o que o cliente declarou —
// content-type de requisição é texto que qualquer um escreve.
func tipoDoArquivo(p *multipart.Part, dados []byte) string {
	if tipo := detectarTipo(dados); tipo != "" {
		return tipo
	}
	return strings.ToLower(strings.TrimSpace(strings.Split(p.Header.Get("Content-Type"), ";")[0]))
}

// detectarTipo olha os primeiros bytes da imagem, do vídeo e do PDF.
// http.DetectContentType erra em MP4 e devolve octet-stream, que reprovaria um
// vídeo legítimo.
func detectarTipo(d []byte) string {
	switch {
	case len(d) > 3 && d[0] == 0xFF && d[1] == 0xD8 && d[2] == 0xFF:
		return "image/jpeg"
	case len(d) > 8 && string(d[1:4]) == "PNG":
		return "image/png"
	case len(d) > 12 && string(d[0:4]) == "RIFF" && string(d[8:12]) == "WEBP":
		return "image/webp"
	case len(d) > 6 && (string(d[0:6]) == "GIF87a" || string(d[0:6]) == "GIF89a"):
		return "image/gif"
	case len(d) > 4 && string(d[0:4]) == "%PDF":
		return "application/pdf"
	case len(d) > 4 && d[0] == 0x1A && d[1] == 0x45 && d[2] == 0xDF && d[3] == 0xA3:
		return "video/webm" // contêiner EBML
	case len(d) > 12 && string(d[4:8]) == "ftyp":
		return tipoDoContainerISO(string(d[8:12]))
	}
	return ""
}

// tipoDoContainerISO decide pela marca do ftyp. O mesmo contêiner guarda o
// vídeo do celular, a foto do iPhone (HEIC) e o áudio M4A: chamar tudo de
// vídeo mandava foto como vídeo para o WhatsApp.
func tipoDoContainerISO(marca string) string {
	switch marca {
	case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
		return "image/heic"
	case "avif", "avis":
		return "image/avif"
	case "M4A ", "M4B ":
		return "audio/mp4"
	case "qt  ":
		return "video/quicktime"
	}
	return "video/mp4"
}
