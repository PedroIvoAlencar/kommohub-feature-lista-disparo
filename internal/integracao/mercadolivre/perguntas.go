package mercadolivre

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// As perguntas dos anúncios.
//
// O tópico questions só diz QUAL pergunta mudou; o estado se lê nela. E cada
// estado vira sempre o mesmo conjunto de eventos — o núcleo deduplica pelo id,
// então reprocessar a mesma pergunta (reentrega, reconciliação) não repete
// nada:
//
//   - pergunta:<id>             a fala do comprador
//   - resposta:<id>             a resposta dada FORA do KommoHub (site, app)
//   - pergunta-encerrada:<id>   a pergunta saiu do ar sem resposta

// Status de uma pergunta no Mercado Livre.
const (
	perguntaSemResposta       = "UNANSWERED"
	perguntaRespondida        = "ANSWERED"
	perguntaEncerrada         = "CLOSED_UNANSWERED" // o anúncio fechou antes
	perguntaEmAnalise         = "UNDER_REVIEW"
	perguntaBanida            = "BANNED"
	perguntaApagada           = "DELETED"
	perguntaDesabilitada      = "DISABLED"
	limiteDaRespostaNoAnuncio = 2000
)

// perguntaML é a pergunta como a API devolve (api_version=4). A busca traz o
// comprador em from.id; a leitura por id, às vezes, em buyer_id.
type perguntaML struct {
	ID          int64  `json:"id"`
	SellerID    int64  `json:"seller_id"`
	BuyerID     int64  `json:"buyer_id"`
	ItemID      string `json:"item_id"`
	Status      string `json:"status"`
	Text        string `json:"text"`
	DateCreated string `json:"date_created"`
	From        struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Answer *struct {
		Text        string `json:"text"`
		Status      string `json:"status"`
		DateCreated string `json:"date_created"`
	} `json:"answer"`
}

func (p perguntaML) comprador() int64 {
	if p.From.ID != 0 {
		return p.From.ID
	}
	return p.BuyerID
}

// motivoDoEncerramento é o que a conversa mostra quando a pergunta sai do ar.
// Vazio: a pergunta continua aberta.
func motivoDoEncerramento(status string) string {
	switch status {
	case perguntaEncerrada:
		return "O anúncio foi encerrado antes de a pergunta ser respondida."
	case perguntaBanida:
		return "O Mercado Livre removeu a pergunta por violar as regras do site."
	case perguntaApagada:
		return "A pergunta foi apagada no Mercado Livre."
	case perguntaDesabilitada:
		return "O Mercado Livre desabilitou a pergunta."
	}
	return ""
}

// tratarPergunta é o tratador do tópico questions.
func (s *Servico) tratarPergunta(ctx context.Context, n banco.Notificacao, c banco.Conexao) (string, string, error) {
	id, ok := idDaPergunta(n.Recurso)
	if !ok {
		return "descartada", "recurso de pergunta ilegível: " + n.Recurso, nil
	}
	token, err := s.tokenDaConexao(ctx, c.ID)
	if errors.Is(err, ErrConexaoInativa) {
		return "descartada", "a conexão do vendedor não está ativa", nil
	}
	if err != nil {
		return "", "", err
	}
	var p perguntaML
	err = s.ml.Obter(ctx, token, "/questions/"+id+"?api_version=4", &p)
	if errors.Is(err, ml.ErrNaoEncontrado) {
		return "descartada", "a pergunta não existe mais no Mercado Livre", nil
	}
	if err != nil {
		return "", "", err
	}
	if p.SellerID != 0 && p.SellerID != c.SellerID {
		return "descartada", "a pergunta é de outro vendedor", nil
	}
	eventos, err := s.eventosDaPergunta(ctx, token, c, p)
	if err != nil {
		return "", "", err
	}
	if err := s.enfileirarTodos(ctx, eventos); err != nil {
		return "", "", err
	}
	return "processada", "", nil
}

// idDaPergunta lê o id no recurso da notificação ("/questions/13457").
func idDaPergunta(recurso string) (string, bool) {
	id, ok := strings.CutPrefix(recurso, "/questions/")
	if !ok {
		return "", false
	}
	_, err := strconv.ParseInt(id, 10, 64)
	return id, err == nil
}

