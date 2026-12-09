package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Cadastro de leads e contatos pelo painel.
//
// Lead e contato são a mesma pessoa — uma conversa por telefone, a regra que
// impede card duplicado — e as duas telas são visões dela: Leads mostra o
// funil, Contatos mostra a pessoa. Quem é cadastrado aqui e ainda não escreveu
// tem o ciclo do lead de planilha: uma linha em imported_leads (origin
// 'manual') o deixa fora do inbox e das automações por tempo, e o card do
// Kommo nasce no primeiro contato (primeiro_contato.go), na etapa escolhida.

const (
	entidadeLead    = "lead"
	entidadeContato = "contact"
)

// ---------------------------------------------------------------- listas

type filtroDoCadastro struct {
	busca, digitos, funil, etapa, origem string
	responsavel                          *uuid.UUID
	semResponsavel                       bool
}

// filtroDaBusca separa o texto buscado nas duas formas que a query usa: como
// texto (nome, e-mail) e, quando tem dígitos o bastante, como telefone —
// "98888-7777" acha "5531988887777".
func filtroDaBusca(q string) filtroDoCadastro {
	q = strings.TrimSpace(q)
	var digitos strings.Builder
	for _, r := range q {
		if r >= '0' && r <= '9' {
			digitos.WriteRune(r)
		}
	}
	f := filtroDoCadastro{busca: escaparLike(q)}
	if digitos.Len() >= 4 {
		f.digitos = digitos.String()
	}
	return f
}

// escaparLike neutraliza % e _ do texto buscado: "50%" é o texto, não um curinga.
func escaparLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Servidor) ListLeads(ctx context.Context, req gen.ListLeadsRequestObject) (gen.ListLeadsResponseObject, error) {
	_, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := filtroDaBusca(paraStr(p.Q))
	switch {
	case p.StageID != nil:
		etapa, err := s.q().BuscarEtapaComFunilV1(ctx, dbv1.BuscarEtapaComFunilV1Params{ID: *p.StageID, AccountID: req.AccountID})
		if err != nil {
			return nil, transport.NotFound("Etapa não encontrada.")
		}
		f.funil, f.etapa = etapa.FunilNome, etapa.EtapaNome
	case p.PipelineID != nil:
		funil, err := s.q().BuscarFunilV1(ctx, dbv1.BuscarFunilV1Params{ID: *p.PipelineID, AccountID: req.AccountID})
		if err != nil {
			return nil, transport.NotFound("Funil não encontrado.")
		}
		f.funil = funil.Name
	}
	f.responsavel = p.AssigneeUserID
	f.semResponsavel = p.Unassigned != nil && *p.Unassigned
	if p.Origin != nil {
		f.origem = string(*p.Origin)
	}
	pagina, porPagina := paginacao(p.Page, p.PerPage)
	linhas, total, err := s.listarCadastro(ctx, req.AccountID, f, pagina, porPagina)
	if err != nil {
		return nil, transport.Interno(err)
	}
	m := s.mapaDoCadastro(ctx, req.AccountID)
	itens := make([]gen.Lead, 0, len(linhas))
	for _, l := range linhas {
		itens = append(itens, m.lead(l))
	}
	return gen.ListLeads200JSONResponse(gen.LeadPage{
		Items: itens, Total: total, Page: pagina, PerPage: porPagina,
		HasNext: int64(pagina*porPagina) < total,
	}), nil
}

func (s *Servidor) ListContacts(ctx context.Context, req gen.ListContactsRequestObject) (gen.ListContactsResponseObject, error) {
	_, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	pagina, porPagina := paginacao(req.Params.Page, req.Params.PerPage)
	linhas, total, err := s.listarCadastro(ctx, req.AccountID, filtroDaBusca(paraStr(req.Params.Q)), pagina, porPagina)
	if err != nil {
		return nil, transport.Interno(err)
	}
	m := s.mapaDoCadastro(ctx, req.AccountID)
	itens := make([]gen.Contact, 0, len(linhas))
	for _, l := range linhas {
		itens = append(itens, m.contato(l))
	}
	return gen.ListContacts200JSONResponse(gen.ContactPage{
		Items: itens, Total: total, Page: pagina, PerPage: porPagina,
		HasNext: int64(pagina*porPagina) < total,
	}), nil
}

