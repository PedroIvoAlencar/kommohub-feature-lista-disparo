package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Imagens e arquivos que a equipe manda pelo painel — até três de uma vez.
//
// O desenho é o da nota de voz: o navegador tem os BYTES, então cada arquivo
// sobe por aqui, vai para o bucket privado da conta, e o provedor recebe um
// endereço assinado de vida curta para buscar. O arquivo fica guardado porque
// a thread precisa mostrá-lo depois.
//
// Tudo o que pode recusar o envio é conferido ANTES de o primeiro arquivo
// sair: janela fechada, canal desconectado, tipo que o canal não aceita,
// arquivo grande demais. Recusar no meio deixaria o lead com metade do que a
// equipe quis mandar — e a equipe sem saber qual metade.

// chaveDeEnvioValida é o formato da chave de idempotência. Ela entra num LIKE,
// e letras, números e hífen não carregam curinga.
var chaveDeEnvioValida = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// anexoRecebido é um arquivo já conferido e guardado, pronto para sair.
type anexoRecebido struct {
	nome  string
	tipo  string
	chave string
	saida anexoClassificado
}

// formDeAnexos é o multipart lido: os arquivos e os campos que os acompanham.
type formDeAnexos struct {
	legenda  string
	takeover *bool
	anexos   []anexoRecebido
}

// SendAttachments confere, guarda e manda os arquivos, e grava cada um na thread.
func (s *Servidor) SendAttachments(ctx context.Context, req gen.SendAttachmentsRequestObject) (gen.SendAttachmentsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	chave := req.Params.IdempotencyKey
	if !chaveDeEnvioValida.MatchString(chave) {
		return nil, transport.BadRequest("A chave do envio veio num formato inválido. Recarregue o painel e envie de novo.")
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Escolha ao menos um arquivo para enviar.")
	}
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	if s.midia == nil {
		return gen.SendAttachments424JSONResponse{
			Code:  "midia_sem_armazenamento",
			Error: "Esta instalação não tem armazenamento de mídia configurado, e sem ele não há de onde o WhatsApp ou o Instagram buscarem o arquivo. Mande o conteúdo por texto.",
		}, nil
	}
	// O reenvio devolve o que já saiu, sem ler o corpo nem subir nada.
	if ja, err := s.q().ListarEnvioPorIdempotenciaV1(ctx, dbv1.ListarEnvioPorIdempotenciaV1Params{
		AccountID: req.AccountID, ConversationID: conv.ID, Chave: chave,
	}); err == nil && len(ja) > 0 {
		return gen.SendAttachments201JSONResponse(s.resultadoDoEnvio(ctx, req.AccountID, ja, nil)), nil
	}
	trava := req.AccountID.String() + ":" + chave
	if _, ocupado := s.enviosDeAnexo.LoadOrStore(trava, struct{}{}); ocupado {
		return nil, transport.Conflict("envio_em_andamento", "Este envio já está saindo. Aguarde a conversa atualizar.")
	}
	defer s.enviosDeAnexo.Delete(trava)

	// Numa integração os fios não aceitam anexo (a pergunta do anúncio é só
	// texto): recusar antes do upload.
	if ehIntegracao(conv) {
		return nil, transport.BadRequest("Esta conversa não aceita anexos, só texto.")
	}
	// O destino (telefone, número conectado, a janela do Instagram) antes do
	// upload: conversa para onde não dá para mandar não sobe nada.
	sd, err := s.saidaDaConversa(ctx, req.AccountID, conv, enviaHumano)
	if err != nil {
		return nil, erroSemDestino(err)
	}
	canal := canalDaConversa(conv)

	form, err := s.lerAnexos(ctx, req.AccountID, canal, req.Body)
	if err != nil {
		return nil, err
	}
	takeover := form.takeover == nil || *form.takeover
	enviadas, falhas, err := s.enviarAnexos(ctx, req.AccountID, conv, sd, canal, chave, form, takeover)
	if err != nil {
		return nil, err
	}
	s.dispararMensagemEnviada(ctx, req.AccountID, conv, form.legenda)
	return gen.SendAttachments201JSONResponse(s.resultadoDoEnvio(ctx, req.AccountID, enviadas, falhas)), nil
}

