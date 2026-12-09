package mercadolivre

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O núcleo pede para responder numa thread. A resposta a uma pergunta é
// pública e definitiva: o mesmo pedido duas vezes (a fila do núcleo reenvia,
// o turno da IA cai no meio) não pode virar duas respostas. Por isso cada
// envio é registrado pela chave de idempotência ANTES de ir ao Mercado Livre.

// enviar responde numa thread.
func (s *Servico) enviar(w http.ResponseWriter, r *http.Request) {
	conta, ok := contaDaRota(w, r)
	if !ok {
		return
	}
	var p protocolo.PedidoDeEnvio
	if err := protocolo.LerJSON(r, &p); err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Pedido de envio ilegível.")
		return
	}
	p.Texto = strings.TrimSpace(p.Texto)
	if p.Idempotencia == "" || p.Thread.ID == "" || p.Texto == "" {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido,
			"O envio precisa da thread, do texto e da chave de idempotência.")
		return
	}
	vendedor, err := strconv.ParseInt(p.ContaExterna, 10, 64)
	if err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Conta do Mercado Livre inválida.")
		return
	}
	c, err := s.q().ConexaoDoVendedor(r.Context(), banco.ConexaoDoVendedorParams{AccountID: conta, SellerID: vendedor})
	if errors.Is(err, pgx.ErrNoRows) {
		protocolo.EscreverErro(w, http.StatusNotFound, protocolo.ErroNaoEncontrado,
			"A conta do Mercado Livre desta conversa não está mais conectada. Conecte de novo em Integrações.")
		return
	}
	if err != nil {
		s.erroInterno(w, r, "lendo a conexão do envio", err)
		return
	}
	if c.Status != protocolo.ConexaoConectada {
		protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroDesconectada,
			"A conta do Mercado Livre desta conversa está desconectada. Conecte de novo em Integrações.")
		return
	}

	var resp protocolo.RespostaDeEnvio
	switch p.Thread.Tipo {
	case ThreadPergunta:
		resp, err = s.responderPergunta(r.Context(), c, p)
	case ThreadPosVenda:
		resp, err = s.responderPosVenda(r.Context(), c, p)
	default:
		err = &protocolo.Erro{Codigo: protocolo.ErroNaoPermitido, Status: http.StatusUnprocessableEntity,
			Mensagem: "Responder este tipo de conversa pelo Mercado Livre ainda não está disponível."}
	}
	var recusado *protocolo.Erro
	switch {
	case err == nil:
		protocolo.EscreverJSON(w, http.StatusOK, resp)
	case errors.As(err, &recusado):
		protocolo.EscreverErro(w, recusado.Status, recusado.Codigo, recusado.Mensagem)
	case errors.Is(err, protocolo.ErrIndisponivel):
		// 503: o núcleo tenta de novo com a mesma chave, e a chave garante que
		// não sai em dobro.
		s.log.WarnContext(r.Context(), "envio ao Mercado Livre não concluído; o núcleo tenta de novo", "conta", conta, "err", err)
		protocolo.EscreverErro(w, http.StatusServiceUnavailable, "indisponivel", "O Mercado Livre não respondeu agora. Tente de novo em instantes.")
	default:
		s.erroInterno(w, r, "enviando ao Mercado Livre", err)
	}
}

func recusa(status int, codigo, mensagem string) *protocolo.Erro {
	return &protocolo.Erro{Status: status, Codigo: codigo, Mensagem: mensagem}
}