// eventosDaPergunta traduz o estado da pergunta. A ordem importa: a fala vem
// antes da resposta e do encerramento — o núcleo cria a conversa na fala.
func (s *Servico) eventosDaPergunta(ctx context.Context, token string, c banco.Conexao, p perguntaML) ([]protocolo.Evento, error) {
	qid := strconv.FormatInt(p.ID, 10)
	thread := protocolo.Thread{Tipo: ThreadPergunta, ID: qid}
	vendedor := strconv.FormatInt(c.SellerID, 10)
	comprador := s.compradorML(ctx, token, p.comprador())
	anuncio := s.anuncioML(ctx, token, p.ItemID)
	evento := func(id string, em time.Time, m protocolo.Mensagem) protocolo.Evento {
		m.ID = id
		return protocolo.Evento{
			ID: id, Tipo: protocolo.EventoMensagem, ContaID: c.AccountID, ContaExterna: vendedor,
			Em: em, Mensagem: &m,
		}
	}

	var eventos []protocolo.Evento
	feita := tempoDoML(p.DateCreated, s.agora())
	// Pergunta banida chega sem texto: não há fala a mostrar, só o encerramento.
	if texto := strings.TrimSpace(p.Text); texto != "" {
		eventos = append(eventos, evento("pergunta:"+qid, feita, protocolo.Mensagem{
			Direcao: protocolo.DirecaoEntrada, De: comprador, Thread: thread, Texto: texto, Contexto: anuncio,
		}))
	}
	switch p.Status {
	case perguntaRespondida:
		if p.Answer == nil || strings.TrimSpace(p.Answer.Text) == "" {
			break
		}
		nossa, err := s.q().RespondidaPeloKommoHub(ctx, banco.RespondidaPeloKommoHubParams{
			ConexaoID: c.ID, ThreadTipo: ThreadPergunta, ThreadID: qid,
		})
		if err != nil {
			return nil, err
		}
		if !nossa {
			eventos = append(eventos, evento("resposta:"+qid, tempoDoML(p.Answer.DateCreated, feita), protocolo.Mensagem{
				Direcao: protocolo.DirecaoSaida, De: protocolo.Interlocutor{ID: vendedor, Usuario: c.Apelido},
				Thread: thread, Texto: strings.TrimSpace(p.Answer.Text), Contexto: anuncio,
			}))
		}
	case perguntaEncerrada, perguntaBanida, perguntaApagada, perguntaDesabilitada:
		fechada := thread
		fechada.Encerrada = true
		fechada.Bloqueada = p.Status == perguntaBanida
		fechada.Motivo = motivoDoEncerramento(p.Status)
		eventos = append(eventos, evento("pergunta-encerrada:"+qid, s.agora(), protocolo.Mensagem{
			Direcao: protocolo.DirecaoEntrada, De: comprador, Thread: fechada, Contexto: anuncio,
		}))
	}
	return eventos, nil
}

// enfileirarTodos grava os eventos juntos: ou a pergunta e a resposta entram,
// ou nenhuma — a notificação é reprocessada inteira.
func (s *Servico) enfileirarTodos(ctx context.Context, eventos []protocolo.Evento) error {
	if len(eventos) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := banco.New(tx)
	for _, ev := range eventos {
		if err := s.enfileirar(ctx, q, ev); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// compradorML é quem perguntou, com o apelido público. Sem o apelido (o
// Mercado Livre fora, usuário que sumiu), vai só o id: a conversa nasce
// assim mesmo.
func (s *Servico) compradorML(ctx context.Context, token string, id int64) protocolo.Interlocutor {
	if id == 0 {
		return protocolo.Interlocutor{ID: "desconhecido"}
	}
	quem := protocolo.Interlocutor{ID: strconv.FormatInt(id, 10)}
	if c, err := s.q().BuscarComprador(ctx, id); err == nil {
		quem.Usuario = c.Apelido
		return quem
	}
	var u ml.Usuario
	if err := s.ml.Obter(ctx, token, "/users/"+quem.ID, &u); err != nil {
		s.log.InfoContext(ctx, "não li o apelido do comprador", "comprador", id, "err", err)
		return quem
	}
	quem.Usuario = u.Nickname
	_ = s.q().GuardarComprador(ctx, banco.GuardarCompradorParams{UserID: id, Apelido: u.Nickname})
	return quem
}

// itemML é o anúncio como a API devolve.
type itemML struct {
	ID                string  `json:"id"`
	Title             string  `json:"title"`
	Price             float64 `json:"price"`
	CurrencyID        string  `json:"currency_id"`
	AvailableQuantity int     `json:"available_quantity"`
	Permalink         string  `json:"permalink"`
	Thumbnail         string  `json:"thumbnail"`
	SecureThumbnail   string  `json:"secure_thumbnail"`
}

// anuncioML é o anúncio perguntado: título, preço, estoque e link — o que o
// painel mostra junto da pergunta e o que a IA precisa para responder.
func (s *Servico) anuncioML(ctx context.Context, token, itemID string) protocolo.Contexto {
	if itemID == "" {
		return protocolo.Contexto{}
	}
	out := protocolo.Contexto{ItemID: itemID}
	if a, err := s.q().BuscarAnuncio(ctx, itemID); err == nil {
		out.Titulo, out.Preco, out.Moeda, out.Link, out.Miniatura = a.Titulo, a.Preco, a.Moeda, a.Link, a.Miniatura
		if a.Estoque != nil {
			e := int(*a.Estoque)
			out.Estoque = &e
		}
		return out
	} else if !errors.Is(err, pgx.ErrNoRows) {
		s.log.WarnContext(ctx, "não li o anúncio guardado", "anuncio", itemID, "err", err)
	}
	var it itemML
	if err := s.ml.Obter(ctx, token, "/items/"+itemID, &it); err != nil {
		s.log.InfoContext(ctx, "não li o anúncio da pergunta", "anuncio", itemID, "err", err)
		return out
	}
	miniatura := it.SecureThumbnail
	if miniatura == "" {
		miniatura = it.Thumbnail
	}
	preco, estoque := it.Price, it.AvailableQuantity
	out.Titulo, out.Preco, out.Moeda, out.Estoque, out.Link, out.Miniatura =
		it.Title, &preco, it.CurrencyID, &estoque, it.Permalink, miniatura
	e64 := int64(estoque)
	_ = s.q().GuardarAnuncio(ctx, banco.GuardarAnuncioParams{
		ItemID: itemID, Titulo: it.Title, Preco: &preco, Moeda: it.CurrencyID, Estoque: &e64,
		Link: it.Permalink, Miniatura: miniatura,
	})
	return out
}

// tempoDoML lê as datas do Mercado Livre ("2021-02-16T14:50:27.938-04:00").
func tempoDoML(valor string, padrao time.Time) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, valor); err == nil {
		return t
	}
	return padrao
}

