package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// O Hermes na página de integrações: os modelos de IA da própria ZielHub (o
// LiteLLM do ambiente zielhub) como terceiro provedor do Agente IA.
//
// Diferente do Mercado Livre e da OLX, não há serviço de integração nem conta
// conectada: ligar é a linha em integracoes_ativas, e o que a conta guarda é,
// no máximo, a própria chave virtual do LiteLLM — para o gasto dela ser
// medido à parte. O endereço do LiteLLM é da instalação (HERMES_BASE_URL):
// conta nenhuma aponta o servidor para outro lugar.

const slugHermes = "hermes"

// errHermesDesligadoNaConta: gerar chave só para quem ligou o Hermes.
var errHermesDesligadoNaConta = errors.New("o Hermes não está ligado nesta conta")

// prazoDaGeracaoDeChave cobre apagar a órfã e criar a nova no LiteLLM.
const prazoDaGeracaoDeChave = 30 * time.Second

// apelidoDaChaveHermes é como a chave da conta aparece no LiteLLM: é por ele
// que a ZielHub acha o consumo de cada cliente, e que a chave se apaga.
func apelidoDaChaveHermes(contaID uuid.UUID) string { return "kommohub-" + contaID.String() }

// gerarChaveHermes cria no LiteLLM a chave da conta e a guarda selada. Uma
// geração por conta por vez, mesmo entre a api e o relógio (os dois
// podem pedir ao mesmo tempo): a trava é do banco, e quem chega depois
// encontra a chave já guardada. Sem forcar, a chave guardada é devolvida
// como está; com forcar, ela é trocada.
func (s *Servidor) gerarChaveHermes(ctx context.Context, contaID uuid.UUID, forcar bool) (string, error) {
	if s.geradorHermes == nil || s.credenciais == nil {
		return "", errors.New("esta instalação não gera chaves do Hermes")
	}
	ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: slugHermes})
	if err != nil {
		return "", err
	}
	if !ligada {
		return "", errHermesDesligadoNaConta
	}
	ctx, cancelar := context.WithTimeout(ctx, prazoDaGeracaoDeChave)
	defer cancelar()
	var chave string
	err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		if err := dbv1.New(tx).TravarChaveConversaV1(ctx, "hermes-chave:"+contaID.String()); err != nil {
			return err
		}
		if !forcar {
			if atual, err := s.credenciais.Hermes(ctx, contaID); err == nil && atual != "" {
				chave = atual
				return nil
			}
		}
		apelido := apelidoDaChaveHermes(contaID)
		// Com a trava e sem chave guardada, uma chave com este apelido é órfã
		// (uma geração que não chegou a ser guardada) — ou a que está sendo
		// trocada. Nos dois casos, sai antes de nascer a nova.
		if err := s.geradorHermes.ApagarChave(ctx, apelido); err != nil {
			return err
		}
		nova, err := s.geradorHermes.GerarChave(ctx, apelido, map[string]string{
			"origem": "kommohub", "conta": contaID.String(),
		})
		if err != nil {
			return err
		}
		if err := s.credenciais.Definir(ctx, contaID, credencial.TipoHermesKey, nova); err != nil {
			// Chave criada e não guardada não pode ficar valendo sem dono.
			_ = s.geradorHermes.ApagarChave(context.WithoutCancel(ctx), apelido)
			return err
		}
		chave = nova
		s.log.InfoContext(ctx, "chave do Hermes gerada para a conta", "conta", contaID, "apelido", apelido, "troca", forcar)
		return nil
	})
	return chave, err
}

