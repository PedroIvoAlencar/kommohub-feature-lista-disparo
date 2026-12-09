package handlers

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Lista de disparo: o cadastro do que o operador pretende contatar.
//
// Separada de envios_automaticos (a FILA) de propósito: a lista é intenção
// (marcação manual de verificado e disparado, e observação por loja), a fila é
// execução (status, lease, mensagem externa). Uma linha aqui pode virar zero ou
// várias na fila; e a fila pode existir sem passar por aqui (cadência, automação).
//
// Dois checkboxes independentes:
//   verificado — o operador conferiu telefone e @ antes de disparar
//   disparado  — a loja já entrou na fila (o botão "Disparar")
//
// Fecha as lacunas 15 (destrutivo com confirmação), 17 (filtro no servidor) e
// 28 (estado de aba na URL) do plano.

// handleDoInstagram é o formato do @. O Instagram não aceita hífen no nome de
// usuário. O servidor valida mesmo que o cliente já valide — o cliente pode
// estar desatualizado, e a API tem que ser verdade por si.
var handleDoInstagram = regexp.MustCompile(`^@[a-zA-Z0-9._]{1,30}$`)

// ---------------------------------------------------------------- conversão

func paraListaDeDisparoItem(l dbv1.ListaDeDisparo) gen.ListaDeDisparoItem {
	out := gen.ListaDeDisparoItem{
		ID:           l.ID,
		AccountID:    l.AccountID,
		Numero:       l.Numero,
		Nome:         l.Nome,
		Instagram:    l.Instagram,
		Verificado:   l.Verificado,
		Disparado:    l.Disparado,
		Observacao:   l.Observacao,
		CriadoEm:     l.CriadoEm.Time,
		AtualizadoEm: l.AtualizadoEm.Time,
	}
	if l.VerificadoEm.Valid {
		t := l.VerificadoEm.Time
		out.VerificadoEm = &t
	}
	if l.DisparadoEm.Valid {
		t := l.DisparadoEm.Time
		out.DisparadoEm = &t
	}
	return out
}

// ---------------------------------------------------------------- validação