func (s *Servidor) listarCadastro(ctx context.Context, contaID uuid.UUID, f filtroDoCadastro, pagina, porPagina int) ([]dbv1.ListarLeadsV1Row, int64, error) {
	var linhas []dbv1.ListarLeadsV1Row
	var total int64
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		responsavel := uuid.Nil
		if f.responsavel != nil {
			responsavel = *f.responsavel
		}
		var err error
		linhas, err = q.ListarLeadsV1(ctx, dbv1.ListarLeadsV1Params{
			AccountID: contaID, Busca: f.busca, Digitos: f.digitos, Funil: f.funil, Etapa: f.etapa,
			FiltrarResponsavel: f.responsavel != nil, Responsavel: responsavel,
			SemResponsavel: f.semResponsavel, Origem: f.origem,
			Deslocamento: i32((pagina - 1) * porPagina), Lim: i32(porPagina),
		})
		if err != nil {
			return err
		}
		total, err = q.ContarLeadsV1(ctx, dbv1.ContarLeadsV1Params{
			AccountID: contaID, Busca: f.busca, Digitos: f.digitos, Funil: f.funil, Etapa: f.etapa,
			FiltrarResponsavel: f.responsavel != nil, Responsavel: responsavel,
			SemResponsavel: f.semResponsavel, Origem: f.origem,
		})
		return err
	})
	return linhas, total, err
}

// mapaDoCadastro traduz o que a conversa guarda por nome (funil e etapa) de
// volta para ids — é por id que a tela filtra e edita — e sabe o subdomínio
// para montar o link do card.
type mapaDoCadastro struct {
	funis      map[string]uuid.UUID
	etapas     map[string]uuid.UUID // "funil\x00etapa"
	subdominio string
}

func (s *Servidor) mapaDoCadastro(ctx context.Context, contaID uuid.UUID) mapaDoCadastro {
	m := mapaDoCadastro{funis: map[string]uuid.UUID{}, etapas: map[string]uuid.UUID{}}
	nomeDoFunil := map[uuid.UUID]string{}
	if funis, err := s.q().ListarFunisV1(ctx, contaID); err == nil {
		for _, f := range funis {
			m.funis[f.Name] = f.ID
			nomeDoFunil[f.ID] = f.Name
		}
	}
	if etapas, err := s.q().ListarTodasEtapasV1(ctx, contaID); err == nil {
		for _, e := range etapas {
			m.etapas[nomeDoFunil[e.PipelineID]+"\x00"+e.Name] = e.ID
		}
	}
	m.subdominio = s.subdominioSeguro(ctx, contaID)
	return m
}

func (m mapaDoCadastro) lead(l dbv1.ListarLeadsV1Row) gen.Lead {
	out := gen.Lead{
		ID: l.ID, Name: l.Name, Phone: l.Phone, Origin: gen.LeadOrigin(l.Origin),
		WaitingFirstContact: l.Aguardando, HasMessages: l.TemMensagens,
		Consent: gen.ContactConsent(l.Consentimento), ConsentSource: origemDoConsentimento(l.ConsentimentoOrigem),
		CreatedAt: l.CreatedAt.Time,
	}
	if l.Email != "" {
		out.Email = &l.Email
	}
	if l.Funnel != "" {
		out.PipelineLabel = &l.Funnel
		if id, ok := m.funis[l.Funnel]; ok {
			out.PipelineID = &id
		}
	}
	if l.Stage != "" {
		out.StageLabel = &l.Stage
		if id, ok := m.etapas[l.Funnel+"\x00"+l.Stage]; ok {
			out.StageID = &id
		}
	}
	if l.AssigneeUserID.Valid {
		dono := uuid.UUID(l.AssigneeUserID.Bytes)
		out.AssigneeUserID = &dono
		if l.AssigneeName != "" {
			out.AssigneeName = &l.AssigneeName
		}
	}
	if l.TemMensagens && l.LastMessageAt.Valid {
		quando := l.LastMessageAt.Time
		out.LastMessageAt = &quando
	}
	out.ExternalID, out.KommoURL = m.card(l.ExternalLeadID)
	return out
}

