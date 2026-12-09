package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/domain/conversa"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// ListConversations pagina e filtra o inbox no servidor.
//
// É a lacuna 17: a v1 devolve tudo e filtra no cliente. Aqui os parâmetros
// viram cláusula SQL, o que é a diferença entre abrir com 30 linhas ou com
// 1.700.
func (s *Servidor) ListConversations(ctx context.Context, req gen.ListConversationsRequestObject) (gen.ListConversationsResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	p := req.Params
	f := conversa.Filtro{
		Busca:            valorOuVazio(p.Q),
		SoNaoLidas:       p.UnreadOnly != nil && *p.UnreadOnly,
		SoSemResponsavel: p.Unassigned != nil && *p.Unassigned,

		ImportadosAguardando: p.ImportedWaiting,
	}
	if p.Channel != nil {
		f.Canal = string(*p.Channel)
	}
	if p.AssigneeUserID != nil {
		id := *p.AssigneeUserID
		f.Responsavel = &id
	}
	if p.Page != nil {
		f.Pagina = *p.Page
	}
	if p.PerPage != nil {
		f.PorPagina = *p.PerPage
	}
	for _, st := range p.Status {
		// O filtro chega no vocabulário do contrato (inglês); o domínio e o banco
		// falam o do v1. "ai" vira "ia" aqui.
		f.Status = append(f.Status, conversa.Status(StatusConversaParaBanco(string(st))))
	}
	if len(p.StageID) > 0 {
		// O kanban filtra coluna a coluna por id local; o banco guarda a etapa
		// por NOME (texto do v1) — a tradução mora aqui. Id inexistente não pode
		// degradar para "sem filtro" (a coluna mostraria a conta inteira): vira
		// um rótulo que nunca casa.
		if e, err := s.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: p.StageID[0], AccountID: req.AccountID}); err == nil {
			f.Etapa = e.Name
		} else {
			f.Etapa = "\x00etapa-inexistente"
		}
	}
	// "de 01/06 até 01/06" é o dia inteiro no relógio de quem olha o painel —
	// ver diaNoFuso, e o porquê de não ser UTC.
	if p.From != nil || p.To != nil {
		loc := s.fusoDoPainel(ctx, req.AccountID)
		if p.From != nil {
			comeco, _ := diaNoFuso(p.From.Time, loc)
			f.Desde = &comeco
		}
		if p.To != nil {
			_, fim := diaNoFuso(p.To.Time, loc)
			f.Ate = &fim
		}
	}

	pag, err := s.conversas.Listar(ctx, claims.UserID, req.AccountID, f)
	if err != nil {
		return nil, erroDeConversa(err)
	}

	itens := make([]gen.Conversation, 0, len(pag.Itens))
	for _, c := range pag.Itens {
		itens = append(itens, paraConversaDoContrato(c))
	}

	naoLidas := pag.NaoLidas
	return gen.ListConversations200JSONResponse(gen.ConversationPage{
		Items:       itens,
		Total:       pag.Total,
		Page:        pag.Pagina,
		PerPage:     pag.PorPagina,
		HasNext:     pag.TemMais,
		UnreadTotal: &naoLidas,
	}), nil
}

// GetConversation devolve o detalhe da conversa, com a ficha do lead.
func (s *Servidor) GetConversation(ctx context.Context, req gen.GetConversationRequestObject) (gen.GetConversationResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	c, err := s.conversas.Buscar(ctx, claims.UserID, req.AccountID, req.ConversationID)
	if err != nil {
		return nil, erroDeConversa(err)
	}

	base := paraConversaDoContrato(c)
	det := gen.ConversationDetail{
		ID: base.ID, Name: base.Name, Phone: base.Phone,
		Status: base.Status, Paused: base.Paused, Unread: base.Unread,
		StageLabel: base.StageLabel, PipelineLabel: base.PipelineLabel,
		LastMessageAt: base.LastMessageAt, LastMessagePreview: base.LastMessagePreview,
		LastMessageAuthor: base.LastMessageAuthor, KommoURL: base.KommoURL,
		ExternalLeadID: base.ExternalLeadID, CreatedAt: base.CreatedAt,
		Channel: base.Channel, InstagramUsername: base.InstagramUsername, InstagramPhotoURL: base.InstagramPhotoURL,
		Ad: base.Ad, ReplyWindow: base.ReplyWindow, Origin: base.Origin,
	}
	// A ficha de verdade (lacuna 10): todos os campos da entidade lead, com o
	// valor local e quem preencheu — é o que a coluna direita edita.
	if campos := s.fichaDaConversa(ctx, req.AccountID, req.ConversationID); len(campos) > 0 {
		det.LeadCard = &gen.LeadCard{Fields: campos, ExternalLeadID: base.ExternalLeadID, KommoURL: base.KommoURL}
	}
	return gen.GetConversation200JSONResponse(det), nil
}

