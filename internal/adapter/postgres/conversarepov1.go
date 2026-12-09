package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversa"
)

// ConversaRepoV1 lê o inbox do schema de produção.
//
// O subdomínio da conta é cacheado por instância: é imutável e serve só para
// montar a URL do card no Kommo, então buscá-lo a cada conversa seria uma
// consulta a mais por linha da lista.
type ConversaRepoV1 struct {
	pool        *pgxpool.Pool
	q           *dbv1.Queries
	subdominios map[uuid.UUID]string
}

func NovoConversaRepoV1(pool *pgxpool.Pool) *ConversaRepoV1 {
	return &ConversaRepoV1{
		pool:        pool,
		q:           dbv1.New(pool),
		subdominios: map[uuid.UUID]string{},
	}
}

var _ conversa.Repositorio = (*ConversaRepoV1)(nil)

func stamp(t pgtype.Timestamptz) (pgtype.Timestamptz, bool) {
	return t, t.Valid
}

func (r *ConversaRepoV1) subdominio(ctx context.Context, contaID uuid.UUID) string {
	if s, ok := r.subdominios[contaID]; ok {
		return s
	}
	s, err := r.q.BuscarSubdominioDaContaV1(ctx, contaID)
	if err != nil {
		return "" // sem subdomínio, o link para o Kommo simplesmente não aparece
	}
	r.subdominios[contaID] = s
	return s
}

func statusStrings(ss []conversa.Status) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = string(s)
	}
	return out
}

func (r *ConversaRepoV1) paraConversa(l dbv1.ListarConversasV1Row, sub string) conversa.Conversa {
	c := conversa.Conversa{
		ID:          l.ID,
		ContaID:     l.AccountID,
		Nome:        l.Name,
		Telefone:    l.Phone,
		Funil:       l.Funnel,
		Etapa:       l.Stage,
		Status:      conversa.StatusDaConversa(l.Status, l.Paused, l.Human),
		Pausada:     l.Paused,
		Humano:      l.Human,
		NaoLidas:    int(l.Unread),
		Previa:      l.UltimaMensagem,
		UltimoAutor: conversa.Autor(l.UltimoAutor),

		ResponsavelNome: l.ResponsavelNome,

		AguardandoPrimeiroContato: l.AguardandoPrimeiroContato,
		Origem:                    l.Origem,

		Canal:             l.Canal,
		InstagramUsuario:  l.InstagramUsuario,
		InstagramFoto:     l.InstagramFoto,
		AnuncioID:         l.AnuncioID,
		AnuncioTitulo:     l.AnuncioTitulo,
		IntegracaoUsuario: l.IntegracaoUsuario,
	}
	if t, ok := stamp(l.UltimaFalaDoLead); ok {
		c.UltimaFalaDoLead = t.Time
	}
	if l.AssigneeUserID.Valid {
		c.ResponsavelID = uuid.UUID(l.AssigneeUserID.Bytes)
	}
	if l.ExternalLeadID != nil {
		c.LeadID = *l.ExternalLeadID
		c.URLKommo = conversa.URLDoCard(sub, *l.ExternalLeadID)
	}
	if t, ok := stamp(l.LastMessageAt); ok {
		c.UltimaEm = t.Time
	}
	if t, ok := stamp(l.CreatedAt); ok {
		c.CriadaEm = t.Time
	}
	return c
}

func (r *ConversaRepoV1) Listar(ctx context.Context, contaID uuid.UUID, f conversa.Filtro) ([]conversa.Conversa, int64, int64, error) {
	p := dbv1.ListarConversasV1Params{
		AccountID:    contaID,
		Busca:        f.Busca,
		Canal:        f.Canal,
		Status:       statusStrings(f.Status),
		StageLabel:   f.Etapa,
		SoNaoLidas:   f.SoNaoLidas,
		Deslocamento: f.Deslocamento(),
		Lim:          f.Limite(),
	}
	if f.Desde != nil {
		p.FiltrarDesde = true
		p.Desde = pgtype.Timestamptz{Time: *f.Desde, Valid: true}
	}
	if f.Ate != nil {
		p.FiltrarAte = true
		p.Ate = pgtype.Timestamptz{Time: *f.Ate, Valid: true}
	}
	// "Sem responsável" vence: pedir os dois é contradição, e devolver a
	// interseção (vazia) esconderia o filtro que a pessoa quis.
	if f.SoSemResponsavel {
		p.SoSemResponsavel = true
	} else if f.Responsavel != nil {
		p.FiltrarResponsavel = true
		p.Responsavel = pgtype.UUID{Bytes: *f.Responsavel, Valid: true}
	}

	if f.ImportadosAguardando != nil {
		p.FiltrarImportados = true
		p.SoImportados = *f.ImportadosAguardando
	}

	linhas, err := r.q.ListarConversasV1(ctx, p)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("listando conversas: %w", err)
	}

	contagem, err := r.q.ContarConversasV1(ctx, dbv1.ContarConversasV1Params{
		AccountID:    contaID,
		Busca:        f.Busca,
		Canal:        f.Canal,
		Status:       p.Status,
		StageLabel:   f.Etapa,
		SoNaoLidas:   f.SoNaoLidas,
		FiltrarDesde: p.FiltrarDesde,
		Desde:        p.Desde,
		FiltrarAte:   p.FiltrarAte,
		Ate:          p.Ate,
		// A contagem repete o MESMO filtro da lista: divergir aqui faria a
		// paginação prometer páginas que a lista não entrega.
		FiltrarResponsavel: p.FiltrarResponsavel,
		Responsavel:        p.Responsavel,
		SoSemResponsavel:   p.SoSemResponsavel,
		FiltrarImportados:  p.FiltrarImportados,
		SoImportados:       p.SoImportados,
	})
	if err != nil {
		return nil, 0, 0, fmt.Errorf("contando conversas: %w", err)
	}

	sub := r.subdominio(ctx, contaID)
	out := make([]conversa.Conversa, 0, len(linhas))
	for _, l := range linhas {
		out = append(out, r.paraConversa(l, sub))
	}
	return out, contagem.Total, contagem.NaoLidas, nil
}