func (m mapaDoCadastro) contato(l dbv1.ListarLeadsV1Row) gen.Contact {
	out := gen.Contact{
		ID: l.ID, Name: l.Name, Phone: l.Phone, Origin: gen.LeadOrigin(l.Origin),
		WaitingFirstContact: l.Aguardando, HasMessages: l.TemMensagens,
		Consent: gen.ContactConsent(l.Consentimento), ConsentSource: origemDoConsentimento(l.ConsentimentoOrigem),
		CreatedAt: l.CreatedAt.Time,
	}
	if l.Email != "" {
		out.Email = &l.Email
	}
	if l.Funnel != "" {
		out.PipelineLabel = &l.Funnel
	}
	if l.Stage != "" {
		out.StageLabel = &l.Stage
	}
	out.ExternalID, out.KommoURL = m.card(l.ExternalLeadID)
	return out
}

func origemDoConsentimento(o string) *gen.ConsentSource {
	if o == "" {
		return nil
	}
	c := gen.ConsentSource(o)
	return &c
}

func (m mapaDoCadastro) card(externo *int64) (id, url *string) {
	if externo == nil {
		return nil, nil
	}
	ext := int64Str(*externo)
	if m.subdominio == "" {
		return &ext, nil
	}
	link := fmt.Sprintf("https://%s.kommo.com/leads/detail/%d", m.subdominio, *externo)
	return &ext, &link
}

// ---------------------------------------------------------------- um só

func (s *Servidor) GetLead(ctx context.Context, req gen.GetLeadRequestObject) (gen.GetLeadResponseObject, error) {
	_, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	d, err := s.leadDetalhado(ctx, req.AccountID, req.LeadID)
	if err != nil {
		return nil, err
	}
	return gen.GetLead200JSONResponse(d), nil
}

func (s *Servidor) GetContact(ctx context.Context, req gen.GetContactRequestObject) (gen.GetContactResponseObject, error) {
	_, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	d, err := s.contatoDetalhado(ctx, req.AccountID, req.ContactID)
	if err != nil {
		return nil, err
	}
	return gen.GetContact200JSONResponse(d), nil
}

func (s *Servidor) linhaDoCadastro(ctx context.Context, contaID, id uuid.UUID) (dbv1.ListarLeadsV1Row, error) {
	var linha dbv1.BuscarLeadV1Row
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		var err error
		linha, err = dbv1.New(tx).BuscarLeadV1(ctx, dbv1.BuscarLeadV1Params{ID: id, AccountID: contaID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbv1.ListarLeadsV1Row{}, transport.NotFound("Lead não encontrado nesta conta.")
	}
	if err != nil {
		return dbv1.ListarLeadsV1Row{}, transport.Interno(err)
	}
	return dbv1.ListarLeadsV1Row(linha), nil
}

func (s *Servidor) leadDetalhado(ctx context.Context, contaID, id uuid.UUID) (gen.LeadDetail, error) {
	linha, err := s.linhaDoCadastro(ctx, contaID, id)
	if err != nil {
		return gen.LeadDetail{}, err
	}
	l := s.mapaDoCadastro(ctx, contaID).lead(linha)
	return gen.LeadDetail{
		ID: l.ID, Name: l.Name, Phone: l.Phone, Email: l.Email, Origin: l.Origin,
		PipelineID: l.PipelineID, PipelineLabel: l.PipelineLabel, StageID: l.StageID, StageLabel: l.StageLabel,
		AssigneeUserID: l.AssigneeUserID, AssigneeName: l.AssigneeName,
		WaitingFirstContact: l.WaitingFirstContact, HasMessages: l.HasMessages,
		Consent: l.Consent, ConsentSource: l.ConsentSource,
		ExternalID: l.ExternalID, KommoURL: l.KommoURL, CreatedAt: l.CreatedAt, LastMessageAt: l.LastMessageAt,
		Fields: s.fichaDaEntidade(ctx, contaID, id, entidadeLead),
	}, nil
}

func (s *Servidor) contatoDetalhado(ctx context.Context, contaID, id uuid.UUID) (gen.ContactDetail, error) {
	linha, err := s.linhaDoCadastro(ctx, contaID, id)
	if err != nil {
		return gen.ContactDetail{}, err
	}
	c := s.mapaDoCadastro(ctx, contaID).contato(linha)
	return gen.ContactDetail{
		ID: c.ID, Name: c.Name, Phone: c.Phone, Email: c.Email, Origin: c.Origin,
		PipelineLabel: c.PipelineLabel, StageLabel: c.StageLabel,
		WaitingFirstContact: c.WaitingFirstContact, HasMessages: c.HasMessages,
		Consent: c.Consent, ConsentSource: c.ConsentSource,
		ExternalID: c.ExternalID, KommoURL: c.KommoURL, CreatedAt: c.CreatedAt,
		Fields: s.fichaDaEntidade(ctx, contaID, id, entidadeContato),
	}, nil
}

// ---------------------------------------------------------------- cadastrar

type novoCadastro struct {
	nome, telefone, email string
	etapa, responsavel    *uuid.UUID
	campos                []gen.FieldValueInput
	entidade              string
	autorizou             bool
}

func (s *Servidor) CreateLead(ctx context.Context, req gen.CreateLeadRequestObject) (gen.CreateLeadResponseObject, error) {
	_, err := s.autorizarEscritaNaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe ao menos o telefone do lead.")
	}
	b := req.Body
	id, err := s.cadastrar(ctx, req.AccountID, novoCadastro{
		nome: deref(b.Name), telefone: b.Phone, email: deref(b.Email),
		etapa: b.StageID, responsavel: b.AssigneeUserID, campos: b.Fields, entidade: entidadeLead,
		autorizou: b.ContactOptIn != nil && *b.ContactOptIn,
	})
	if err != nil {
		return nil, err
	}
	d, err := s.leadDetalhado(ctx, req.AccountID, id)
	if err != nil {
		return nil, err
	}
	return gen.CreateLead201JSONResponse(d), nil
}