// ListMessages devolve a página de mensagens de uma conversa.
func (s *Servidor) ListMessages(ctx context.Context, req gen.ListMessagesRequestObject) (gen.ListMessagesResponseObject, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}

	porPagina := 30
	if req.Params.PerPage != nil {
		porPagina = *req.Params.PerPage
	}
	// A thread pagina por cursor (`before`), não por página: numa conversa que
	// recebe mensagem nova enquanto o usuário rola, o offset se desloca e
	// repete linhas. O cursor é estável.
	var antes *time.Time
	if req.Params.Before != nil {
		antes = req.Params.Before
	}

	lote, err := s.conversas.Mensagens(ctx, claims.UserID, req.AccountID, req.ConversationID, antes, porPagina)
	if err != nil {
		return nil, erroDeConversa(err)
	}

	itens := make([]gen.Message, 0, len(lote.Itens))
	for _, m := range lote.Itens {
		itens = append(itens, s.comMidiaAssinada(ctx, req.AccountID, paraMensagemDoContrato(m), m.ChaveMidia))
	}

	page := gen.MessagePage{
		Items:   itens,
		PerPage: porPagina,
		HasNext: lote.TemMais,
	}
	if lote.ProximoCursor != nil {
		page.NextBefore = lote.ProximoCursor
	}
	return gen.ListMessages200JSONResponse(page), nil
}

// ---------------------------------------------------------------- auxiliares

func erroDeConversa(err error) error {
	switch {
	case errors.Is(err, conversa.ErrNaoEncontrada):
		return transport.NotFound("Conversa não encontrada.")
	case errors.Is(err, conta.ErrSemAcesso), errors.Is(err, conta.ErrNaoEncontrada):
		// Acesso negado responde como conta inexistente, para não confirmar que
		// ela existe a quem não deveria vê-la.
		return transport.NotFound("Conta não encontrada.")
	default:
		return transport.Interno(err)
	}
}

func paraConversaDoContrato(c conversa.Conversa) gen.Conversation {
	out := gen.Conversation{
		ID:     c.ID,
		Name:   c.Nome,
		Phone:  c.Telefone,
		Status: StatusConversaDoContrato(string(c.Status)),
		Paused: c.Pausada,
		Unread: c.NaoLidas,
	}
	if c.Etapa != "" {
		e := c.Etapa
		out.StageLabel = &e
	}
	if c.Funil != "" {
		f := c.Funil
		out.PipelineLabel = &f
	}
	if !c.UltimaEm.IsZero() {
		t := c.UltimaEm
		out.LastMessageAt = &t
	}
	if c.Previa != "" {
		p := recortar(c.Previa, 120)
		out.LastMessagePreview = &p
	}
	if c.UltimoAutor != "" {
		a := gen.MessageAuthor(c.UltimoAutor)
		out.LastMessageAuthor = &a
	}
	if c.URLKommo != "" {
		u := c.URLKommo
		out.KommoURL = &u
	}
	if c.LeadID != 0 {
		id := strconv.FormatInt(c.LeadID, 10)
		out.ExternalLeadID = &id
	}
	if c.ResponsavelID != uuid.Nil {
		dono := c.ResponsavelID
		out.AssigneeUserID = &dono
	}
	if c.ResponsavelNome != "" {
		nome := c.ResponsavelNome
		out.AssigneeName = &nome
	}
	if c.AguardandoPrimeiroContato {
		aguardando := true
		out.WaitingFirstContact = &aguardando
	}
	if c.Origem != "" {
		origem := gen.LeadOrigin(c.Origem)
		out.Origin = &origem
	}
	comCanal(&out, c.Canal, c.InstagramUsuario, c.InstagramFoto, c.AnuncioID, c.AnuncioTitulo, c.IntegracaoUsuario)
	if a, h := janela.Fechamentos(janela.Canal(c.Canal), c.UltimaFalaDoLead); !a.IsZero() {
		out.ReplyWindow = &gen.ReplyWindow{AutomatedUntil: &a, HumanUntil: &h}
	}
	out.CreatedAt = c.CriadaEm
	return out
}