// RegenerateHermesKey troca a chave gerada da conta: a anterior para de
// valer na hora (vazou, ou alguém quer zerar o consumo).
func (s *Servidor) RegenerateHermesKey(ctx context.Context, req gen.RegenerateHermesKeyRequestObject) (gen.RegenerateHermesKeyResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if !s.hermesNaInstalacao() {
		return nil, transport.NotFound("O Hermes não está disponível nesta instalação.")
	}
	if s.geradorHermes == nil {
		return nil, transport.Conflict("hermes_sem_geracao",
			"Esta instalação não gera chaves do Hermes sozinha. Cole a chave da conta no campo acima.")
	}
	if _, err := s.gerarChaveHermes(ctx, req.AccountID, true); err != nil {
		if errors.Is(err, errHermesDesligadoNaConta) {
			return nil, transport.Conflict("hermes_not_enabled", "Ligue o Hermes nesta conta antes de gerar a chave.")
		}
		return nil, transport.Indisponivel("Não consegui gerar a chave no Hermes agora. Tente de novo em instantes.", err)
	}
	estado, err := s.estadoDoHermes(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.RegenerateHermesKey200JSONResponse(estado), nil
}

// hermesNaInstalacao: a instalação tem o Hermes configurado.
func (s *Servidor) hermesNaInstalacao() bool { return s.novoLLMHermes != nil }

// integracaoHermes é o card do Hermes no catálogo da página.
func integracaoHermes(ligada map[string]time.Time) gen.Integration {
	modelos := true
	i := gen.Integration{
		Slug:        gen.IntegrationSlug(slugHermes),
		Name:        "Hermes",
		Description: "Os modelos de IA da ZielHub, no servidor dela, para o atendimento do Agente IA.",
		Available:   true,
		Capabilities: gen.IntegrationCapabilities{
			AiModels: &modelos,
		},
	}
	if em, ok := ligada[slugHermes]; ok {
		i.Enabled = true
		i.EnabledAt = &em
	}
	return i
}

// agenteNoHermes diz se o Agente IA da conta está num modelo do Hermes. Conta
// sem agente (ou que não deu para ler) não usa modelo nenhum.
func (s *Servidor) agenteNoHermes(ctx context.Context, contaID uuid.UUID) bool {
	a, err := s.q().BuscarAgenteV1(ctx, contaID)
	return err == nil && agent.ProvedorDoModelo(a.Model) == agent.ProvedorHermes
}

// estadoDoHermes é o que a tela mostra: disponível, ligado e que chave vale.
// Segredo não volta ao navegador: só crypto.Hint.
func (s *Servidor) estadoDoHermes(ctx context.Context, contaID uuid.UUID) (gen.HermesSettings, error) {
	out := gen.HermesSettings{Available: s.hermesNaInstalacao(), Automatic: s.geradorHermes != nil, KeySource: gen.HermesKeySourceNone}
	ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: slugHermes})
	if err != nil {
		return out, err
	}
	out.Enabled = ligada
	if s.credenciais != nil {
		if chave, err := s.credenciais.Hermes(ctx, contaID); err == nil && chave != "" {
			dica := crypto.Hint(chave)
			out.KeySource, out.KeyHint = gen.HermesKeySourceAccount, &dica
			return out, nil
		}
	}
	if s.chaveHermesDaPlataforma != "" {
		out.KeySource = gen.HermesKeySourcePlatform
	}
	return out, nil
}