func (s *Servidor) CreateContact(ctx context.Context, req gen.CreateContactRequestObject) (gen.CreateContactResponseObject, error) {
	_, err := s.autorizarEscritaNaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe ao menos o telefone do contato.")
	}
	b := req.Body
	id, err := s.cadastrar(ctx, req.AccountID, novoCadastro{
		nome: deref(b.Name), telefone: b.Phone, email: deref(b.Email),
		campos: b.Fields, entidade: entidadeContato,
		autorizou: b.ContactOptIn != nil && *b.ContactOptIn,
	})
	if err != nil {
		return nil, err
	}
	d, err := s.contatoDetalhado(ctx, req.AccountID, id)
	if err != nil {
		return nil, err
	}
	return gen.CreateContact201JSONResponse(d), nil
}

// cadastrar valida TUDO antes de gravar — nada de lead criado pela metade com
// um campo recusado — e grava numa transação só, sob a mesma trava por
// telefone da ingestão e da importação: um cadastro e uma mensagem do mesmo
// número ao mesmo tempo não viram duas conversas.
func (s *Servidor) cadastrar(ctx context.Context, contaID uuid.UUID, n novoCadastro) (uuid.UUID, error) {
	q := s.q()
	fone, err := s.telefoneDoCadastro(ctx, contaID, n.telefone)
	if err != nil {
		return uuid.Nil, err
	}
	email, err := emailDoCadastro(n.email)
	if err != nil {
		return uuid.Nil, err
	}
	nome := strings.TrimSpace(n.nome)
	if nome == "" {
		nome = fone // até escrever; aí vem o nome do WhatsApp
	}
	var funil, etapa string
	if n.etapa != nil {
		e, err := q.BuscarEtapaComFunilV1(ctx, dbv1.BuscarEtapaComFunilV1Params{ID: *n.etapa, AccountID: contaID})
		if err != nil {
			return uuid.Nil, transport.NotFound("Etapa não encontrada. Escolha uma etapa dos funis desta conta.")
		}
		funil, etapa = e.FunilNome, e.EtapaNome
	} else if primeira, err := q.PrimeiraEtapaDaContaV1(ctx, contaID); err == nil {
		funil, etapa = primeira.Funil, primeira.Etapa
	}
	if n.responsavel != nil {
		if err := s.validarResponsavel(ctx, contaID, *n.responsavel); err != nil {
			return uuid.Nil, err
		}
	}
	valores, _, err := s.valoresDoCadastro(ctx, contaID, n.entidade, n.campos)
	if err != nil {
		return uuid.Nil, err
	}
	statusDoCard := "no_kommo"
	if _, errK := s.clienteKommo(ctx, contaID); errK == nil {
		statusDoCard = "pending"
	}

	var id uuid.UUID
	err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		qt := dbv1.New(tx)
		if err := qt.TravarChaveConversaV1(ctx, contaID.String()+":"+account.ChaveTelefone(fone)); err != nil {
			return err
		}
		if existente, err := buscarConversaPorTelefone(ctx, qt, contaID, fone); err == nil {
			return leadJaExiste(existente)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		conv, err := qt.CriarConversaImportadaV1(ctx, dbv1.CriarConversaImportadaV1Params{
			AccountID: contaID, Name: nome, Phone: fone, Funnel: funil, Stage: etapa,
			AssigneeUserID: pgUUIDPtr(n.responsavel),
		})
		if err != nil {
			return err
		}
		id = conv.ID
		if email != "" {
			if err := qt.AtualizarCadastroConversaV1(ctx, dbv1.AtualizarCadastroConversaV1Params{
				ID: id, AccountID: contaID, Email: &email,
			}); err != nil {
				return err
			}
		}
		if err := qt.InserirLeadImportadoV1(ctx, dbv1.InserirLeadImportadoV1Params{
			ConversationID: id, AccountID: contaID, CardStatus: statusDoCard, Origin: "manual",
		}); err != nil {
			return err
		}
		if n.autorizou {
			if err := qt.AutorizarContatoV1(ctx, dbv1.AutorizarContatoV1Params{
				Autorizar: true, Agora: time.Now(), Origem: "cadastro", ID: id, AccountID: contaID,
			}); err != nil {
				return err
			}
		}
		for campo, valor := range valores {
			if valor == "" {
				continue
			}
			if err := qt.SalvarValorCampoV1(ctx, dbv1.SalvarValorCampoV1Params{
				AccountID: contaID, ConversationID: id, FieldID: campo, Value: valor, FilledBy: "human",
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, erroDoCadastro(err)
	}
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, id)
	return id, nil
}

// ---------------------------------------------------------------- editar

type edicaoDoCadastro struct {
	nome, telefone, email *string
	etapa, responsavel    *uuid.UUID
	semResponsavel        bool
	campos                []gen.FieldValueInput
	entidade              string
	autorizou             *bool
	// usuario é quem edita: vai para o histórico quando a edição muda a etapa.
	usuario uuid.UUID
}

func (s *Servidor) UpdateLead(ctx context.Context, req gen.UpdateLeadRequestObject) (gen.UpdateLeadResponseObject, error) {
	claims, err := s.autorizarEscritaNaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que mudar no lead.")
	}
	b := req.Body
	if err := s.editar(ctx, req.AccountID, req.LeadID, edicaoDoCadastro{
		nome: b.Name, telefone: b.Phone, email: b.Email, etapa: b.StageID,
		responsavel: b.AssigneeUserID, semResponsavel: b.Unassign != nil && *b.Unassign,
		campos: b.Fields, entidade: entidadeLead, autorizou: b.ContactOptIn, usuario: claims.UserID,
	}); err != nil {
		return nil, err
	}
	d, err := s.leadDetalhado(ctx, req.AccountID, req.LeadID)
	if err != nil {
		return nil, err
	}
	return gen.UpdateLead200JSONResponse(d), nil
}

func (s *Servidor) UpdateContact(ctx context.Context, req gen.UpdateContactRequestObject) (gen.UpdateContactResponseObject, error) {
	_, err := s.autorizarEscritaNaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que mudar no contato.")
	}
	b := req.Body
	if err := s.editar(ctx, req.AccountID, req.ContactID, edicaoDoCadastro{
		nome: b.Name, telefone: b.Phone, email: b.Email, campos: b.Fields, entidade: entidadeContato,
		autorizou: b.ContactOptIn,
	}); err != nil {
		return nil, err
	}
	d, err := s.contatoDetalhado(ctx, req.AccountID, req.ContactID)
	if err != nil {
		return nil, err
	}
	return gen.UpdateContact200JSONResponse(d), nil
}