// comCanal põe na conversa do contrato o canal e o que identifica o lead fora
// do WhatsApp: o @ do Instagram, o apelido na plataforma da integração. O
// WhatsApp vai explícito também: "ausente" é só para o cliente antigo.
func comCanal(out *gen.Conversation, canal, usuario, foto, anuncioID, anuncioTitulo, usuarioNaIntegracao string) {
	ch := gen.ConversationChannelWhatsapp
	switch canal {
	case string(gen.ConversationChannelInstagram), string(gen.ConversationChannelMercadolivre):
		ch = gen.ConversationChannel(canal)
	}
	out.Channel = &ch
	if usuarioNaIntegracao != "" {
		out.IntegrationUsername = &usuarioNaIntegracao
	}
	if usuario != "" {
		out.InstagramUsername = &usuario
	}
	if foto != "" {
		out.InstagramPhotoURL = &foto
	}
	if anuncioID != "" {
		ad := gen.ConversationAd{ID: anuncioID}
		if anuncioTitulo != "" {
			ad.Title = &anuncioTitulo
		}
		out.Ad = &ad
	}
}

func paraMensagemDoContrato(m conversa.Mensagem) gen.Message {
	out := gen.Message{
		ID:             m.ID,
		ConversationID: m.ConversaID,
		Author:         gen.MessageAuthor(m.Autor),
		Type:           gen.MessageType(m.Tipo),
		CreatedAt:      m.CriadaEm,
	}
	if m.Corpo != "" {
		b := m.Corpo
		out.Body = &b
	}
	if m.Transcricao != "" {
		t := m.Transcricao
		out.Transcription = &t
	}
	if m.URLMidia != "" {
		u := m.URLMidia
		out.MediaURL = &u
	}
	if m.IDExterno != "" {
		e := m.IDExterno
		out.ExternalID = &e
	}
	if m.MimeMidia != "" {
		mime := m.MimeMidia
		out.MediaMime = &mime
	}
	if m.NomeMidia != "" {
		nome := m.NomeMidia
		out.MediaName = &nome
	}
	if m.Segundos > 0 {
		seg := m.Segundos
		out.MediaDurationSeconds = &seg
	}
	out.Thread, out.Context = fioEContextoDoContrato(m.Fio, m.Contexto)
	return out
}

// fioEContextoDoContrato traduz o fio ("pergunta:13457") e o que a mensagem
// cita (o anúncio) para o contrato. Nulos fora das integrações.
func fioEContextoDoContrato(fio string, contexto []byte) (*gen.MessageThread, *gen.MessageContext) {
	var th *gen.MessageThread
	if tipo, id, ok := strings.Cut(fio, ":"); ok && tipo != "" && id != "" {
		th = &gen.MessageThread{Type: tipo, ID: id}
	}
	if len(contexto) == 0 || string(contexto) == "{}" {
		return th, nil
	}
	var c protocolo.Contexto
	if json.Unmarshal(contexto, &c) != nil {
		return th, nil
	}
	return th, contextoDoContrato(c)
}

func contextoDoContrato(c protocolo.Contexto) *gen.MessageContext {
	if c == (protocolo.Contexto{}) {
		return nil
	}
	out := &gen.MessageContext{}
	if c.PedidoID != "" {
		out.OrderID = &c.PedidoID
	}
	if c.ItemID != "" {
		out.ItemID = &c.ItemID
	}
	if c.Titulo != "" {
		out.Title = &c.Titulo
	}
	if c.Preco != nil {
		out.Price = c.Preco
	}
	if c.Moeda != "" {
		out.Currency = &c.Moeda
	}
	if c.Estoque != nil {
		out.Stock = c.Estoque
	}
	if c.Link != "" {
		out.Link = &c.Link
	}
	if c.Miniatura != "" {
		out.Thumbnail = &c.Miniatura
	}
	return out
}

// validadeDaMidiaNaThread: tempo de sobra para tocar um áudio recém-aberto, e
// curto o bastante para um link copiado do inspetor não virar acesso
// permanente ao arquivo.
const validadeDaMidiaNaThread = 30 * time.Minute

// comMidiaAssinada troca a chave do bucket por um endereço temporário.
//
// A assinatura acontece na LEITURA e não na gravação porque ela expira: guardar
// a URL no banco deixaria toda thread antiga com um link morto. Falhar em
// assinar não derruba a thread — a mensagem aparece com a transcrição, sem o
// player, que é muito melhor do que uma lista de mensagens que não carrega.
func (s *Servidor) comMidiaAssinada(ctx context.Context, contaID uuid.UUID, m gen.Message, chave string) gen.Message {
	if chave == "" || s.midia == nil {
		return m
	}
	url, err := s.midia.URLTemporaria(ctx, contaID, chave, validadeDaMidiaNaThread)
	if err != nil {
		s.log.WarnContext(ctx, "não assinei a URL da mídia; a mensagem vai sem o player",
			"conta", contaID, "mensagem", m.ID, "err", err)
		return m
	}
	m.MediaURL = &url
	return m
}

func recortar(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
