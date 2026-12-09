package mercadolivre

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// O pós-venda: as mensagens de cada venda.
//
// A notificação do tópico messages traz o id de UMA mensagem; dela se chega ao
// pacote da venda, e o pacote é lido inteiro — é ele que diz a conversa toda e
// se ela está bloqueada. Cada mensagem vira um evento com o id dela, então ler
// o pacote de novo (outra mensagem, a conferência) não repete nada no núcleo.
//
// Desde 2026 o Mercado Livre põe um agente no meio de parte dessas conversas:
// a mensagem do comprador chega com o id do agente, e a resposta vai para o
// agente. Quem comprou se lê no pacote (compradorDoPacote).

// agenteDaMensageriaMLB é o "comprador" das conversas intermediadas no Brasil
// — o id que a documentação do Mercado Livre manda pôr no "to".
const agenteDaMensageriaMLB = 3037675074

// limiteDoPosVenda é o teto de caracteres da mensagem do vendedor.
const limiteDoPosVenda = 350

// idDoML aceita o id que a API às vezes manda como número, às vezes como texto.
type idDoML string

func (i *idDoML) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(b, `"`)
	if string(b) == "null" {
		*i = ""
		return nil
	}
	*i = idDoML(b)
	return nil
}

type mensagemDoPacote struct {
	ID   string `json:"id"`
	From struct {
		UserID idDoML `json:"user_id"`
	} `json:"from"`
	Status      string `json:"status"`
	Text        string `json:"text"`
	MessageDate struct {
		Created  string `json:"created"`
		Received string `json:"received"`
	} `json:"message_date"`
	MessageResources []struct {
		ID   idDoML `json:"id"`
		Name string `json:"name"`
	} `json:"message_resources"`
}

type conversaDoPacote struct {
	ConversationStatus *struct {
		Path       string `json:"path"`
		Status     string `json:"status"`
		Substatus  string `json:"substatus"`
		StatusDate string `json:"status_date"`
	} `json:"conversation_status"`
	Messages []mensagemDoPacote `json:"messages"`
}

func (c conversaDoPacote) bloqueada() bool {
	return c.ConversationStatus != nil && c.ConversationStatus.Status == "blocked"
}

// intermediada: a conversa passa pelo agente do Mercado Livre — o caminho dela
// ganha "/conversations/".
func (c conversaDoPacote) intermediada() bool {
	return c.ConversationStatus != nil && strings.Contains(c.ConversationStatus.Path, "/conversations/")
}

// motivoDoBloqueio é o porquê do bloqueio, para a pessoa ler na conversa.
func motivoDoBloqueio(substatus string) string {
	switch substatus {
	case "blocked_by_time":
		return "O Mercado Livre fechou a conversa: passaram 30 dias desde a última mensagem. Ela reabre se o comprador escrever."
	case "blocked_by_buyer":
		return "O comprador bloqueou as mensagens desta venda."
	case "blocked_by_mediation", "blocked_by_mediation_fbm":
		return "Há uma mediação em andamento nesta venda: as mensagens ficam bloqueadas até ela terminar."
	case "blocked_by_fulfillment":
		return "Venda Full: as mensagens abrem quando o pacote for entregue."
	case "blocked_by_payment":
		return "O pagamento desta venda ainda não foi confirmado: as mensagens abrem quando ele for."
	case "blocked_by_cancelled_order", "blocked_by_cancelled_order_by_fraud", "blocked_by_cancelled_order_hidden":
		return "A venda foi cancelada, e o Mercado Livre fechou as mensagens."
	case "blocked_by_refund":
		return "Houve reembolso nesta venda: a conversa só reabre se o comprador escrever."
	case "blocked_by_message_pending_review":
		return "A conversa está em revisão no Mercado Livre. Responda quando ela for liberada."
	case "blocked_by_ai_assistant", "blocked_by_ai_assistant_expired", "blocked_by_ai_assistant_contact_closed":
		return "O assistente do Mercado Livre está cuidando desta conversa, e o vendedor não pode responder por aqui."
	}
	if substatus == "" {
		return "O Mercado Livre bloqueou as mensagens desta venda."
	}
	return "O Mercado Livre bloqueou as mensagens desta venda (" + substatus + ")."
}

// pacoteDoRecurso lê o pacote no recurso da conferência
// ("/packs/2000000089077943/sellers/415458330").
func pacoteDoRecurso(recurso string) (string, bool) {
	resto, ok := strings.CutPrefix(recurso, "/packs/")
	if !ok {
		return "", false
	}
	pack, _, _ := strings.Cut(resto, "/")
	return pack, pack != ""
}