// lerAnexos percorre o multipart uma vez, um arquivo por vez: lê, confere,
// guarda no bucket e só então lê o próximo — no máximo um arquivo na memória.
// A legenda pode vir antes ou depois dos arquivos; nada aqui assume ordem.
// Recusa no meio apaga o que já foi guardado e lê o resto do corpo, para o
// navegador receber a resposta em vez de uma conexão cortada.
func (s *Servidor) lerAnexos(ctx context.Context, contaID uuid.UUID, canal janela.Canal, r *multipart.Reader) (formDeAnexos, error) {
	var f formDeAnexos
	falhar := func(err error) (formDeAnexos, error) {
		s.apagarAnexos(ctx, contaID, f.anexos)
		drenar(r)
		return formDeAnexos{}, err
	}
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return falhar(erroNaLeituraDosAnexos(err))
		}
		switch {
		case p.FileName() != "" || p.FormName() == "files":
			if len(f.anexos) == maximoDeAnexos {
				_ = p.Close()
				return falhar(transport.BadRequest(fmt.Sprintf("Mande no máximo %d arquivos por vez.", maximoDeAnexos)))
			}
			bruto := p.FileName()
			dados, err := io.ReadAll(io.LimitReader(p, tetoDeAnexo+1))
			_ = p.Close()
			if err != nil {
				return falhar(erroNaLeituraDosAnexos(err))
			}
			tipo, doConteudo := tipoDoAnexo(p, bruto, dados)
			nome := nomeParaExibir(bruto, tipo)
			if len(dados) > tetoDeAnexo {
				return falhar(&transport.ErroAPI{
					Status: http.StatusRequestEntityTooLarge, Code: "arquivo_grande_demais",
					Msg: fmt.Sprintf("'%s' passa de 16 MB. Diminua o arquivo ou mande um link para ele.", nome),
				})
			}
			if len(dados) == 0 {
				return falhar(transport.BadRequest(fmt.Sprintf("'%s' veio vazio.", nome)))
			}
			saida, err := classificarAnexo(canal, tipo, doConteudo, len(dados), nome)
			if err != nil {
				return falhar(err)
			}
			chave, err := s.midia.GuardarAnexo(ctx, contaID, nome, tipo, dados)
			if err != nil {
				s.log.ErrorContext(ctx, "não gravei o anexo no bucket", "conta", contaID, "err", err)
				return falhar(transport.Interno(err))
			}
			f.anexos = append(f.anexos, anexoRecebido{nome: nome, tipo: tipo, chave: chave, saida: saida})
		case p.FormName() == "caption":
			// Lê além do teto para saber que passou dele.
			f.legenda = textoDoCampo(p, 4*tetoDaLegenda+4)
		case p.FormName() == "takeover":
			v := textoDoCampo(p, 8) != "false"
			f.takeover = &v
		default:
			_ = p.Close()
		}
	}
	if len(f.anexos) == 0 {
		return falhar(transport.BadRequest("Escolha ao menos um arquivo para enviar."))
	}
	if utf8.RuneCountInString(f.legenda) > tetoDaLegenda {
		return falhar(transport.BadRequest(fmt.Sprintf("O texto que acompanha os arquivos vai até %d caracteres. Encurte ou mande o resto numa mensagem.", tetoDaLegenda)))
	}
	return f, nil
}