// editar valida tudo primeiro e só então aplica. O que depende do Kommo (etapa
// e campos com card) passa pelos mesmos caminhos da ficha e do quadro, que já
// sabem mover o card e preencher o campo lá.
func (s *Servidor) editar(ctx context.Context, contaID, id uuid.UUID, e edicaoDoCadastro) error {
	q := s.q()
	conv, err := q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: id, AccountID: contaID})
	if errors.Is(err, pgx.ErrNoRows) {
		return transport.NotFound("Lead não encontrado nesta conta.")
	}
	if err != nil {
		return transport.Interno(err)
	}

	var nome, email, fone *string
	if e.nome != nil {
		n := strings.TrimSpace(*e.nome)
		if n == "" {
			return campoRecusado("name", "O nome não pode ficar vazio. Para tirar o nome, use o telefone.")
		}
		nome = &n
	}
	if e.email != nil {
		em, err := emailDoCadastro(*e.email)
		if err != nil {
			return err
		}
		email = &em
	}
	if e.telefone != nil {
		novo, err := s.telefoneDoCadastro(ctx, contaID, *e.telefone)
		if err != nil {
			return err
		}
		if account.ChaveTelefone(novo) != account.ChaveTelefone(conv.Phone) {
			temMensagens, err := q.ConversaTemMensagensV1(ctx, dbv1.ConversaTemMensagensV1Params{ConversationID: id, AccountID: contaID})
			if err != nil {
				return transport.Interno(err)
			}
			if temMensagens {
				return transport.Conflict("telefone_em_uso",
					"O telefone de uma conversa em andamento não muda: é por ele que o WhatsApp responde. Cadastre o número novo como outro contato.")
			}
			fone = &novo
		}
	}
	if e.etapa != nil {
		if _, err := q.BuscarEtapaComFunilV1(ctx, dbv1.BuscarEtapaComFunilV1Params{ID: *e.etapa, AccountID: contaID}); err != nil {
			return transport.NotFound("Etapa não encontrada. Escolha uma etapa dos funis desta conta.")
		}
	}
	if e.responsavel != nil {
		if err := s.validarResponsavel(ctx, contaID, *e.responsavel); err != nil {
			return err
		}
	}
	valores, defs, err := s.valoresDoCadastro(ctx, contaID, e.entidade, e.campos)
	if err != nil {
		return err
	}

	if nome != nil || email != nil || fone != nil {
		err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
			qt := dbv1.New(tx)
			if fone != nil {
				// Mesma trava da ingestão: o número novo não pode virar lead
				// por outro caminho enquanto este o assume.
				if err := qt.TravarChaveConversaV1(ctx, contaID.String()+":"+account.ChaveTelefone(*fone)); err != nil {
					return err
				}
				if outro, err := buscarConversaPorTelefone(ctx, qt, contaID, *fone); err == nil && outro.ID != id {
					return leadJaExiste(outro)
				} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			}
			return qt.AtualizarCadastroConversaV1(ctx, dbv1.AtualizarCadastroConversaV1Params{
				ID: id, AccountID: contaID, Name: nome, Email: email, Phone: fone,
			})
		})
		if err != nil {
			return erroDoCadastro(err)
		}
	}
	if e.etapa != nil {
		if err := s.moverEtapaPelaEquipe(ctx, contaID, conv, *e.etapa, e.usuario); err != nil {
			return err
		}
	}
	if e.autorizou != nil {
		if err := q.AutorizarContatoV1(ctx, dbv1.AutorizarContatoV1Params{
			Autorizar: *e.autorizou, Agora: time.Now(), Origem: "cadastro", ID: id, AccountID: contaID,
		}); err != nil {
			return transport.Interno(err)
		}
	}
	if e.responsavel != nil || e.semResponsavel {
		alvo := pgtype.UUID{}
		if e.responsavel != nil {
			alvo = pgUUID(*e.responsavel)
		}
		if _, err := q.DefinirResponsavelV1(ctx, dbv1.DefinirResponsavelV1Params{ID: id, AccountID: contaID, AssigneeUserID: alvo}); err != nil {
			return transport.Interno(err)
		}
	}
	if len(valores) > 0 {
		// A conversa relida: o nome, a etapa e o card podem ter mudado acima.
		atual, err := q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: id, AccountID: contaID})
		if err != nil {
			return transport.Interno(err)
		}
		for campoID, valor := range valores {
			if msg, ok := s.gravarCampoNaFicha(ctx, contaID, atual, defs[campoID], valor, "human"); !ok {
				return &transport.ErroAPI{Status: http.StatusUnprocessableEntity, Code: "campo_invalido", Msg: primeiraMaiuscula(msg) + "."}
			}
		}
	}
	s.publicarEvento(ctx, contaID, eventoConversaAlterada, id)
	return nil
}

