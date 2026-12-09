package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// A imagem, o vídeo e o documento que o lead manda.
//
// O provedor entrega a mídia por referência: no WhatsApp um id que o uazapi
// troca pelo arquivo; no Instagram um link do CDN da Meta, que expira em
// dias. Sem guardar, a thread perdia a foto que o lead mandou — ou nunca a
// mostrava. Guardar é baixar e subir para a pasta de anexos da conta.
//
// Em segundo plano, porque o webhook não pode esperar: a Meta manda eventos em
// lote e reentrega o que demora. A mensagem entra na hora (no Instagram, com o
// link do CDN como reserva) e ganha o arquivo quando o download termina.
// O áudio é a exceção, e continua no caminho do webhook: a transcrição precisa
// existir antes do turno da IA.

// vagasDeDownload limita quantos downloads rodam ao mesmo tempo — uma rajada
// de fotos não pode tomar a memória da task.
var vagasDeDownload = make(chan struct{}, 2)

// prazoDoDownloadRecebido cobre um vídeo de 16 MB por um provedor lento.
const prazoDoDownloadRecebido = 60 * time.Second

// ehMidiaParaGuardar diz se o tipo de mensagem carrega um arquivo que a thread
// mostra — imagem, vídeo e documento.
func ehMidiaParaGuardar(tipo string) bool {
	switch tipo {
	case "image", "video", "document":
		return true
	}
	return false
}

// guardarMidiaRecebida baixa o arquivo da mensagem e o guarda, sem segurar
// quem chamou. Arquivo acima de 16 MB, ou que não baixou, fica como estava.
func (s *Servidor) guardarMidiaRecebida(ctx context.Context, contaID uuid.UUID, msg dbv1.Message, baixar func(context.Context) ([]byte, string, error)) {
	if s.midia == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.midiaRecebida.Add(1)
	go func() {
		defer s.midiaRecebida.Done()
		vagasDeDownload <- struct{}{}
		defer func() { <-vagasDeDownload }()
		ctx, cancel := context.WithTimeout(ctx, prazoDoDownloadRecebido)
		defer cancel()

		dados, declarado, err := baixar(ctx)
		if err != nil || len(dados) == 0 {
			s.log.WarnContext(ctx, "não baixei a mídia que o lead mandou", "conversa", msg.ConversationID, "mensagem", msg.ID, "err", err)
			return
		}
		if len(dados) > tetoDeAnexo {
			s.log.WarnContext(ctx, "mídia do lead acima de 16 MB: fica só a referência do provedor", "conversa", msg.ConversationID, "mensagem", msg.ID)
			return
		}
		tipo := tipoDaMidiaRecebida(dados, declarado)
		// O nome inventado ("arquivo.jpg") vale só para o download do arquivo;
		// a mensagem fica com o nome que veio, ou nenhum.
		chave, err := s.midia.GuardarAnexo(ctx, contaID, nomeParaExibir(msg.MediaName, tipo), tipo, dados)
		if err != nil {
			s.log.ErrorContext(ctx, "não guardei a mídia que o lead mandou", "conversa", msg.ConversationID, "err", err)
			return
		}
		n, err := s.q().GuardarMidiaDaMensagemV1(ctx, dbv1.GuardarMidiaDaMensagemV1Params{
			ID: msg.ID, AccountID: contaID, MediaKey: chave, MediaMime: tipo,
		})
		if err != nil || n == 0 {
			// A mensagem sumiu ou foi anonimizada enquanto baixava: o arquivo
			// não fica no bucket sem ninguém apontando para ele.
			if errApagar := s.midia.Apagar(ctx, contaID, chave); errApagar != nil {
				s.log.WarnContext(ctx, "mídia do lead ficou no bucket sem mensagem", "chave", chave, "err", errApagar)
			}
			return
		}
		s.publicarEvento(ctx, contaID, eventoMensagemCriada, msg.ConversationID)
	}()
}

// tipoDaMidiaRecebida prefere o que o conteúdo diz; o tipo que o provedor
// declara só vale quando o conteúdo não se reconhece (um .docx, um .zip).
func tipoDaMidiaRecebida(dados []byte, declarado string) string {
	if t := detectarTipo(dados); t != "" {
		return t
	}
	if t := detectarAudio(dados); t != "" {
		return t
	}
	base, _, _ := strings.Cut(declarado, ";")
	if base = strings.ToLower(strings.TrimSpace(base)); base != "" {
		return base
	}
	return "application/octet-stream"
}