// enviarAnexos manda na ordem e grava cada parte assim que ela sai — o eco da
// Meta chega em segundos e procura a mensagem pelo id. Se o provedor recusar
// um arquivo, os seguintes não saem: o que já saiu volta em enviadas e o resto
// em falhas. Se nada saiu, é erro comum.
func (s *Servidor) enviarAnexos(
	ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, sd saida, canal janela.Canal,
	chave string, f formDeAnexos, takeover bool,
) ([]dbv1.Message, []gen.AttachmentFailure, error) {
	var enviadas []dbv1.Message

	// O Instagram não aceita legenda: o texto sai antes, como mensagem.
	if canal == janela.Instagram && f.legenda != "" {
		for j, parte := range partesParaOInstagram([]string{f.legenda}) {
			id, err := sd.EnviarTexto(ctx, parte, "")
			if err != nil {
				if len(enviadas) == 0 {
					s.apagarAnexos(ctx, contaID, f.anexos)
					return nil, nil, erroDoEnvioDeAnexo(canal, err)
				}
				s.apagarAnexos(ctx, contaID, f.anexos)
				return enviadas, falhasAPartirDe(f.anexos, 0, err), nil
			}
			m, err := s.gravarParteDoEnvio(ctx, contaID, conv.ID, dbv1.InserirAnexoDoPainelV1Params{
				Type: string(gen.MessageTypeText), Body: parte, ExternalID: idOuNada(id),
				Idempotencia: fmt.Sprintf("%s:texto%d", chave, j),
			}, takeover)
			if err != nil {
				return nil, nil, err
			}
			enviadas = append(enviadas, m)
		}
	}

	for i, a := range f.anexos {
		legenda, nomeArquivo := "", ""
		if canal == janela.WhatsApp && i == 0 {
			legenda = f.legenda
		}
		if a.saida.midia == conversation.MidiaDocumento {
			nomeArquivo = a.nome
		}
		endereco, err := s.midia.URLTemporaria(ctx, contaID, a.chave, validadeDaURLDeMidia)
		var id conversation.IDExterno
		if err == nil {
			id, err = sd.EnviarMidia(ctx, a.saida.midia, endereco, legenda, nomeArquivo, uuid.NewString())
		}
		if err != nil {
			s.apagarAnexos(ctx, contaID, f.anexos[i:])
			if len(enviadas) == 0 {
				return nil, nil, erroDoEnvioDeAnexo(canal, err)
			}
			s.log.WarnContext(ctx, "anexo recusado no meio do envio", "conta", contaID, "conversa", conv.ID, "arquivo", a.nome, "err", err)
			return enviadas, falhasAPartirDe(f.anexos, i, err), nil
		}
		m, err := s.gravarParteDoEnvio(ctx, contaID, conv.ID, dbv1.InserirAnexoDoPainelV1Params{
			Type: string(a.saida.mensagem), Body: legenda, ExternalID: idOuNada(id),
			MediaKey: a.chave, MediaMime: a.tipo, MediaName: a.nome,
			Idempotencia: fmt.Sprintf("%s:%d", chave, i),
		}, takeover)
		if err != nil {
			return nil, nil, err
		}
		enviadas = append(enviadas, m)
	}
	return enviadas, nil, nil
}

// gravarParteDoEnvio insere a parte e reflete o efeito na conversa, como toda
// mensagem do painel: assume e toca o relógio.
func (s *Servidor) gravarParteDoEnvio(ctx context.Context, contaID, conversaID uuid.UUID, p dbv1.InserirAnexoDoPainelV1Params, takeover bool) (dbv1.Message, error) {
	p.AccountID, p.ConversationID = contaID, conversaID
	var m dbv1.Message
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		if m, err = q.InserirAnexoDoPainelV1(ctx, p); err != nil {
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
		s.log.ErrorContext(ctx, "a parte do envio saiu, mas não foi gravada na thread", "conta", contaID, "conversa", conversaID, "err", err)
		return dbv1.Message{}, transport.Interno(err)
	}
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conversaID)
	return m, nil
}

// resultadoDoEnvio monta a resposta, com a URL de cada arquivo assinada agora.
func (s *Servidor) resultadoDoEnvio(ctx context.Context, contaID uuid.UUID, msgs []dbv1.Message, falhas []gen.AttachmentFailure) gen.AttachmentSendResult {
	out := gen.AttachmentSendResult{Messages: make([]gen.Message, 0, len(msgs)), Failed: falhas}
	if out.Failed == nil {
		out.Failed = []gen.AttachmentFailure{}
	}
	for _, m := range msgs {
		out.Messages = append(out.Messages, s.comMidiaAssinada(ctx, contaID, paraMensagemV1(m), m.MediaKey))
	}
	return out
}