// ---------------------------------------------------------------- validação

// telefoneDoCadastro normaliza como a planilha normaliza (com o nono dígito,
// com o 55) e recusa o que nunca é lead: número da equipe e os WhatsApps da
// própria conta.
func (s *Servidor) telefoneDoCadastro(ctx context.Context, contaID uuid.UUID, bruto string) (string, error) {
	tel, errTel := account.NormalizarTelefoneBR(bruto, "")
	if errTel != nil {
		return "", campoRecusado("phone", errTel.Msg)
	}
	if tel.VariosNumeros {
		return "", campoRecusado("phone", "Informe um número só. Para outro número, faça outro cadastro.")
	}
	if numerosDaCasa(ctx, s.q(), contaID)[account.ChaveTelefone(tel.Digitos)] {
		return "", &transport.ErroAPI{
			Status: http.StatusUnprocessableEntity, Code: "numero_da_equipe",
			Msg:     "Este número é da equipe ou um WhatsApp da própria conta: ele não vira lead.",
			Details: map[string]string{"phone": "número da casa"},
		}
	}
	return tel.Digitos, nil
}

func emailDoCadastro(bruto string) (string, error) {
	e := strings.TrimSpace(bruto)
	if e == "" {
		return "", nil
	}
	addr, err := mail.ParseAddress(e)
	if err != nil || addr.Address != e || strings.IndexFunc(e, unicode.IsSpace) >= 0 || !strings.Contains(e[strings.LastIndex(e, "@")+1:], ".") {
		return "", campoRecusado("email", "Esse e-mail não parece válido. Confira: nome@empresa.com.br.")
	}
	return strings.ToLower(e), nil
}