// normalizarNumero tira tudo que não é dígito. O número é a chave de contato no
// WhatsApp — "+55 (11) 99999-9999" e "5511999999999" são a MESMA pessoa, e
// guardar as duas cria dois leads.
func normalizarNumero(bruto string) string {
	var b strings.Builder
	for _, r := range bruto {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func validarNumero(bruto string) (string, error) {
	n := normalizarNumero(bruto)
	if len(n) < 10 || len(n) > 15 {
		return "", transport.Invalido(map[string]string{
			"numero": "Informe o número com DDD e DDI, só dígitos. Ex.: 5511999999999.",
		})
	}
	return n, nil
}

func validarInstagram(bruto string) (string, error) {
	if strings.TrimSpace(bruto) == "" {
		return "", nil
	}
	// Aceita com ou sem @: "loja.mariana" vira "@loja.mariana".
	if !strings.HasPrefix(bruto, "@") {
		bruto = "@" + bruto
	}
	if !handleDoInstagram.MatchString(bruto) {
		return "", transport.Invalido(map[string]string{
			"instagram": "Use o formato @loja, com até 30 caracteres (letras, números, ponto e sublinhado).",
		})
	}
	return bruto, nil
}

// ehViolacaoDeUnicidade reconhece o 23505 do Postgres sem depender do texto.
func ehViolacaoDeUnicidade(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ---------------------------------------------------------------- rotas

// ListListaDeDisparo lista as lojas da lista, paginadas e filtradas no servidor.
func (s *Servidor) ListListaDeDisparo(ctx context.Context, req gen.ListListaDeDisparoRequestObject) (gen.ListListaDeDisparoResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	pagina, porPagina := paginacao(req.Params.Page, req.Params.PerPage)

	q := s.q()
	params := dbv1.ListarListaDeDisparoV1Params{
		AccountID:       req.AccountID,
		Q:               deref(req.Params.Q),
		Verificado:      req.Params.Verificado,
		Disparado:       req.Params.Disparado,
		SoComObservacao: req.Params.SoComObservacao != nil && *req.Params.SoComObservacao,
		Lim:             i32(porPagina),
		Desloc:          i32((pagina - 1) * porPagina),
	}
	linhas, err := q.ListarListaDeDisparoV1(ctx, params)
	if err != nil {
		return nil, transport.Interno(err)
	}
	total, err := q.ContarListaDeDisparoV1(ctx, dbv1.ContarListaDeDisparoV1Params{
		AccountID:       req.AccountID,
		Q:               params.Q,
		Verificado:      req.Params.Verificado,
		Disparado:       req.Params.Disparado,
		SoComObservacao: params.SoComObservacao,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	itens := make([]gen.ListaDeDisparoItem, 0, len(linhas))
	for _, l := range linhas {
		itens = append(itens, paraListaDeDisparoItem(l))
	}
	return gen.ListListaDeDisparo200JSONResponse{
		Items:   itens,
		Total:   total,
		Page:    pagina,
		PerPage: porPagina,
		HasNext: int64(pagina*porPagina) < total,
	}, nil
}

// GetListaDeDisparoItem detalha uma loja.
func (s *Servidor) GetListaDeDisparoItem(ctx context.Context, req gen.GetListaDeDisparoItemRequestObject) (gen.GetListaDeDisparoItemResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	l, err := s.q().BuscarListaDeDisparoV1(ctx, dbv1.BuscarListaDeDisparoV1Params{
		ID: req.ItemID, AccountID: req.AccountID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Esta loja não está na lista de disparo desta conta.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.GetListaDeDisparoItem200JSONResponse(paraListaDeDisparoItem(l)), nil
}

// CreateListaDeDisparoItem adiciona uma loja.
func (s *Servidor) CreateListaDeDisparoItem(ctx context.Context, req gen.CreateListaDeDisparoItemRequestObject) (gen.CreateListaDeDisparoItemResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o número da loja para adicioná-la à lista.")
	}
	numero, err := validarNumero(req.Body.Numero)
	if err != nil {
		return nil, err
	}
	instagram, err := validarInstagram(deref(req.Body.Instagram))
	if err != nil {
		return nil, err
	}
	nome := strings.TrimSpace(deref(req.Body.Nome))

	l, err := s.q().CriarListaDeDisparoV1(ctx, dbv1.CriarListaDeDisparoV1Params{
		AccountID: req.AccountID,
		Numero:    numero,
		Nome:      nome,
		Instagram: instagram,
		CriadoPor: pgtype.UUID{Bytes: claims.UserID, Valid: true},
	})
	if ehViolacaoDeUnicidade(err) {
		// Devolve o id do existente em details para a UI poder abrir direto.
		existente, _ := s.q().BuscarListaDeDisparoPorNumeroV1(ctx, dbv1.BuscarListaDeDisparoPorNumeroV1Params{
			AccountID: req.AccountID, Numero: numero,
		})
		details := map[string]string{"numero": numero}
		if existente.ID != uuid.Nil {
			details["id"] = existente.ID.String()
		}
		return nil, &transport.ErroAPI{
			Status:  http.StatusConflict,
			Code:    "numero_ja_na_lista",
			Msg:     "Este número já está na lista de disparo desta conta.",
			Details: details,
		}
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateListaDeDisparoItem201JSONResponse(paraListaDeDisparoItem(l)), nil
}

// UpdateListaDeDisparoItem é o PATCH: só mexe no que veio.
func (s *Servidor) UpdateListaDeDisparoItem(ctx context.Context, req gen.UpdateListaDeDisparoItemRequestObject) (gen.UpdateListaDeDisparoItemResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe ao menos um campo para atualizar.")
	}
	b := req.Body

	params := dbv1.AtualizarListaDeDisparoV1Params{
		ID: req.ItemID, AccountID: req.AccountID,
	}

	if b.Numero != nil {
		n, err := validarNumero(*b.Numero)
		if err != nil {
			return nil, err
		}
		params.Numero = &n
	}
	if b.Instagram != nil {
		ig, err := validarInstagram(*b.Instagram)
		if err != nil {
			return nil, err
		}
		params.Instagram = &ig
	}
	if b.Nome != nil {
		nome := strings.TrimSpace(*b.Nome)
		params.Nome = &nome
	}
	if b.Observacao != nil {
		obs := *b.Observacao
		if len(obs) > 2000 {
			return nil, transport.Invalido(map[string]string{
				"observacao": "A observação vai até 2000 caracteres.",
			})
		}
		params.Observacao = &obs
	}

	l, err := s.q().AtualizarListaDeDisparoV1(ctx, params)
	if ehViolacaoDeUnicidade(err) {
		return nil, &transport.ErroAPI{
			Status: http.StatusConflict,
			Code:   "numero_ja_na_lista",
			Msg:    "Já existe outra loja com este número nesta conta.",
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Esta loja não está na lista de disparo desta conta.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateListaDeDisparoItem200JSONResponse(paraListaDeDisparoItem(l)), nil
}

// DeleteListaDeDisparoItem exige confirmação explícita (lacuna 15).
func (s *Servidor) DeleteListaDeDisparoItem(ctx context.Context, req gen.DeleteListaDeDisparoItemRequestObject) (gen.DeleteListaDeDisparoItemResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || !req.Body.Confirm {
		return nil, transport.BadRequest("Confirme a remoção enviando `confirm: true`.")
	}
	linhas, err := s.q().ApagarListaDeDisparoV1(ctx, dbv1.ApagarListaDeDisparoV1Params{
		ID: req.ItemID, AccountID: req.AccountID,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Esta loja não está na lista de disparo desta conta.")
	}
	return gen.DeleteListaDeDisparoItem204Response{}, nil
}

// SetListaDeDisparoItemVerificado marca ou desmarca o checkbox "verifiquei".
// Idempotente: o primeiro `verificado_em` vale.
func (s *Servidor) SetListaDeDisparoItemVerificado(ctx context.Context, req gen.SetListaDeDisparoItemVerificadoRequestObject) (gen.SetListaDeDisparoItemVerificadoResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe `verificado: true` ou `verificado: false`.")
	}
	var (
		l   dbv1.ListaDeDisparo
		err error
	)
	if req.Body.Verificado {
		l, err = s.q().MarcarVerificadoV1(ctx, dbv1.MarcarVerificadoV1Params{
			ID: req.ItemID, AccountID: req.AccountID,
		})
	} else {
		l, err = s.q().DesmarcarVerificadoV1(ctx, dbv1.DesmarcarVerificadoV1Params{
			ID: req.ItemID, AccountID: req.AccountID,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Esta loja não está na lista de disparo desta conta.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetListaDeDisparoItemVerificado200JSONResponse(paraListaDeDisparoItem(l)), nil
}

// SetListaDeDisparoItemDisparado marca ou desmarca o botão "Disparar".
// Idempotente: o primeiro `disparado_em` vale.
func (s *Servidor) SetListaDeDisparoItemDisparado(ctx context.Context, req gen.SetListaDeDisparoItemDisparadoRequestObject) (gen.SetListaDeDisparoItemDisparadoResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe `disparado: true` ou `disparado: false`.")
	}
	var (
		l   dbv1.ListaDeDisparo
		err error
	)
	if req.Body.Disparado {
		l, err = s.q().MarcarDisparoV1(ctx, dbv1.MarcarDisparoV1Params{
			ID: req.ItemID, AccountID: req.AccountID,
		})
	} else {
		l, err = s.q().DesmarcarDisparoV1(ctx, dbv1.DesmarcarDisparoV1Params{
			ID: req.ItemID, AccountID: req.AccountID,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Esta loja não está na lista de disparo desta conta.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetListaDeDisparoItemDisparado200JSONResponse(paraListaDeDisparoItem(l)), nil
}
