package handlers

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// A chave do Hermes gerada por conta: com a chave de administrador do LiteLLM
// na instalação, ligar o Hermes já cria a chave da conta — ninguém cola nada,
// e o LiteLLM mede o consumo de cada cliente à parte.

func (s *suite) chaveGuardadaDoHermes() string {
	s.T.Helper()
	s.Creds.mu.Lock()
	defer s.Creds.mu.Unlock()
	return s.Creds.valores[credencial.TipoHermesKey]
}

func TestHermes_LigarGeraAChaveDaConta(t *testing.T) {
	s := novaSuite(t, comHTTP(), comHermes(), comGeradorHermes())
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende.')`, s.ContaID)

	if st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes"), nil); st != http.StatusOK {
		t.Fatalf("ligar o Hermes = %d %s", st, corpo)
	}
	geracao := s.Hermes.UmaEm(t, "/key/generate")
	pedido := geracao.JSON(t)
	if geracao.Token != "Bearer "+chaveAdminHermesDeTeste || pedido["key_alias"] != "kommohub-"+s.ContaID.String() || pedido["key_type"] != "llm_api" {
		t.Errorf("geração = %s %v", geracao.Token, pedido)
	}
	if got := s.chaveGuardadaDoHermes(); got != "sk-gerada-1" {
		t.Fatalf("chave guardada = %q", got)
	}
	e := s.estadoDoHermes()
	if !e.Automatic || e.KeySource != gen.HermesKeySourceAccount || e.KeyHint == nil {
		t.Errorf("estado = %+v", e)
	}

	// A chave gerada é a que fala com os modelos, e o seletor já tem os dele.
	if modelos := s.modelosDoSeletor(); !strings.Contains(strings.Join(modelos, ","), "hermes/qwen3.6-35b") {
		t.Errorf("modelos = %v", modelos)
	}
	if r := s.Hermes.UmaEm(t, "/models"); r.Token != "Bearer sk-gerada-1" {
		t.Errorf("os modelos foram pedidos com %q", r.Token)
	}

	// Gerar outra: a anterior sai do LiteLLM, a nova fica.
	st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes/key/regenerate"), nil)
	if st != http.StatusOK || s.chaveGuardadaDoHermes() != "sk-gerada-2" {
		t.Fatalf("gerar outra = %d %s (guardada %q)", st, corpo, s.chaveGuardadaDoHermes())
	}
	if n := len(s.Hermes.Em("/key/delete")); n != 2 {
		t.Errorf("apagadas no LiteLLM = %d; queria a órfã antes da primeira e a velha antes da segunda", n)
	}

	// Com o agente no Hermes, remover a chave pode: a próxima conversa gera outra.
	if st, corpo := s.trocarModelo("hermes/qwen3.6-35b"); st != http.StatusOK {
		t.Fatalf("escolher o modelo = %d %s", st, corpo)
	}
	if st, corpo := s.fazerJSON(http.MethodPut, s.contaPath("/integrations/hermes/settings"), map[string]any{"key": ""}); st != http.StatusOK {
		t.Fatalf("remover a chave com geração automática = %d %s", st, corpo)
	}
	chave, _, err := s.Srv.chaveHermes(context.Background(), s.ContaID)
	if err != nil || chave != "sk-gerada-3" {
		t.Errorf("depois de remover, a conta usa %q (%v); queria uma nova gerada", chave, err)
	}
}

func TestHermes_ContaLigadaAntesGanhaChaveNaPrimeiraConversa(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comHermes("Temos o casal!"), comGeradorHermes())
	// Ligada antes da geração existir: integração ativa, nenhuma chave.
	conv := contaNoHermes(t, s)
	s.Creds.mu.Lock()
	delete(s.Creds.valores, credencial.TipoHermesKey)
	s.Creds.mu.Unlock()

	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	if r := s.Hermes.UmaEm(t, "/chat/completions"); r.Token != "Bearer sk-gerada-1" {
		t.Errorf("o turno usou %q; queria a chave gerada agora", r.Token)
	}
}

func TestHermes_UmaChavePorContaMesmoComPedidosJuntos(t *testing.T) {
	s := novaSuite(t, comHermes(), comGeradorHermes())
	mustExec(t, s.DB, `INSERT INTO integracoes_ativas (account_id, integracao) VALUES ($1,'hermes')`, s.ContaID)

	var wg sync.WaitGroup
	chaves := make([]string, 5)
	for i := range chaves {
		wg.Add(1)
		go func() {
			defer wg.Done()
			chaves[i], _, _ = s.Srv.chaveHermes(context.Background(), s.ContaID)
		}()
	}
	wg.Wait()
	if n := len(s.Hermes.Em("/key/generate")); n != 1 {
		t.Errorf("chaves geradas = %d, queria 1", n)
	}
	for _, c := range chaves {
		if c != "sk-gerada-1" {
			t.Errorf("chaves devolvidas = %v", chaves)
			break
		}
	}
}

func TestHermes_SemIntegracaoLigadaNaoGeraChave(t *testing.T) {
	s := novaSuite(t, comHTTP(), comHermes(), comGeradorHermes())
	if _, _, err := s.Srv.chaveHermes(context.Background(), s.ContaID); err == nil {
		t.Error("conta sem o Hermes ligado ganhou chave")
	}
	if st, corpo := s.fazerJSON(http.MethodPost, s.contaPath("/integrations/hermes/key/regenerate"), nil); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "hermes_not_enabled") {
		t.Errorf("gerar outra sem o Hermes ligado = %d %s", st, corpo)
	}
	if n := len(s.Hermes.Em("/key/generate")); n != 0 {
		t.Errorf("chaves geradas para conta desligada = %d", n)
	}
}