// tratarMensagem é o tratador do tópico messages.
func (s *Servico) tratarMensagem(ctx context.Context, n banco.Notificacao, c banco.Conexao) (string, string, error) {
	token, err := s.tokenDaConexao(ctx, c.ID)
	if errors.Is(err, ErrConexaoInativa) {
		return "descartada", "a conexão do vendedor não está ativa", nil
	}
	if err != nil {
		return "", "", err
	}
	pack, ok := pacoteDoRecurso(n.Recurso)
	if !ok {
		pack, err = s.pacoteDaMensagem(ctx, token, n.Recurso)
		if errors.Is(err, ml.ErrNaoEncontrado) {
			return "descartada", "a mensagem não existe mais no Mercado Livre", nil
		}
		if err != nil {
			return "", "", err
		}
		if pack == "" {
			return "descartada", "a mensagem não é de uma venda", nil
		}
	}
	eventos, err := s.eventosDoPacote(ctx, token, c, pack)
	if err != nil {
		return "", "", err
	}
	if err := s.enfileirarTodos(ctx, eventos); err != nil {
		return "", "", err
	}
	return "processada", "", nil
}

// pacoteDaMensagem descobre de que venda é a mensagem notificada.
func (s *Servico) pacoteDaMensagem(ctx context.Context, token, id string) (string, error) {
	var r struct {
		Messages   []mensagemDoPacote `json:"messages"`
		Resource   string             `json:"resource"`
		ResourceID idDoML             `json:"resource_id"`
	}
	if err := s.ml.Obter(ctx, token, "/messages/"+url.PathEscape(id)+"?tag=post_sale", &r); err != nil {
		return "", err
	}
	for _, m := range r.Messages {
		for _, rec := range m.MessageResources {
			if rec.Name == "packs" && rec.ID != "" {
				return string(rec.ID), nil
			}
		}
	}
	// Formato antigo: a mensagem aponta o pedido, e o pedido sem pacote vale
	// como pacote (a documentação manda usar o order_id no lugar).
	if r.Resource == "orders" {
		return string(r.ResourceID), nil
	}
	return "", nil
}

// eventosDoPacote lê a conversa da venda e diz ao núcleo o que ele ainda não
// viu: as mensagens, em ordem, e o bloqueio — depois das mensagens, para o
// estado final do fio ser o de agora.
func (s *Servico) eventosDoPacote(ctx context.Context, token string, c banco.Conexao, pack string) ([]protocolo.Evento, error) {
	vendedor := strconv.FormatInt(c.SellerID, 10)
	var conv conversaDoPacote
	if err := s.ml.Obter(ctx, token, "/messages/packs/"+url.PathEscape(pack)+"/sellers/"+vendedor+
		"?tag=post_sale&mark_as_read=false&limit=100", &conv); err != nil {
		return nil, err
	}
	comprador, contexto := s.compradorDoPacote(ctx, token, pack)
	thread := protocolo.Thread{Tipo: ThreadPosVenda, ID: pack}
	evento := func(id string, em time.Time, m protocolo.Mensagem) protocolo.Evento {
		m.ID = id
		return protocolo.Evento{
			ID: id, Tipo: protocolo.EventoMensagem, ContaID: c.AccountID, ContaExterna: vendedor, Em: em, Mensagem: &m,
		}
	}
	quando := func(m mensagemDoPacote) time.Time {
		if m.MessageDate.Created != "" {
			return tempoDoML(m.MessageDate.Created, s.agora())
		}
		return tempoDoML(m.MessageDate.Received, s.agora())
	}
	mensagens := append([]mensagemDoPacote(nil), conv.Messages...)
	sort.SliceStable(mensagens, func(i, j int) bool { return quando(mensagens[i]).Before(quando(mensagens[j])) })

	var eventos []protocolo.Evento
	for _, m := range mensagens {
		texto := strings.TrimSpace(m.Text)
		if texto == "" || m.ID == "" || strings.EqualFold(m.Status, "rejected") {
			continue
		}
		id := "pos-venda:" + m.ID
		if string(m.From.UserID) == vendedor {
			nossa, err := s.q().MensagemNossaNoFio(ctx, banco.MensagemNossaNoFioParams{
				ConexaoID: c.ID, ThreadTipo: ThreadPosVenda, ThreadID: pack, IDExterno: id, Texto: texto,
			})
			if err != nil {
				return nil, err
			}
			if nossa {
				continue
			}
			eventos = append(eventos, evento(id, quando(m), protocolo.Mensagem{
				Direcao: protocolo.DirecaoSaida, De: protocolo.Interlocutor{ID: vendedor, Usuario: c.Apelido},
				Thread: thread, Texto: texto, Contexto: contexto,
			}))
			continue
		}
		eventos = append(eventos, evento(id, quando(m), protocolo.Mensagem{
			Direcao: protocolo.DirecaoEntrada, De: comprador, Thread: thread, Texto: texto, Contexto: contexto,
		}))
	}
	if conv.bloqueada() {
		st := conv.ConversationStatus
		bloqueio := thread
		bloqueio.Bloqueada = true
		bloqueio.Motivo = motivoDoBloqueio(st.Substatus)
		id := "pos-venda-bloqueada:" + pack + ":" + st.Substatus + ":" + st.StatusDate
		eventos = append(eventos, evento(id, tempoDoML(st.StatusDate, s.agora()), protocolo.Mensagem{
			Direcao: protocolo.DirecaoEntrada, De: comprador, Thread: bloqueio, Contexto: contexto,
		}))
	}
	return eventos, nil
}

