package handlers

import (
	"context"
	"io"
	"mime/multipart"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A nota de voz enviada pelo painel.
//
// O caminho é diferente do envio de texto por um motivo concreto: o navegador
// tem os BYTES da gravação, não um endereço. Então o arquivo sobe por aqui,
// vai para o bucket privado da conta, e o provedor recebe um endereço assinado
// de vida curta para buscar — o mesmo desenho da mídia de produto. O arquivo
// fica guardado porque a thread precisa poder tocá-lo depois: mensagem enviada
// que some da própria tela é pior do que não poder enviar.

// tetoDeAudio é o limite da gravação. Nota de voz de 16 MB é coisa de dezenas
// de minutos; recusar aqui dá mensagem clara em vez de um erro do provedor no
// meio do atendimento.
const tetoDeAudio = 16 << 20 // 16 MB

// tiposDeAudioAceitos é o que os navegadores produzem gravando. Chrome manda
// webm/opus, Safari mp4/aac, Firefox ogg/opus — e o WhatsApp entrega ogg/opus.
var tiposDeAudioAceitos = map[string]bool{
	"audio/ogg": true, "audio/opus": true,
	"audio/webm": true, "video/webm": true,
	"audio/mp4": true, "audio/m4a": true, "audio/x-m4a": true, "audio/aac": true,
	"audio/mpeg": true, "audio/mp3": true,
	"audio/wav": true, "audio/x-wav": true, "audio/wave": true,
}

// SendVoiceMessage guarda a gravação, manda como nota de voz e grava na thread.
func (s *Servidor) SendVoiceMessage(ctx context.Context, req gen.SendVoiceMessageRequestObject) (gen.SendVoiceMessageResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Grave o áudio antes de enviar.")
	}

	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	switch {
	case canalDaConversa(conv) == janela.Instagram:
		// A gravação do navegador sai em WebM/Ogg, que o Direct não aceita; e
		// como o áudio aparece lá ainda não foi conferido com a conta real.
		return nil, transport.BadRequest("No Instagram, o áudio pelo painel ainda não está disponível. Escreva a mensagem.")
	case canalDaConversa(conv) != janela.WhatsApp:
		return nil, transport.BadRequest("Esta conversa não aceita áudio, só texto.")
	}
	if s.midia == nil {
		return gen.SendVoiceMessage424JSONResponse{
			Code:  "midia_sem_armazenamento",
			Error: "Esta instalação não tem armazenamento de mídia configurado, e sem ele não há de onde o WhatsApp buscar o áudio. Envie por texto.",
		}, nil
	}
	if err := semDestino(conv); err != nil {
		return nil, erroSemDestino(err)
	}

	form, err := lerFormDeAudio(req.Body)
	if err != nil {
		return nil, err
	}
	if len(form.dados) > tetoDeAudio {
		return gen.SendVoiceMessage413JSONResponse{
			Code:  "arquivo_grande_demais",
			Error: "A gravação passa de 16 MB. Grave um áudio mais curto.",
		}, nil
	}
	if !tiposDeAudioAceitos[form.mime] {
		return nil, transport.BadRequest("Formato de áudio não aceito. Grave pelo próprio painel ou envie OGG, WebM, MP3, M4A ou WAV.")
	}

	// Idempotência antes de qualquer efeito: reenvio com a mesma chave devolve a
	// mensagem já gravada em vez de mandar o áudio duas vezes.
	var chaveIdem *string
	if form.idempotencia != "" {
		k := "idem:" + form.idempotencia
		chaveIdem = &k
		if m, err := s.q().BuscarMensagemPorExternoV1(ctx, dbv1.BuscarMensagemPorExternoV1Params{
			AccountID: req.AccountID, ConversationID: conv.ID, ExternalID: &k,
		}); err == nil {
			return gen.SendVoiceMessage201JSONResponse(s.comMidiaAssinada(ctx, req.AccountID, paraMensagemV1(m), m.MediaKey)), nil
		}
	}

	// A duração medida pelo navegador vale mais do que qualquer leitura nossa:
	// ele acabou de gravar e sabe quanto tempo passou. Só quando ela não vem é
	// que tentamos ler do arquivo — e o que nenhum dos dois souber fica em 0, que
	// a tela esconde em vez de exibir um número inventado (lacuna 9).
	segundos := form.segundos
	if segundos <= 0 {
		segundos = conversation.DuracaoDeAudio(form.dados)
	}

	chaveMidia, err := s.midia.GuardarAudio(ctx, req.AccountID, form.mime, form.dados)
	if err != nil {
		s.log.ErrorContext(ctx, "não gravei a nota de voz no bucket", "conta", req.AccountID, "err", err)
		return nil, transport.Interno(err)
	}

	// O provedor busca o arquivo pelo endereço; ele não passa por dentro dele.
	endereco, err := s.midia.URLTemporaria(ctx, req.AccountID, chaveMidia, validadeDaURLDeMidia)
	if err != nil {
		return nil, transport.Interno(err)
	}

	saida, err := s.saidaDaConversa(ctx, req.AccountID, conv, enviaHumano)
	if err != nil {
		return nil, erroSemDestino(err)
	}
	idProvedor, err := saida.EnviarMidia(ctx, conversation.MidiaNotaDeVoz, endereco, "", "", uuid.NewString())
	if err != nil {
		// O objeto já está no bucket e a mensagem não foi. Tirar o arquivo agora
		// evita acumular gravação que nunca chegou a ninguém.
		if errApagar := s.midia.Apagar(ctx, req.AccountID, chaveMidia); errApagar != nil {
			s.log.WarnContext(ctx, "áudio não enviado e não removido do bucket",
				"conta", req.AccountID, "chave", chaveMidia, "err", errApagar)
		}
		return nil, erroDoCanal(err)
	}

	externo := chaveIdem
	if externo == nil && idProvedor != "" {
		v := string(idProvedor)
		externo = &v
	}

	// Mandar áudio pelo painel é um humano entrando na conversa: assume por
	// padrão, e a IA para até devolverem.
	takeover := form.takeover == nil || *form.takeover
	m, err := s.gravarAudioNaThread(ctx, req.AccountID, conv.ID, externo, chaveMidia, form.mime, segundos, takeover)
	if err != nil {
		return nil, err
	}
	return gen.SendVoiceMessage201JSONResponse(s.comMidiaAssinada(ctx, req.AccountID, paraMensagemV1(m), chaveMidia)), nil
}