// valoresDoCadastro confere cada campo contra o catálogo da entidade e o
// normaliza como a planilha normaliza (data dd/mm/aaaa, número com ponto,
// opção pelo nome exato). Valor vazio quer dizer "limpar". Um erro por campo,
// todos de uma vez: a tela marca cada um no lugar.
func (s *Servidor) valoresDoCadastro(ctx context.Context, contaID uuid.UUID, entidade string, campos []gen.FieldValueInput) (map[uuid.UUID]string, map[uuid.UUID]dbv1.CustomField, error) {
	if len(campos) == 0 {
		return nil, nil, nil
	}
	lista, err := s.q().ListarCamposV1(ctx, dbv1.ListarCamposV1Params{AccountID: contaID, Entity: entidade})
	if err != nil {
		return nil, nil, transport.Interno(err)
	}
	defs := make(map[uuid.UUID]dbv1.CustomField, len(lista))
	for _, c := range lista {
		defs[c.ID] = c
	}
	local := s.fusoDoPainel(ctx, contaID)
	valores := make(map[uuid.UUID]string, len(campos))
	problemas := map[string]string{}
	var primeiro string
	for _, c := range campos {
		def, ok := defs[c.FieldID]
		if !ok {
			return nil, nil, transport.NotFound("Esse campo não existe nesta conta. Recarregue a página: a lista de campos mudou.")
		}
		v := strings.TrimSpace(c.Value)
		if v == "" {
			valores[def.ID] = ""
			continue
		}
		norm, ok := valorImportado(def, v, local)
		if !ok {
			msg := mensagemDeValorInvalido(def, v)
			problemas[def.ID.String()] = msg
			if primeiro == "" {
				primeiro = msg
			}
			continue
		}
		valores[def.ID] = norm
	}
	if len(problemas) > 0 {
		return nil, nil, &transport.ErroAPI{Status: http.StatusUnprocessableEntity, Code: "campo_invalido", Msg: primeiro, Details: problemas}
	}
	return valores, defs, nil
}

func campoRecusado(campo, msg string) error {
	return &transport.ErroAPI{
		Status: http.StatusUnprocessableEntity, Code: "cadastro_invalido", Msg: msg,
		Details: map[string]string{campo: msg},
	}
}

func leadJaExiste(existente dbv1.Conversation) error {
	return &transport.ErroAPI{
		Status: http.StatusConflict, Code: "lead_ja_existe",
		Msg:     "Este número já é um lead: " + existente.Name + ". Abra o cadastro dele para editar.",
		Details: map[string]string{"id": existente.ID.String(), "name": existente.Name},
	}
}

// erroDoCadastro deixa passar o erro já traduzido (409, 422) que saiu de
// dentro da transação; o resto é falha interna.
func erroDoCadastro(err error) error {
	var e *transport.ErroAPI
	if errors.As(err, &e) {
		return e
	}
	return transport.Interno(err)
}