func (s *Servidor) GetHermesSettings(ctx context.Context, req gen.GetHermesSettingsRequestObject) (gen.GetHermesSettingsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	estado, err := s.estadoDoHermes(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.GetHermesSettings200JSONResponse(estado), nil
}

// SetHermesKey grava a chave da conta. Vazia remove — a conta volta à da
// instalação. Remover a chave de quem está num modelo do Hermes sem ter a da
// instalação deixaria o agente mudo: 409, com o caminho.
func (s *Servidor) SetHermesKey(ctx context.Context, req gen.SetHermesKeyRequestObject) (gen.SetHermesKeyResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if !s.hermesNaInstalacao() {
		return nil, transport.NotFound("O Hermes não está disponível nesta instalação.")
	}
	if s.credenciais == nil {
		return nil, transport.Interno(errors.New("serviço de credenciais indisponível neste processo"))
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a chave do Hermes (ou vazia para usar a da instalação).")
	}
	chave := strings.TrimSpace(req.Body.Key)
	if chave == "" {
		if s.chaveHermesDaPlataforma == "" && s.geradorHermes == nil {
			if s.agenteNoHermes(ctx, req.AccountID) {
				return nil, transport.Conflict("hermes_key_in_use",
					"O Agente IA desta conta usa um modelo do Hermes e a instalação não tem chave própria: sem esta, ele para de responder. Troque o modelo do agente antes de remover a chave.")
			}
		}
		if err := s.credenciais.Remover(ctx, req.AccountID, credencial.TipoHermesKey); err != nil {
			return nil, transport.Interno(err)
		}
		if s.geradorHermes != nil {
			if err := s.geradorHermes.ApagarChave(ctx, apelidoDaChaveHermes(req.AccountID)); err != nil {
				s.log.WarnContext(ctx, "chave gerada do Hermes não apagada no LiteLLM", "conta", req.AccountID, "err", err)
			}
		}
	} else if err := s.credenciais.Definir(ctx, req.AccountID, credencial.TipoHermesKey, chave); err != nil {
		return nil, transport.Interno(err)
	}
	estado, err := s.estadoDoHermes(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetHermesKey200JSONResponse(estado), nil
}

// prazoDoTesteDoHermes cobre a lista de modelos e as duas voltas da
// ferramenta num modelo local que pode estar ocupado com outra conta.
const prazoDoTesteDoHermes = 90 * time.Second

// ferramentaDeTeste é a que o teste força: inofensiva, com um argumento.
var ferramentaDeTeste = agent.Ferramenta{
	Nome:      "registrar_teste",
	Descricao: "Registra o número do teste de conexão.",
	Schema:    json.RawMessage(`{"type":"object","properties":{"numero":{"type":"integer","description":"O número do teste."}},"required":["numero"]}`),
}

// TestHermes é a pequena prova que diz se o Hermes serve ao agente: a chave
// funciona, quais modelos ela enxerga, e se o modelo chama ferramentas — o
// agente move card e busca produto por elas. Sempre 200: "não funciona" é
// estado que a tela mostra, não erro de sistema.
func (s *Servidor) TestHermes(ctx context.Context, req gen.TestHermesRequestObject) (gen.TestHermesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if !s.hermesNaInstalacao() {
		return nil, transport.NotFound("O Hermes não está disponível nesta instalação.")
	}
	falha := func(modelos []string, motivo string) gen.TestHermesResponseObject {
		if modelos == nil {
			modelos = []string{}
		}
		return gen.TestHermes200JSONResponse(gen.HermesTestResult{Ok: false, Models: modelos, Detail: &motivo})
	}
	chave, _, err := s.chaveHermes(ctx, req.AccountID)
	if errors.Is(err, agent.ErrSemChave) {
		return falha(nil, "Nenhuma chave do Hermes configurada — nem nesta conta, nem na instalação."), nil
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	ctx, cancelar := context.WithTimeout(ctx, prazoDoTesteDoHermes)
	defer cancelar()
	llm := s.novoLLMHermes(chave)
	modelos, err := llm.ModelosDisponiveis(ctx)
	if errors.Is(err, agent.ErrSemChave) {
		return falha(nil, "O Hermes recusou esta chave. Confira se ela foi copiada inteira e se ainda vale no LiteLLM."), nil
	}
	if err != nil {
		return falha(nil, "Não consegui falar com o Hermes: "+err.Error()), nil
	}
	if len(modelos) == 0 {
		return falha(modelos, "A chave funciona, mas não enxerga nenhum modelo de conversa no LiteLLM."), nil
	}
	modelo := modelos[0]
	if req.Body != nil && req.Body.Model != nil && strings.TrimSpace(*req.Body.Model) != "" {
		modelo = strings.TrimSpace(*req.Body.Model)
	}

	ferramenta, detalhe := s.provaDeFerramenta(ctx, llm, modelo)
	res := gen.HermesTestResult{Ok: true, Models: modelos, TestedModel: &modelo, ToolCalling: &ferramenta, Detail: &detalhe}
	return gen.TestHermes200JSONResponse(res), nil
}

// provaDeFerramenta força a ferramenta de teste e devolve o resultado a ela:
// o modelo tem de chamá-la com o argumento e depois responder em texto — o
// mesmo vai e vem do turno do agente.
func (s *Servidor) provaDeFerramenta(ctx context.Context, llm agent.LLM, modelo string) (bool, string) {
	pedido := agent.Requisicao{
		Modelo: modelo, Temperatura: 0, MaxTokens: 200,
		Sistema:               "Você é um teste de conexão. Faça só o que for pedido.",
		Historico:             []agent.Fala{{Papel: agent.PapelLead, Texto: "Registre o teste número 7."}},
		Ferramentas:           []agent.Ferramenta{ferramentaDeTeste},
		FerramentaObrigatoria: ferramentaDeTeste.Nome,
	}
	r, err := llm.Completar(ctx, pedido)
	if err != nil {
		return false, "O modelo " + modelo + " não respondeu ao teste: " + err.Error()
	}
	if len(r.Chamadas) == 0 || r.Chamadas[0].Ferramenta != ferramentaDeTeste.Nome {
		return false, "O modelo " + modelo + " responde, mas não chamou a ferramenta pedida: o agente não vai conseguir mover card, aplicar tag nem buscar produto com ele. " +
			"No servidor do modelo, o tool calling precisa estar ligado."
	}
	chamada := r.Chamadas[0]
	pedido.FerramentaObrigatoria = ""
	pedido.Historico = append(pedido.Historico,
		agent.Fala{Papel: agent.PapelAgente, Chamadas: r.Chamadas},
		agent.Fala{Papel: agent.PapelFerramenta, ChamadaID: chamada.ID, Texto: `{"ok":true}`},
	)
	depois, err := llm.Completar(ctx, pedido)
	if err != nil {
		return false, "O modelo " + modelo + " chamou a ferramenta, mas falhou ao continuar depois dela: " + err.Error()
	}
	if strings.TrimSpace(depois.Texto) == "" && len(depois.Chamadas) == 0 {
		return false, "O modelo " + modelo + " chamou a ferramenta, mas não respondeu depois dela."
	}
	return true, "O modelo " + modelo + " responde e chama ferramentas: o agente pode usá-lo."
}

// desligarHermes tira o Hermes da conta. Com o Agente IA num modelo dele, a
// conta ficaria muda em silêncio (lacuna 15): 409, com o caminho. A chave da
// conta fica guardada — religar não pede de novo.
func (s *Servidor) desligarHermes(ctx context.Context, contaID uuid.UUID) (gen.DisableIntegrationResponseObject, error) {
	if s.agenteNoHermes(ctx, contaID) {
		return nil, transport.Conflict("hermes_in_use",
			"O Agente IA desta conta usa um modelo do Hermes. Troque o modelo do agente antes de remover o Hermes.")
	}
	if _, err := s.q().DesativarIntegracaoV1(ctx, dbv1.DesativarIntegracaoV1Params{AccountID: contaID, Integracao: slugHermes}); err != nil {
		return nil, transport.Interno(err)
	}
	s.publicarIntegracao(ctx, contaID)
	return gen.DisableIntegration204Response{}, nil
}