// gravarAudioNaThread insere a mensagem de áudio e reflete o efeito na conversa.
func (s *Servidor) gravarAudioNaThread(
	ctx context.Context, contaID, conversaID uuid.UUID,
	externo *string, chaveMidia, mime string, segundos int, takeover bool,
) (dbv1.Message, error) {
	var m dbv1.Message
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		m, err = q.InserirMensagemDeMidiaV1(ctx, dbv1.InserirMensagemDeMidiaV1Params{
			AccountID: contaID, ConversationID: conversaID,
			Direction: "out", Author: "human", Type: string(gen.MessageTypeAudio),
			Body: "", ExternalID: externo,
			MediaKey: chaveMidia, MediaMime: mime, DurationSeconds: i32(segundos),
		})
		if err != nil {
			return err
		}
		if takeover {
			if _, err := q.AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: conversaID, AccountID: contaID}); err != nil {
				return err
			}
		}
		return q.TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conversaID, AccountID: contaID})
	})
	if err != nil {
		return dbv1.Message{}, transport.Interno(err)
	}
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conversaID)
	return m, nil
}

// formDeAudio é o multipart já lido: o arquivo e os campos que o acompanham.
type formDeAudio struct {
	dados        []byte
	mime         string
	segundos     int
	idempotencia string
	takeover     *bool
}

// lerFormDeAudio percorre o multipart uma vez. O arquivo pode vir antes ou
// depois dos outros campos — depende de como o navegador montou o FormData —
// então nada aqui assume ordem.
func lerFormDeAudio(r *multipart.Reader) (formDeAudio, error) {
	var f formDeAudio
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return f, transport.BadRequest("Não consegui ler a gravação enviada.")
		}
		switch {
		case p.FileName() != "" && f.dados == nil:
			// Um byte a mais que o teto: se vier, o arquivo passou do limite.
			dados, err := io.ReadAll(io.LimitReader(p, tetoDeAudio+1))
			_ = p.Close()
			if err != nil {
				return f, transport.Interno(err)
			}
			f.dados = dados
			f.mime = mimeDeAudio(p, dados)
		case p.FormName() == "duration_seconds":
			f.segundos = int(numeroDoCampo(p))
		case p.FormName() == "idempotency_key":
			f.idempotencia = textoDoCampo(p, 64)
		case p.FormName() == "takeover":
			v := textoDoCampo(p, 8) != "false"
			f.takeover = &v
		default:
			_ = p.Close()
		}
	}
	if len(f.dados) == 0 {
		return f, transport.BadRequest("Grave o áudio antes de enviar.")
	}
	return f, nil
}

// mimeDeAudio prefere o que o CONTEÚDO diz; content-type de requisição é texto
// que qualquer um escreve.
func mimeDeAudio(p *multipart.Part, dados []byte) string {
	if t := detectarAudio(dados); t != "" {
		return t
	}
	base, _, _ := strings.Cut(p.Header.Get("Content-Type"), ";")
	return strings.ToLower(strings.TrimSpace(base))
}

// detectarAudio olha os primeiros bytes dos formatos que aceitamos.
// http.DetectContentType não distingue webm de matroska nem reconhece opus.
func detectarAudio(d []byte) string {
	switch {
	case len(d) > 4 && string(d[0:4]) == "OggS":
		return "audio/ogg"
	case len(d) > 4 && d[0] == 0x1A && d[1] == 0x45 && d[2] == 0xDF && d[3] == 0xA3:
		return "audio/webm" // contêiner EBML: webm/matroska
	case len(d) > 12 && string(d[4:8]) == "ftyp":
		return "audio/mp4"
	case len(d) > 12 && string(d[0:4]) == "RIFF" && string(d[8:12]) == "WAVE":
		return "audio/wav"
	case len(d) > 3 && string(d[0:3]) == "ID3":
		return "audio/mpeg"
	case len(d) > 2 && d[0] == 0xFF && (d[1]&0xE0) == 0xE0:
		return "audio/mpeg" // quadro MPEG solto, sem tag ID3
	}
	return ""
}

func textoDoCampo(p *multipart.Part, max int) string {
	v, err := io.ReadAll(io.LimitReader(p, int64(max)))
	_ = p.Close()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(v))
}

func numeroDoCampo(p *multipart.Part) int64 {
	n, err := strconv.ParseInt(textoDoCampo(p, 12), 10, 32)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
