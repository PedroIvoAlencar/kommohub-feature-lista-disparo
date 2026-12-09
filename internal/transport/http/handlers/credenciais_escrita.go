package handlers

import (
	"context"
	"strings"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Escrita de credenciais. O valor em claro chega no corpo, é cifrado no formato
// do v1 e gravado; a resposta traz só a dica (últimos caracteres), nunca o
// segredo.

// SetKommoToken valida o token contra o Kommo e, se aceito, grava. Token
// recusado não é persistido (é o que o wizard de conexão espera).
func (s *Servidor) SetKommoToken(ctx context.Context, req gen.SetKommoTokenRequestObject) (gen.SetKommoTokenResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.Token) == "" {
		return nil, transport.BadRequest("Informe o token do Kommo.")
	}

	sub, err := s.q().BuscarSubdominioDaContaV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	if sub == "" {
		return nil, transport.BadRequest("Esta conta não tem subdomínio do Kommo configurado.")
	}

	// Valida antes de gravar. Token recusado devolve status, não persiste.
	cliente := s.novoKommo(sub, req.Body.Token, req.AccountID.String())
	retrato, err := cliente.Testar(ctx)
	if err != nil {
		// Token recusado é resposta de negócio (200 + status invalid), não erro
		// de sistema: o wizard mostra "token inválido" e não persiste nada.
		//nolint:nilerr // status de validação, não propagação de erro
		return gen.SetKommoToken200JSONResponse(gen.KommoTokenResponse{
			KommoStatus: gen.KommoStatusInvalid,
		}), nil
	}

	if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoKommoToken, req.Body.Token); err != nil {
		return nil, transport.Interno(err)
	}

	hint := crypto.Hint(req.Body.Token)
	nome := retrato.Nome
	resp := gen.KommoTokenResponse{KommoStatus: gen.KommoStatusOk, KommoHint: &hint}
	if nome != "" {
		resp.KommoAccountName = &nome
	}
	return gen.SetKommoToken200JSONResponse(resp), nil
}

// SetOpenaiKey grava a chave da OpenAI. Chave vazia remove a da conta e volta a
// usar a global.
func (s *Servidor) SetOpenaiKey(ctx context.Context, req gen.SetOpenaiKeyRequestObject) (gen.SetOpenaiKeyResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a chave da OpenAI.")
	}

	chave := strings.TrimSpace(req.Body.Key)
	if chave == "" {
		if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoOpenAIKey); err != nil {
			return nil, transport.Interno(err)
		}
		return gen.SetOpenaiKey200JSONResponse(gen.OpenaiKeyResponse{Source: gen.CredentialSourceGlobal}), nil
	}

	if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoOpenAIKey, chave); err != nil {
		return nil, transport.Interno(err)
	}
	hint := crypto.Hint(chave)
	return gen.SetOpenaiKey200JSONResponse(gen.OpenaiKeyResponse{
		Source: gen.CredentialSourceAccount, Hint: &hint,
	}), nil
}

// SetUazapiSettings grava o endereço do servidor uazapi e seus tokens. A URL
// não é segredo e volta na resposta; os tokens só como presença.
func (s *Servidor) SetUazapiSettings(ctx context.Context, req gen.SetUazapiSettingsRequestObject) (gen.SetUazapiSettingsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.URL) == "" {
		return nil, transport.BadRequest("Informe o endereço do servidor uazapi.")
	}
	url := strings.TrimSpace(req.Body.URL)

	if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoUazapiURL, url); err != nil {
		return nil, transport.Interno(err)
	}
	if strings.TrimSpace(req.Body.AdminToken) != "" {
		if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoUazapiToken, strings.TrimSpace(req.Body.AdminToken)); err != nil {
			return nil, transport.Interno(err)
		}
	}
	instanceSet := false
	if req.Body.InstanceToken != nil && strings.TrimSpace(*req.Body.InstanceToken) != "" {
		if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoUazapiInstance, strings.TrimSpace(*req.Body.InstanceToken)); err != nil {
			return nil, transport.Interno(err)
		}
		instanceSet = true
	} else {
		// Já pode haver um instance token de antes; reflete o estado real.
		if _, err := s.q().BuscarCredencialV1(ctx, dbv1.BuscarCredencialV1Params{
			AccountID: req.AccountID, Kind: string(credencial.TipoUazapiInstance),
		}); err == nil {
			instanceSet = true
		}
	}

	return gen.SetUazapiSettings200JSONResponse(gen.UazapiResponse{
		URL: url, InstanceSet: instanceSet,
	}), nil
}
