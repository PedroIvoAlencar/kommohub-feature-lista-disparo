package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A chave da DeepSeek de uma conta: gravar, testar e dizer de quem é.
//
// O arranjo é o da OpenAI e da ElevenLabs — da conta, com a da plataforma
// como fallback — e mora na aba do Agente porque é lá que se escolhe o
// modelo: quem escolhe um modelo da DeepSeek precisa ver, no mesmo lugar, se
// ele vai funcionar.

// SetDeepseekKey grava a chave. Vazia remove a da conta — ela volta a usar a
// da plataforma, se houver.
func (s *Servidor) SetDeepseekKey(ctx context.Context, req gen.SetDeepseekKeyRequestObject) (gen.SetDeepseekKeyResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if s.credenciais == nil {
		return nil, transport.Interno(errors.New("serviço de credenciais indisponível neste processo"))
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a chave da DeepSeek.")
	}
	chave := strings.TrimSpace(req.Body.Key)
	if chave == "" {
		if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoDeepSeekKey); err != nil {
			return nil, transport.Interno(err)
		}
	} else if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoDeepSeekKey, chave); err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetDeepseekKey200JSONResponse(s.estadoDaChaveDeepSeek(ctx, req.AccountID)), nil
}

// TestDeepseekKey valida a chave enviada ou, sem corpo, a que a conta usaria.
// Falha de chave ou de rede é 200 com ok:false — "não funciona" é estado que
// o operador resolve na tela, não erro de sistema.
func (s *Servidor) TestDeepseekKey(ctx context.Context, req gen.TestDeepseekKeyRequestObject) (gen.TestDeepseekKeyResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if s.novoLLMDeepSeek == nil {
		return nil, transport.Interno(errors.New("DeepSeek indisponível neste processo"))
	}
	chave := ""
	if req.Body != nil && req.Body.Key != nil {
		chave = strings.TrimSpace(*req.Body.Key)
	}
	if chave == "" {
		var err error
		chave, _, err = s.chaveDeepSeek(ctx, req.AccountID)
		if errors.Is(err, agent.ErrSemChave) {
			return gen.TestDeepseekKey200JSONResponse(falhaDeepSeek(
				"Nenhuma chave da DeepSeek configurada — nem nesta conta, nem na plataforma.")), nil
		}
		if err != nil {
			return nil, transport.Interno(err)
		}
	}

	// Um teste que trava não pode segurar a tela.
	ctx, cancelar := context.WithTimeout(ctx, 15*time.Second)
	defer cancelar()
	modelos, err := s.novoLLMDeepSeek(chave).ModelosDisponiveis(ctx)
	if errors.Is(err, agent.ErrSemChave) {
		return gen.TestDeepseekKey200JSONResponse(falhaDeepSeek("A DeepSeek recusou esta chave. Confira se ela foi copiada inteira e se a conta da DeepSeek tem saldo.")), nil
	}
	if err != nil {
		return gen.TestDeepseekKey200JSONResponse(falhaDeepSeek(err.Error())), nil
	}
	n := len(modelos)
	return gen.TestDeepseekKey200JSONResponse(gen.DeepseekTestResponse{Ok: true, ModelsAvailable: &n}), nil
}

// estadoDaChaveDeepSeek diz se há chave utilizável, de quem ela é e — quando
// é da conta — o final dela. Segredo não volta ao navegador: só crypto.Hint.
func (s *Servidor) estadoDaChaveDeepSeek(ctx context.Context, contaID uuid.UUID) gen.DeepseekKeyResponse {
	if s.credenciais != nil {
		if chave, err := s.credenciais.DeepSeek(ctx, contaID); err == nil && chave != "" {
			origem, hint := gen.CredentialSourceAccount, crypto.Hint(chave)
			return gen.DeepseekKeyResponse{Configured: true, Source: &origem, Hint: &hint}
		}
	}
	if s.chaveDeepSeekDaPlataforma != "" {
		origem := gen.CredentialSourceGlobal
		return gen.DeepseekKeyResponse{Configured: true, Source: &origem}
	}
	return gen.DeepseekKeyResponse{Configured: false}
}

func falhaDeepSeek(motivo string) gen.DeepseekTestResponse {
	return gen.DeepseekTestResponse{Ok: false, Error: &motivo}
}