func (r *ConversaRepoV1) Buscar(ctx context.Context, contaID, conversaID uuid.UUID) (conversa.Conversa, error) {
	c, err := r.q.BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{
		ID:        conversaID,
		AccountID: contaID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return conversa.Conversa{}, conversa.ErrNaoEncontrada
		}
		return conversa.Conversa{}, fmt.Errorf("buscando conversa: %w", err)
	}

	sub := r.subdominio(ctx, contaID)
	out := conversa.Conversa{
		ID:       c.ID,
		ContaID:  c.AccountID,
		Nome:     c.Name,
		Telefone: c.Phone,
		Funil:    c.Funnel,
		Etapa:    c.Stage,
		Status:   conversa.StatusDaConversa(c.Status, c.Paused, c.Human),
		Pausada:  c.Paused,
		Humano:   c.Human,
		NaoLidas: int(c.Unread),

		Canal:             c.Canal,
		InstagramUsuario:  c.InstagramUsuario,
		InstagramFoto:     c.InstagramFoto,
		AnuncioID:         c.AnuncioID,
		AnuncioTitulo:     c.AnuncioTitulo,
		IntegracaoUsuario: c.IntegracaoUsuario,
	}
	if c.Canal == "instagram" {
		if t, err := r.q.UltimaFalaDoLeadV1(ctx, dbv1.UltimaFalaDoLeadV1Params{ConversationID: c.ID, AccountID: contaID}); err == nil && t.Valid {
			out.UltimaFalaDoLead = t.Time
		}
	}
	if c.ExternalLeadID != nil {
		out.LeadID = *c.ExternalLeadID
		out.URLKommo = conversa.URLDoCard(sub, *c.ExternalLeadID)
	}
	if t, ok := stamp(c.LastMessageAt); ok {
		out.UltimaEm = t.Time
	}
	if t, ok := stamp(c.CreatedAt); ok {
		out.CriadaEm = t.Time
	}
	return out, nil
}

func (r *ConversaRepoV1) Mensagens(ctx context.Context, contaID, conversaID uuid.UUID, antes *time.Time, porPagina int) ([]conversa.Mensagem, error) {
	// O serviço já limita o lote a 1..100; repetir o limite aqui torna a troca
	// para int32 segura por construção, sem depender de quem chama.
	var lim int32
	switch {
	case porPagina > 100:
		lim = 100
	case porPagina < 1:
		lim = 1
	default:
		lim = int32(porPagina)
	}
	p := dbv1.ListarMensagensV1Params{
		ConversationID: conversaID,
		AccountID:      contaID,
		Lim:            lim,
	}
	if antes != nil {
		p.FiltrarAntes = true
		p.Antes = pgtype.Timestamptz{Time: *antes, Valid: true}
	}

	linhas, err := r.q.ListarMensagensV1(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("listando mensagens: %w", err)
	}

	out := make([]conversa.Mensagem, 0, len(linhas))
	for _, m := range linhas {
		msg := conversa.Mensagem{
			ID:          m.ID,
			ConversaID:  m.ConversationID,
			Autor:       conversa.Autor(m.Author),
			Tipo:        m.Type,
			Corpo:       m.Body,
			Transcricao: m.Transcription,
			URLMidia:    m.MediaUrl,
			ChaveMidia:  m.MediaKey,
			MimeMidia:   m.MediaMime,
			NomeMidia:   m.MediaName,
			Segundos:    int(m.DurationSeconds),
			Fio:         m.ThreadExterno,
		}
		if len(m.Contexto) > 0 && string(m.Contexto) != "{}" {
			msg.Contexto = m.Contexto
		}
		if m.ExternalID != nil {
			msg.IDExterno = *m.ExternalID
		}
		if t, ok := stamp(m.CreatedAt); ok {
			msg.CriadaEm = t.Time
		}
		out = append(out, msg)
	}
	return out, nil
}

func (r *ConversaRepoV1) EtapasDistintas(ctx context.Context, contaID uuid.UUID) ([]string, error) {
	etapas, err := r.q.EtapasDistintasV1(ctx, contaID)
	if err != nil {
		return nil, fmt.Errorf("listando etapas: %w", err)
	}
	return etapas, nil
}
