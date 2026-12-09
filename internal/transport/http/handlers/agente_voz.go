package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
)

// A resposta em áudio do agente: quando o lead manda nota de voz e a conta
// ligou o espelho, o texto do turno vira fala (ElevenLabs) e sai como PTT —
// pelo mesmo caminho de saída do microfone do painel.
//
// A regra inegociável deste arquivo: o lead NUNCA fica sem resposta. Todo
// caminho que não consegue virar áudio devolve false e o chamador manda o
// texto de sempre — e diz o motivo no log, porque silêncio de áudio sem
// explicação é o mesmo buraco do turnoMudo.

// tetoDeCaracteresParaAudio corta o espelho em respostas longas: a ~15
// caracteres falados por segundo em português, 900 já é um minuto de nota de
// voz — acima disso o áudio vira um monólogo hostil e o texto serve melhor.
const tetoDeCaracteresParaAudio = 900

// timeoutDeSintese limita o que a síntese pode custar do tempo do turno — o
// mesmo raciocínio do prazo próprio da busca no catálogo MCP.
const timeoutDeSintese = 25 * time.Second

// chaveElevenLabs resolve a chave da síntese: a da conta primeiro, a da
// plataforma como fallback. Espelho fiel de chaveOpenAI, incluindo a regra de
// que falha de DECIFRA não cai na plataforma — cair mascararia um problema de
// cifra atrás de uma conta que "funciona", com o custo indo para a agência.
func (s *Servidor) chaveElevenLabs(ctx context.Context, contaID uuid.UUID) (chave string, daPlataforma bool, err error) {
	if s.credenciais == nil {
		if s.chaveElevenLabsDaPlataforma != "" {
			return s.chaveElevenLabsDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChave
	}
	chave, err = s.credenciais.ElevenLabs(ctx, contaID)
	switch {
	case err == nil && chave != "":
		return chave, false, nil
	case errors.Is(err, credencial.ErrNaoConfigurada) || (err == nil && chave == ""):
		if s.chaveElevenLabsDaPlataforma != "" {
			return s.chaveElevenLabsDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChave
	default:
		return "", false, err
	}
}

// enviarRespostaEmAudio tenta entregar o texto do turno como nota de voz.
// Devolve true quando o áudio SAIU pelo provedor — só então o texto não é
// enviado. Qualquer recusa antes disso devolve false com o motivo no log, e o
// chamador segue pelo caminho de texto.
func (s *Servidor) enviarRespostaEmAudio(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, texto, voz string) bool {
	naoVira := func(motivo string) bool {
		s.log.InfoContext(ctx, "resposta em áudio caiu para texto",
			"conta", contaID, "conversa", conv.ID, "motivo", motivo)
		return false
	}

	if s.novoVoz == nil {
		return naoVira("síntese de voz indisponível neste processo")
	}
	if s.midia == nil {
		return naoVira("sem MIDIA_BUCKET configurado — o áudio não teria onde morar")
	}
	if canalDaConversa(conv) != janela.WhatsApp {
		// Como a nota de voz chega no Direct ainda não foi conferido com a
		// conta real; até lá, o Instagram recebe a resposta em texto.
		return naoVira("resposta em áudio só no WhatsApp, por enquanto")
	}
	saida, err := s.saidaDaConversa(ctx, contaID, conv, enviaIA)
	if err != nil {
		return naoVira("sem por onde enviar: " + err.Error()) // o caminho de texto ainda grava na thread
	}
	if len([]rune(texto)) > tetoDeCaracteresParaAudio {
		return naoVira("resposta longa demais para nota de voz")
	}
	// Link não sobrevive em áudio — e quando o catálogo devolve url, a
	// instrução do sistema manda ESCREVER o link. As duas regras só convivem
	// se resposta com link ficar em texto — inclusive o link sem http, que a
	// voz leria letra por letra.
	if agent.TemLink(texto) {
		return naoVira("resposta contém link, que não sobrevive em áudio")
	}

	chave, daPlataforma, err := s.chaveElevenLabs(ctx, contaID)
	if errors.Is(err, agent.ErrSemChave) {
		return naoVira("sem chave da ElevenLabs: nem a conta tem a sua, nem a plataforma tem uma configurada")
	}
	if err != nil {
		s.log.WarnContext(ctx, "não li a chave da ElevenLabs; respondendo em texto",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return false
	}

	ctxSintese, cancelar := context.WithTimeout(ctx, timeoutDeSintese)
	defer cancelar()
	audio, mime, err := s.novoVoz(chave).Sintetizar(ctxSintese, texto, voz)
	if err != nil {
		s.log.WarnContext(ctx, "síntese de voz falhou; respondendo em texto",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return false
	}
	segundos := conversation.DuracaoDeAudio(audio)

	chaveObjeto, err := s.midia.GuardarAudio(ctx, contaID, mime, audio)
	if err != nil {
		s.log.WarnContext(ctx, "não guardei o áudio sintetizado; respondendo em texto",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return false
	}
	endereco, err := s.midia.URLTemporaria(ctx, contaID, chaveObjeto, validadeDaURLDeMidia)
	if err != nil {
		_ = s.midia.Apagar(ctx, contaID, chaveObjeto)
		s.log.WarnContext(ctx, "não assinei a URL do áudio sintetizado; respondendo em texto",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return false
	}

	externo, err := saida.EnviarMidia(ctx, conversation.MidiaNotaDeVoz, endereco, "", "", uuid.NewString())
	if err != nil {
		// O objeto sem mensagem seria lixo órfão no bucket — o padrão do
		// microfone do painel.
		_ = s.midia.Apagar(ctx, contaID, chaveObjeto)
		s.log.WarnContext(ctx, "envio da nota de voz falhou; respondendo em texto",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return false
	}

	// Daqui em diante o lead JÁ recebeu o áudio: falha é só WARN, nunca
	// fallback — texto agora seria a mesma resposta duas vezes.
	idExterno := string(externo)
	var ref *string
	if idExterno != "" {
		ref = &idExterno
	}
	if _, err := s.q().InserirMensagemDeAudioDaIAV1(ctx, dbv1.InserirMensagemDeAudioDaIAV1Params{
		AccountID: contaID, ConversationID: conv.ID,
		Transcription: texto, MediaKey: chaveObjeto, MediaMime: mime,
		DurationSeconds: i32(segundos), ExternalID: ref,
	}); err != nil {
		s.log.WarnContext(ctx, "nota de voz enviada, mas não gravada na thread", "conversa", conv.ID, "err", err)
	}
	_ = s.q().TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)

	// O custo vai para o log SEMPRE — a mesma contabilidade mínima do
	// "uso de IA", até a ai_usage existir.
	s.log.InfoContext(ctx, "uso de TTS",
		"conta", contaID, "conversa", conv.ID,
		"chars", len([]rune(texto)), "duracao_s", segundos,
		"voz", voz, "plataforma", daPlataforma)

	// A fala do agente dispara o gatilho com o TEXTO — a automação avalia
	// conteúdo, não encodings.
	s.dispararMensagemEnviada(ctx, contaID, conv, texto)
	return true
}