// ---------------------------------------------------------------- reconciliação

// intervaloDaReconciliacao: de quanto em quanto tempo o serviço confere se
// alguma pergunta ficou sem notificação. O Mercado Livre desiste de entregar
// depois de algumas tentativas; sem isto, a pergunta perdida só apareceria
// quando o comprador perguntasse de novo.
const intervaloDaReconciliacao = 10 * time.Minute

// reconciliar anota na caixa de entrada as perguntas sem resposta e os
// pacotes com mensagem não lida de todos os vendedores conectados. É a mesma
// caixa das notificações: quem processa é o mesmo laço, com a mesma
// deduplicação.
func (s *Servico) reconciliar(ctx context.Context) {
	conexoes, err := s.q().ConexoesConectadas(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "não li as conexões para conferir as perguntas", "err", err)
		return
	}
	for _, c := range conexoes {
		if n, err := s.reconciliarConexao(ctx, c); err != nil {
			s.log.WarnContext(ctx, "conferência do Mercado Livre falhou", "conta", c.AccountID, "vendedor", c.SellerID, "err", err)
		} else if n > 0 {
			s.log.InfoContext(ctx, "pendências do Mercado Livre conferidas", "conta", c.AccountID, "vendedor", c.SellerID, "anotadas", n)
		}
	}
}

// buscaDePerguntas é a página da busca de perguntas.
type buscaDePerguntas struct {
	Total     int          `json:"total"`
	Questions []perguntaML `json:"questions"`
}

// paginaDaBusca e tetoDaBusca: o Mercado Livre devolve até 50 por página; mais
// de 1.000 perguntas sem resposta é caso para a equipe, não para um laço.
const (
	paginaDaBusca = 50
	tetoDaBusca   = 1000
)

func (s *Servico) reconciliarConexao(ctx context.Context, c banco.Conexao) (int, error) {
	token, err := s.tokenDaConexao(ctx, c.ID)
	if err != nil {
		return 0, err
	}
	anotadas := 0
	for offset := 0; offset < tetoDaBusca; offset += paginaDaBusca {
		var pagina buscaDePerguntas
		caminho := "/questions/search?seller_id=" + strconv.FormatInt(c.SellerID, 10) +
			"&status=" + perguntaSemResposta + "&api_version=4&sort_fields=date_created&sort_types=ASC" +
			"&limit=" + strconv.Itoa(paginaDaBusca) + "&offset=" + strconv.Itoa(offset)
		if err := s.ml.Obter(ctx, token, caminho, &pagina); err != nil {
			return anotadas, err
		}
		for _, p := range pagina.Questions {
			// recebida_ml fixa: a mesma pergunta conferida de novo não entra
			// duas vezes na caixa.
			if err := s.q().AnotarNotificacao(ctx, banco.AnotarNotificacaoParams{
				AccountID: c.AccountID, SellerID: c.SellerID, Topico: "questions",
				Recurso: "/questions/" + strconv.FormatInt(p.ID, 10), RecebidaMl: "reconciliacao", Origem: "reconciliacao",
			}); err != nil {
				return anotadas, err
			}
			anotadas++
		}
		if len(pagina.Questions) < paginaDaBusca {
			break
		}
	}
	n, err := s.reconciliarMensagens(ctx, c, token)
	anotadas += n
	if err != nil {
		return anotadas, err
	}
	n, err = s.reconciliarPedidos(ctx, c, token)
	anotadas += n
	if err != nil {
		return anotadas, err
	}
	if anotadas > 0 {
		select {
		case s.acordarCaixa <- struct{}{}:
		default:
		}
	}
	return anotadas, nil
}