// responderPergunta publica a resposta no anúncio.
func (s *Servico) responderPergunta(ctx context.Context, c banco.Conexao, p protocolo.PedidoDeEnvio) (protocolo.RespostaDeEnvio, error) {
	qid, err := strconv.ParseInt(p.Thread.ID, 10, 64)
	if err != nil {
		return protocolo.RespostaDeEnvio{}, recusa(http.StatusBadRequest, protocolo.ErroInvalido, "Pergunta do Mercado Livre inválida.")
	}
	if utf8.RuneCountInString(p.Texto) > limiteDaRespostaNoAnuncio {
		return protocolo.RespostaDeEnvio{}, recusa(http.StatusBadRequest, protocolo.ErroTextoInvalido,
			"A resposta passa de 2.000 caracteres, o limite do Mercado Livre para perguntas. Encurte e envie de novo.")
	}
	idExterno := "resposta:" + p.Thread.ID
	q := s.q()
	if _, err := q.ReservarEnvio(ctx, banco.ReservarEnvioParams{
		AccountID: c.AccountID, Idempotencia: p.Idempotencia, ConexaoID: c.ID,
		ThreadTipo: ThreadPergunta, ThreadID: p.Thread.ID, Texto: p.Texto,
	}); errors.Is(err, pgx.ErrNoRows) {
		// Chave repetida: já enviado devolve o mesmo; 'enviando' ou 'falhou' é
		// uma tentativa que não terminou — vai de novo, e o Mercado Livre diz
		// se a pergunta já tinha sido respondida.
		if antes, err := q.BuscarEnvio(ctx, banco.BuscarEnvioParams{AccountID: c.AccountID, Idempotencia: p.Idempotencia}); err == nil && antes.Status == "enviado" {
			return protocolo.RespostaDeEnvio{IDExterno: antes.IDExterno}, nil
		}
	} else if err != nil {
		return protocolo.RespostaDeEnvio{}, err
	}
	concluir := func() (protocolo.RespostaDeEnvio, error) {
		if err := q.ConcluirEnvio(ctx, banco.ConcluirEnvioParams{AccountID: c.AccountID, Idempotencia: p.Idempotencia, IDExterno: idExterno}); err != nil {
			s.log.WarnContext(ctx, "resposta publicada mas não marcada como enviada", "pergunta", qid, "err", err)
		}
		return protocolo.RespostaDeEnvio{IDExterno: idExterno}, nil
	}
	falhar := func(err error) {
		_ = q.FalharEnvio(context.WithoutCancel(ctx), banco.FalharEnvioParams{AccountID: c.AccountID, Idempotencia: p.Idempotencia, Erro: err.Error()})
	}

	token, err := s.tokenDaConexao(ctx, c.ID)
	if err != nil {
		falhar(err)
		if errors.Is(err, ErrConexaoInativa) {
			return protocolo.RespostaDeEnvio{}, recusa(http.StatusConflict, protocolo.ErroDesconectada,
				"A conta do Mercado Livre desta conversa está desconectada. Conecte de novo em Integrações.")
		}
		return protocolo.RespostaDeEnvio{}, errors.Join(protocolo.ErrIndisponivel, err)
	}
	err = s.ml.Enviar(ctx, token, "/answers", map[string]any{"question_id": qid, "text": p.Texto}, nil)
	if err == nil {
		return concluir()
	}
	falhar(err)
	if transitorio(err) {
		return protocolo.RespostaDeEnvio{}, errors.Join(protocolo.ErrIndisponivel, err)
	}

	// Recusado: a pergunta diz por quê. Respondida com o mesmo texto é a
	// nossa resposta de uma tentativa que caiu no meio.
	var atual perguntaML
	if errLer := s.ml.Obter(ctx, token, "/questions/"+p.Thread.ID+"?api_version=4", &atual); errLer == nil {
		switch {
		case atual.Status == perguntaRespondida && atual.Answer != nil && strings.TrimSpace(atual.Answer.Text) == p.Texto:
			return concluir()
		case atual.Status == perguntaRespondida:
			return protocolo.RespostaDeEnvio{}, recusa(http.StatusConflict, protocolo.ErroJaRespondida,
				"Esta pergunta já foi respondida no Mercado Livre — a resposta aparece na conversa.")
		case motivoDoEncerramento(atual.Status) != "":
			return protocolo.RespostaDeEnvio{}, recusa(http.StatusConflict, protocolo.ErroBloqueada,
				motivoDoEncerramento(atual.Status)+" Não dá mais para responder.")
		case atual.Status == perguntaEmAnalise:
			return protocolo.RespostaDeEnvio{}, recusa(http.StatusConflict, protocolo.ErroForaDaJanela,
				"A pergunta está em análise no Mercado Livre. Responda quando ela voltar ao ar.")
		}
	} else if errors.Is(errLer, ml.ErrNaoEncontrado) {
		return protocolo.RespostaDeEnvio{}, recusa(http.StatusConflict, protocolo.ErroBloqueada,
			"A pergunta não existe mais no Mercado Livre.")
	}
	mensagem := "O Mercado Livre recusou a resposta."
	var e *ml.Erro
	if errors.As(err, &e) && e.Mensagem != "" {
		mensagem = "O Mercado Livre recusou a resposta: " + e.Mensagem
	}
	return protocolo.RespostaDeEnvio{}, recusa(http.StatusUnprocessableEntity, protocolo.ErroNaoPermitido, mensagem)
}

// transitorio: tentar de novo pode dar certo — rede, limite, 5xx, token que
// a renovação resolve.
func transitorio(err error) bool {
	var e *ml.Erro
	switch {
	case errors.Is(err, ml.ErrLimite), errors.Is(err, ml.ErrTokenInvalido), errors.Is(err, context.DeadlineExceeded):
		return true
	case errors.As(err, &e):
		return e.Status >= 500
	case errors.Is(err, ml.ErrNaoEncontrado):
		return false
	}
	return true // rede: "falando com o Mercado Livre: …"
}
