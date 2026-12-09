package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A tela da resposta em áudio: chave da ElevenLabs (cifrada, nunca devolvida),
// voz e a flag do espelho. A chave segue o arranjo da OpenAI — por conta com
// fallback da plataforma; voz e flag moram no agente, como a consulta
// obrigatória do MCP, porque configuram COMPORTAMENTO, não segredo.

// SetElevenlabs grava chave, voz e/ou a flag do espelho, cada uma opcional —
// omitir mantém o que está.
func (s *Servidor) SetElevenlabs(ctx context.Context, req gen.SetElevenlabsRequestObject) (gen.SetElevenlabsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que gravar: chave, voz ou a resposta em áudio.")
	}
	if s.credenciais == nil {
		return nil, transport.Interno(errors.New("processo sem serviço de credenciais"))
	}

	resp := gen.ElevenlabsResponse{}

	if req.Body.Key != nil {
		chave := strings.TrimSpace(*req.Body.Key)
		if chave == "" {
			if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoElevenLabsKey); err != nil {
				return nil, transport.Interno(err)
			}
		} else {
			if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoElevenLabsKey, chave); err != nil {
				return nil, transport.Interno(err)
			}
			// A dica nasce do valor que o painel acabou de enviar — o gravado
			// nunca é relido para isso.
			hint := crypto.Hint(chave)
			resp.Hint = &hint
		}
	}

	if req.Body.VoiceID != nil || req.Body.ResponderComAudio != nil {
		// O agente pode ainda não existir (conta recém-criada) — garante a
		// linha antes de gravar a preferência nela.
		if _, err := s.q().GarantirAgenteV1(ctx, req.AccountID); err != nil {
			return nil, transport.Interno(err)
		}
		var voz *string
		if req.Body.VoiceID != nil {
			v := strings.TrimSpace(*req.Body.VoiceID)
			voz = &v // vazio volta à voz padrão em português, e é gravável
		}
		if err := s.q().DefinirRespostaEmAudioV1(ctx, dbv1.DefinirRespostaEmAudioV1Params{
			AccountID: req.AccountID, ResponderComAudio: req.Body.ResponderComAudio, VozElevenlabs: voz,
		}); err != nil {
			return nil, transport.Interno(err)
		}
	}

	// O estado que volta é o vigente após a gravação — a tela não precisa de
	// um GET em seguida para saber onde ficou.
	resp.Configured, resp.Source = s.estadoDaChaveElevenLabs(ctx, req.AccountID)
	if agente, err := s.q().BuscarAgenteV1(ctx, req.AccountID); err == nil {
		resp.ResponderComAudio = agente.ResponderComAudio
		if agente.VozElevenlabs != "" {
			resp.VoiceID = &agente.VozElevenlabs
		}
	}
	return gen.SetElevenlabs200JSONResponse(resp), nil
}

// TestElevenlabs valida a chave enviada ou, sem corpo, a que vale para a conta
// (a dela, senão a da plataforma). Falha de rede/chave é 200 com ok:false —
// gabarito da OpenAI: "sem chave" é estado configurável, não erro de sistema.
func (s *Servidor) TestElevenlabs(ctx context.Context, req gen.TestElevenlabsRequestObject) (gen.TestElevenlabsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if s.novoVoz == nil {
		return nil, transport.Interno(errors.New("síntese de voz indisponível neste processo"))
	}

	chave := ""
	if req.Body != nil && req.Body.Key != nil {
		chave = strings.TrimSpace(*req.Body.Key)
	}
	if chave == "" {
		var err error
		chave, _, err = s.chaveElevenLabs(ctx, req.AccountID)
		if errors.Is(err, agent.ErrSemChave) {
			return gen.TestElevenlabs200JSONResponse(falhaElevenLabs(
				"Nenhuma chave da ElevenLabs configurada — nem nesta conta, nem na plataforma.")), nil
		}
		if err != nil {
			return nil, transport.Interno(err)
		}
	}

	// Um teste que trava não pode segurar a tela.
	ctx, cancelar := context.WithTimeout(ctx, 15*time.Second)
	defer cancelar()
	vozes, err := s.novoVoz(chave).Verificar(ctx)
	if err != nil {
		return gen.TestElevenlabs200JSONResponse(falhaElevenLabs(err.Error())), nil
	}
	return gen.TestElevenlabs200JSONResponse(gen.ElevenlabsTestResponse{Ok: true, Voices: &vozes}), nil
}

// estadoDaChaveElevenLabs diz se há chave utilizável e de quem ela é — a conta
// primeiro, a plataforma como fallback.
func (s *Servidor) estadoDaChaveElevenLabs(ctx context.Context, contaID uuid.UUID) (bool, *gen.CredentialSource) {
	daConta := gen.CredentialSourceAccount
	global := gen.CredentialSourceGlobal
	if s.credenciais != nil {
		if chave, err := s.credenciais.ElevenLabs(ctx, contaID); err == nil && chave != "" {
			return true, &daConta
		}
	}
	if s.chaveElevenLabsDaPlataforma != "" {
		return true, &global
	}
	return false, nil
}

func falhaElevenLabs(motivo string) gen.ElevenlabsTestResponse {
	return gen.ElevenlabsTestResponse{Ok: false, Error: &motivo}
}