// pacoteML e pedidoML são o que o pacote e o pedido dizem de quem comprou e
// do quê.
type pacoteML struct {
	Buyer struct {
		ID int64 `json:"id"`
	} `json:"buyer"`
	Orders []struct {
		ID idDoML `json:"id"`
	} `json:"orders"`
}

type pedidoML struct {
	ID    idDoML `json:"id"`
	Buyer struct {
		ID       int64  `json:"id"`
		Nickname string `json:"nickname"`
	} `json:"buyer"`
	OrderItems []struct {
		Item struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"item"`
	} `json:"order_items"`
	TotalAmount float64 `json:"total_amount"`
	CurrencyID  string  `json:"currency_id"`
}

// compradorDoPacote é quem comprou, e o que a conversa cita (a venda e o
// produto). Lido uma vez por pacote. Sem conseguir ler, o comprador fica
// identificado pelo pacote — a conversa nasce assim mesmo, e um pacote nunca
// se mistura com outro.
func (s *Servico) compradorDoPacote(ctx context.Context, token, pack string) (protocolo.Interlocutor, protocolo.Contexto) {
	if p, err := s.q().BuscarPacote(ctx, pack); err == nil {
		quem := protocolo.Interlocutor{ID: strconv.FormatInt(p.CompradorID, 10), Usuario: p.Apelido}
		ctxt := s.contextoDoPacote(ctx, token, pack, p.ItemID, p.Titulo, p.Total, p.Moeda)
		return quem, ctxt
	} else if !errors.Is(err, pgx.ErrNoRows) {
		s.log.WarnContext(ctx, "não li o pacote guardado", "pacote", pack, "err", err)
	}
	anonimo := protocolo.Interlocutor{ID: "pacote:" + pack}

	var pacote pacoteML
	pedidos := []string{pack}
	err := s.ml.Obter(ctx, token, "/packs/"+url.PathEscape(pack), &pacote)
	switch {
	case err == nil && len(pacote.Orders) > 0:
		pedidos = pedidos[:0]
		for _, o := range pacote.Orders {
			pedidos = append(pedidos, string(o.ID))
		}
	case err != nil && !errors.Is(err, ml.ErrNaoEncontrado):
		s.log.InfoContext(ctx, "não li o pacote da venda", "pacote", pack, "err", err)
	}
	var pedido pedidoML
	if err := s.ml.Obter(ctx, token, "/orders/"+url.PathEscape(pedidos[0]), &pedido); err != nil {
		s.log.InfoContext(ctx, "não li o pedido da venda", "pacote", pack, "pedido", pedidos[0], "err", err)
		if pacote.Buyer.ID == 0 {
			return anonimo, protocolo.Contexto{PedidoID: pack}
		}
		return protocolo.Interlocutor{ID: strconv.FormatInt(pacote.Buyer.ID, 10)}, protocolo.Contexto{PedidoID: pack}
	}
	comprador := pedido.Buyer.ID
	if comprador == 0 {
		comprador = pacote.Buyer.ID
	}
	if comprador == 0 {
		return anonimo, protocolo.Contexto{PedidoID: pack}
	}
	var itemID, titulo string
	if len(pedido.OrderItems) > 0 {
		itemID, titulo = pedido.OrderItems[0].Item.ID, pedido.OrderItems[0].Item.Title
	}
	total := pedido.TotalAmount
	_ = s.q().GuardarPacote(ctx, banco.GuardarPacoteParams{
		PackID: pack, CompradorID: comprador, Apelido: pedido.Buyer.Nickname, PedidoID: string(pedido.ID),
		ItemID: itemID, Titulo: titulo, Total: &total, Moeda: pedido.CurrencyID,
	})
	return protocolo.Interlocutor{ID: strconv.FormatInt(comprador, 10), Usuario: pedido.Buyer.Nickname},
		s.contextoDoPacote(ctx, token, pack, itemID, titulo, &total, pedido.CurrencyID)
}

// contextoDoPacote é a venda que a conversa cita: o pacote, o produto (com o
// link e a foto do anúncio) e o total pago.
func (s *Servico) contextoDoPacote(ctx context.Context, token, pack, itemID, titulo string, total *float64, moeda string) protocolo.Contexto {
	c := protocolo.Contexto{PedidoID: pack, ItemID: itemID, Titulo: titulo, Preco: total, Moeda: moeda}
	if itemID != "" {
		a := s.anuncioML(ctx, token, itemID)
		c.Link, c.Miniatura = a.Link, a.Miniatura
		if c.Titulo == "" {
			c.Titulo = a.Titulo
		}
	}
	return c
}

// ---------------------------------------------------------------- a resposta

// soLatin1 diz se o texto cabe no que o pós-venda aceita (ISO-8859-1).
func soLatin1(texto string) bool {
	for _, r := range texto {
		if r > 0xFF {
			return false
		}
	}
	return true
}

// responderPosVenda manda a mensagem na conversa da venda.
func (s *Servico) responderPosVenda(ctx context.Context, c banco.Conexao, p protocolo.PedidoDeEnvio) (protocolo.RespostaDeEnvio, error) {
	pack := p.Thread.ID
	if utf8.RuneCountInString(p.Texto) > limiteDoPosVenda {
		return protocolo.RespostaDeEnvio{}, recusa(http.StatusBadRequest, protocolo.ErroTextoInvalido,
			"A mensagem passa de 350 caracteres, o limite do Mercado Livre no pós-venda. Encurte e envie de novo.")
	}
	if !soLatin1(p.Texto) {
		return protocolo.RespostaDeEnvio{}, recusa(http.StatusBadRequest, protocolo.ErroTextoInvalido,
			"A mensagem tem caractere que o Mercado Livre não aceita no pós-venda (emoji, aspas curvas). Tire e envie de novo.")
	}
	q := s.q()
	if _, err := q.ReservarEnvio(ctx, banco.ReservarEnvioParams{
		AccountID: c.AccountID, Idempotencia: p.Idempotencia, ConexaoID: c.ID,
		ThreadTipo: ThreadPosVenda, ThreadID: pack, Texto: p.Texto,
	}); errors.Is(err, pgx.ErrNoRows) {
		if antes, err := q.BuscarEnvio(ctx, banco.BuscarEnvioParams{AccountID: c.AccountID, Idempotencia: p.Idempotencia}); err == nil && antes.Status == "enviado" {
			return protocolo.RespostaDeEnvio{IDExterno: antes.IDExterno}, nil
		}
	} else if err != nil {
		return protocolo.RespostaDeEnvio{}, err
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
	vendedor := strconv.FormatInt(c.SellerID, 10)
	caminho := "/messages/packs/" + url.PathEscape(pack) + "/sellers/" + vendedor + "?tag=post_sale"

	// O estado da conversa decide antes do envio: bloqueada não adianta
	// tentar, e a intermediada vai para o agente, não para o comprador.
	var conv conversaDoPacote
	if err := s.ml.Obter(ctx, token, caminho+"&mark_as_read=false&limit=1", &conv); err != nil {
		falhar(err)
		if transitorio(err) {
			return protocolo.RespostaDeEnvio{}, errors.Join(protocolo.ErrIndisponivel, err)
		}
		return protocolo.RespostaDeEnvio{}, recusa(http.StatusConflict, protocolo.ErroBloqueada,
			"O Mercado Livre não deixou ler esta conversa para responder.")
	}
	if conv.bloqueada() {
		e := recusa(http.StatusConflict, protocolo.ErroBloqueada, motivoDoBloqueio(conv.ConversationStatus.Substatus))
		falhar(e)
		return protocolo.RespostaDeEnvio{}, e
	}
	para := strconv.Itoa(agenteDaMensageriaMLB)
	if !conv.intermediada() {
		quem, _ := s.compradorDoPacote(ctx, token, pack)
		if strings.HasPrefix(quem.ID, "pacote:") {
			e := recusa(http.StatusConflict, protocolo.ErroNaoEncontrado, "Não consegui saber quem comprou nesta venda para responder.")
			falhar(e)
			return protocolo.RespostaDeEnvio{}, e
		}
		para = quem.ID
	}

	var criada struct {
		ID        string `json:"id"`
		MessageID string `json:"message_id"`
	}
	err = s.ml.Enviar(ctx, token, caminho, map[string]any{
		"from": map[string]string{"user_id": vendedor},
		"to":   map[string]string{"user_id": para},
		"text": p.Texto,
	}, &criada)
	if err != nil {
		falhar(err)
		if transitorio(err) {
			return protocolo.RespostaDeEnvio{}, errors.Join(protocolo.ErrIndisponivel, err)
		}
		return protocolo.RespostaDeEnvio{}, recusaDoPosVenda(err)
	}
	id := criada.ID
	if id == "" {
		id = criada.MessageID
	}
	idExterno := ""
	if id != "" {
		idExterno = "pos-venda:" + id
	}
	if err := q.ConcluirEnvio(ctx, banco.ConcluirEnvioParams{AccountID: c.AccountID, Idempotencia: p.Idempotencia, IDExterno: idExterno}); err != nil {
		s.log.WarnContext(ctx, "mensagem enviada mas não marcada como enviada", "pacote", pack, "err", err)
	}
	return protocolo.RespostaDeEnvio{IDExterno: idExterno}, nil
}

// recusaDoPosVenda traduz a recusa do Mercado Livre para quem vai ler.
func recusaDoPosVenda(err error) error {
	var e *ml.Erro
	texto := ""
	if errors.As(err, &e) {
		texto = strings.ToLower(e.Codigo + " " + e.Mensagem)
	}
	switch {
	case strings.Contains(texto, "mediation"):
		return recusa(http.StatusConflict, protocolo.ErroBloqueada, motivoDoBloqueio("blocked_by_mediation"))
	case strings.Contains(texto, "full"):
		return recusa(http.StatusConflict, protocolo.ErroBloqueada, motivoDoBloqueio("blocked_by_fulfillment"))
	case strings.Contains(texto, "blocked"):
		return recusa(http.StatusConflict, protocolo.ErroBloqueada, motivoDoBloqueio(""))
	case strings.Contains(texto, "too long"):
		return recusa(http.StatusBadRequest, protocolo.ErroTextoInvalido,
			"A mensagem passa de 350 caracteres, o limite do Mercado Livre no pós-venda.")
	case strings.Contains(texto, "character"):
		return recusa(http.StatusBadRequest, protocolo.ErroTextoInvalido,
			"A mensagem tem caractere que o Mercado Livre não aceita no pós-venda (emoji, aspas curvas).")
	}
	mensagem := "O Mercado Livre recusou a mensagem."
	if e != nil && e.Mensagem != "" {
		mensagem = "O Mercado Livre recusou a mensagem: " + e.Mensagem
	}
	return recusa(http.StatusUnprocessableEntity, protocolo.ErroNaoPermitido, mensagem)
}

// ---------------------------------------------------------------- conferência

// reconciliarMensagens anota os pacotes com mensagem não lida. A chave da
// hora deixa o mesmo pacote voltar a ser conferido na hora seguinte — o
// pacote tem mensagens novas a cada conversa, e uma chave fixa o calaria para
// sempre.
func (s *Servico) reconciliarMensagens(ctx context.Context, c banco.Conexao, token string) (int, error) {
	var naoLidas struct {
		Results []struct {
			Resource string `json:"resource"`
			Count    int    `json:"count"`
		} `json:"results"`
	}
	if err := s.ml.Obter(ctx, token, "/messages/unread?role=seller&tag=post_sale", &naoLidas); err != nil {
		return 0, err
	}
	hora := s.agora().UTC().Format("2006-01-02T15")
	anotadas := 0
	for _, r := range naoLidas.Results {
		if _, ok := pacoteDoRecurso(r.Resource); !ok {
			continue
		}
		if err := s.q().AnotarNotificacao(ctx, banco.AnotarNotificacaoParams{
			AccountID: c.AccountID, SellerID: c.SellerID, Topico: "messages",
			Recurso: r.Resource, RecebidaMl: "reconciliacao:" + hora, Origem: "reconciliacao",
		}); err != nil {
			return anotadas, err
		}
		anotadas++
	}
	return anotadas, nil
}
