package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// TranscreverAudiosPendentes reprocessa as notas de voz que entraram sem
// transcrição — o retroativo do período em que o download da mídia falhava
// (o uazapi devolve fileURL, o código antigo só lia file) e todo áudio ficava
// mudo para a IA.
//
// Com gravar=false só conta o que faria: transcrever custa Whisper por minuto
// de áudio, e um ensaio que gasta o dinheiro do ensaio não é ensaio. Devolve
// (pendentes, transcritas, falhas). Mídia antiga que o provedor já expirou
// conta como falha e não trava o resto do lote.
func (s *Servidor) TranscreverAudiosPendentes(ctx context.Context, contaID uuid.UUID, desde time.Time, teto int, gravar bool) (pendentes, transcritas, falhas int, err error) {
	if teto <= 0 {
		teto = 200
	}
	audios, err := s.q().ListarAudiosSemTranscricaoV1(ctx, dbv1.ListarAudiosSemTranscricaoV1Params{
		AccountID: contaID, Desde: pgTimestamptz(desde), Lim: i32(teto),
	})
	if err != nil {
		return 0, 0, 0, err
	}
	pendentes = len(audios)
	if !gravar || pendentes == 0 {
		return pendentes, 0, 0, nil
	}

	for _, a := range audios {
		// O lote baixa o áudio para transcrever; guardar o arquivo na mesma
		// passada é de graça, e é o que torna tocável o áudio antigo que só
		// tinha transcrição.
		audio := s.processarAudioDeEntrada(ctx, contaID,
			dbv1.Conversation{ID: a.ConversationID},
			conversation.EventoEntrada{MidiaID: *a.ExternalID})
		if audio.Transcricao == "" {
			falhas++
			continue
		}
		if err := s.q().AtualizarTranscricaoV1(ctx, dbv1.AtualizarTranscricaoV1Params{
			ID: a.ID, AccountID: contaID, Transcription: audio.Transcricao,
			MediaKey: audio.Chave, MediaMime: audio.Mime, DurationSeconds: i32(audio.Segundos),
		}); err != nil {
			s.log.WarnContext(ctx, "transcrevi mas não gravei a transcrição",
				"mensagem", a.ID, "err", err)
			falhas++
			continue
		}
		transcritas++
		// Whisper tem rate limit próprio; o lote não é urgente a ponto de
		// martelar.
		time.Sleep(200 * time.Millisecond)
	}
	return pendentes, transcritas, falhas, nil
}