// apagarAnexos tira do bucket o que foi guardado e não saiu.
func (s *Servidor) apagarAnexos(ctx context.Context, contaID uuid.UUID, anexos []anexoRecebido) {
	for _, a := range anexos {
		if err := s.midia.Apagar(ctx, contaID, a.chave); err != nil {
			s.log.WarnContext(ctx, "anexo que não saiu ficou no bucket", "conta", contaID, "chave", a.chave, "err", err)
		}
	}
}

// falhasAPartirDe descreve o arquivo recusado e os que ficaram atrás dele.
func falhasAPartirDe(anexos []anexoRecebido, i int, err error) []gen.AttachmentFailure {
	out := make([]gen.AttachmentFailure, 0, len(anexos)-i)
	for k := i; k < len(anexos); k++ {
		motivo := "Não saiu porque o arquivo anterior foi recusado. Envie de novo."
		if k == i {
			motivo = motivoDaRecusa(err)
		}
		out = append(out, gen.AttachmentFailure{Index: k, FileName: anexos[k].nome, Error: motivo})
	}
	return out
}

// motivoDaRecusa é o porquê que a equipe lê ao lado do arquivo que não saiu.
func motivoDaRecusa(err error) string {
	switch {
	case errors.Is(err, conversation.ErrLimiteDeEnvio):
		return "O provedor pediu para desacelerar. Aguarde um instante e envie de novo."
	case errors.Is(err, conversation.ErrCanalDesconectado):
		return "O canal desconectou no meio do envio. Reconecte e envie de novo."
	case errors.Is(err, conversation.ErrForaDaJanela):
		return "A janela de resposta do Instagram fechou no meio do envio."
	}
	return "O provedor não aceitou este arquivo. Confira o formato e envie de novo."
}

// erroDoEnvioDeAnexo é a resposta quando nada saiu.
func erroDoEnvioDeAnexo(canal janela.Canal, err error) error {
	switch {
	case recusaDoCanal(err):
		return erroSemDestino(err)
	case canal == janela.Instagram && errors.Is(err, conversation.ErrCanalDesconectado):
		return transport.Conflict("canal_desconectado", "O Instagram desta conta está desconectado. Reconecte em Configurações › Instagram e envie de novo.")
	case errors.Is(err, conversation.ErrCanalDesconectado), errors.Is(err, conversation.ErrLimiteDeEnvio):
		return erroDoCanal(err)
	}
	return &transport.ErroAPI{
		Status: http.StatusInternalServerError, Code: "envio_recusado",
		Msg: "O provedor não aceitou o arquivo. Confira o formato e envie de novo; se repetir, mande por outro caminho.",
	}
}

// erroNaLeituraDosAnexos traduz a leitura interrompida do corpo: passar do teto do
// upload é 413, o resto é pedido quebrado no meio.
func erroNaLeituraDosAnexos(err error) error {
	var maximo *http.MaxBytesError
	if errors.As(err, &maximo) {
		return &transport.ErroAPI{
			Status: http.StatusRequestEntityTooLarge, Code: "arquivo_grande_demais",
			Msg: "O envio passa do limite. Mande até 3 arquivos de até 16 MB cada.",
		}
	}
	return transport.BadRequest("Não consegui ler os arquivos enviados. Envie de novo.")
}

// drenar lê o resto do multipart. Responder sem ler o corpo que o navegador
// ainda está mandando faz ele mostrar "conexão cortada" no lugar do motivo.
func drenar(r *multipart.Reader) {
	for {
		p, err := r.NextPart()
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, p)
		_ = p.Close()
	}
}

func idOuNada(id conversation.IDExterno) *string {
	if id == "" {
		return nil
	}
	v := string(id)
	return &v
}
