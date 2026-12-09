package uazapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// Instâncias no servidor uazapi — o que faz vários números caberem numa conta
// sem ninguém copiar token à mão.
//
// Estes dois endpoints falam com o ADMIN token (o do servidor), não com o token
// de uma instância: são operações de plataforma. Daí não usarem `chamar`, que
// manda sempre o InstanceToken.
//
// O token de cada instância NASCE no corpo de POST /instance/create e não é
// recuperável depois por instância — só pela listagem de plataforma. É por isso
// que importar existe: sem ele, um número que já está no ar (criado pelo v1, ou
// à mão) fica inalcançável para nós, e foi exatamente o que aconteceu com a
// bestlaser.

// InstanciaRemota é uma instância como o servidor uazapi a vê.
type InstanciaRemota struct {
	ID        string `json:"id"`
	Nome      string `json:"name"`
	Token     string `json:"token"`
	Estado    string `json:"status"`
	Telefone  string `json:"owner"`
	Conectada bool   `json:"connected"`
}

// Status normaliza o estado do servidor no vocabulário do painel: o uazapi já
// devolveu "connecting", "waiting" e um booleano em versões diferentes.
func (i InstanciaRemota) Status() string {
	switch {
	case i.Conectada || i.Estado == "connected":
		return "connected"
	case i.Estado == "connecting" || i.Estado == "waiting":
		return "waiting"
	default:
		return "disconnected"
	}
}

// CriarInstancia abre uma instância NOVA no servidor e devolve o token dela.
//
// É o caminho "sem copiar token": o painel pede um apelido, nós criamos e
// guardamos o token cifrado no mesmo passo. O usuário só vê o QR depois.
func (p *Provider) CriarInstancia(ctx context.Context, conta conversation.Credenciais, nome string) (InstanciaRemota, error) {
	corpo, err := p.chamarAdmin(ctx, conta, http.MethodPost, "/instance/create", map[string]any{
		"name": nome,
	})
	if err != nil {
		return InstanciaRemota{}, err
	}
	var r InstanciaRemota
	if err := json.Unmarshal(corpo, &r); err != nil {
		return InstanciaRemota{}, fmt.Errorf("o servidor de WhatsApp respondeu a criação em formato inesperado: %w", err)
	}
	if r.Token == "" {
		// Sem token a instância existe no servidor e é inútil para nós — e o
		// token não é recuperável por instância depois. Dizer isso agora é
		// melhor do que guardar uma linha que nunca vai enviar nada.
		return InstanciaRemota{}, fmt.Errorf("o servidor criou a instância mas não devolveu o token; sem ele não dá para enviar nem receber por esse número")
	}
	return r, nil
}

// ListarInstancias devolve o que existe no servidor, com os tokens.
//
// É como se importa um número que já está no ar: o operador escolhe qual é
// desta conta, e nós guardamos o token cifrado.
func (p *Provider) ListarInstancias(ctx context.Context, conta conversation.Credenciais) ([]InstanciaRemota, error) {
	corpo, err := p.chamarAdmin(ctx, conta, http.MethodGet, "/instance/all", nil)
	if err != nil {
		return nil, err
	}
	// O formato já variou entre versões: lista crua ou objeto com a lista
	// dentro. Aceitar os dois evita que uma atualização do servidor derrube a
	// tela de números.
	var lista []InstanciaRemota
	if err := json.Unmarshal(corpo, &lista); err == nil {
		return lista, nil
	}
	var env struct {
		Instancias []InstanciaRemota `json:"instances"`
	}
	if err := json.Unmarshal(corpo, &env); err != nil {
		return nil, fmt.Errorf("o servidor de WhatsApp respondeu a listagem em formato inesperado: %w", err)
	}
	return env.Instancias, nil
}

// chamarAdmin fala com os endpoints de plataforma, que exigem o admin token do
// SERVIDOR. Separado de `chamar` de propósito: mandar o admin token onde bastava
// o da instância aumenta o estrago de um vazamento.
func (p *Provider) chamarAdmin(ctx context.Context, conta conversation.Credenciais, metodo, caminho string, corpo any) ([]byte, error) {
	if conta.URLServidor == "" {
		return nil, conversation.ErrCanalDesconectado
	}
	if conta.AdminToken == "" {
		return nil, fmt.Errorf("informe o admin token do servidor de WhatsApp em Configurações para gerenciar os números desta conta")
	}
	// Reaproveita o transporte de `chamar` trocando só o cabeçalho do token.
	c := conta
	c.InstanceToken = conta.AdminToken
	dados, err := p.chamarComCabecalho(ctx, c, metodo, caminho, corpo, "admintoken")
	if err != nil {
		return nil, err
	}
	return dados, nil
}
