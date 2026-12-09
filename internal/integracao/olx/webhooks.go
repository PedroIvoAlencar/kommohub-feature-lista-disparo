package olx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/agenciabs7/kommohub/internal/integracao/olx/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/olx/olxapi"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// Os três webhooks de um vendedor: o chat (as mensagens dos compradores), os
// leads (quem pediu contato pelo anúncio) e os avisos de status dos anúncios
// importados. A OLX não assina nenhum deles; cada conexão tem um segredo
// próprio na URL, e o lead e o aviso de anúncio trazem também o token
// combinado no cadastro.

func hashDoSegredo(segredo string) string {
	h := sha256.Sum256([]byte(segredo))
	return hex.EncodeToString(h[:])
}

// segredosDaConexao abre o segredo da URL e o token dos webhooks.
func (s *Servico) segredosDaConexao(c banco.Conexao) (segredo, chave string, err error) {
	if segredo, err = s.abrir(c.SegredoUrl, aadDaURL(c.AccountID, c.Externo)); err != nil {
		return "", "", err
	}
	chave, err = s.abrir(c.TokenWebhook, aadDoToken(c.AccountID, c.Externo))
	return segredo, chave, err
}

// ativarWebhooks cadastra na OLX o que falta: o chat (que a OLX troca sem
// reclamar, então vai sempre), e os leads e os avisos de anúncio que não
// existirem mais. O que a OLX recusou vira o webhooks_erro da conexão, em
// texto para a tela; o erro devolvido é só o que impediu de tentar.
func (s *Servico) ativarWebhooks(ctx context.Context, c banco.Conexao, token string) (banco.Conexao, error) {
	segredo, chave, err := s.segredosDaConexao(c)
	if err != nil {
		return c, err
	}
	var recusas []string
	expirou := false
	anotar := func(o string, err error) {
		if errors.Is(err, olxapi.ErrTokenInvalido) {
			expirou = true
		}
		s.log.WarnContext(ctx, "a OLX não ativou um webhook", "conta", c.AccountID, "vendedor", c.Externo, "webhook", o, "err", err)
		recusas = append(recusas, o+" ("+err.Error()+")")
	}

	if err := s.olx.AtivarChat(ctx, token, s.cfg.URLDoWebhook(webhookChat, segredo)); err != nil {
		c.ChatAtivo = false
		anotar("o chat", err)
	} else {
		c.ChatAtivo = true
	}
	c.LeadConfig, err = cadastroVivo(c.LeadConfig, func() error { return s.olx.ConsultarLeads(ctx, token, c.LeadConfig) },
		func() (string, error) {
			return s.olx.CadastrarLeads(ctx, token, s.cfg.URLDoWebhook(webhookLead, segredo), chave)
		})
	if err != nil {
		anotar("os leads", err)
	}
	c.AnuncioConfig, err = cadastroVivo(c.AnuncioConfig, func() error { return s.olx.ConsultarAvisosDeAnuncio(ctx, token, c.AnuncioConfig) },
		func() (string, error) {
			return s.olx.CadastrarAvisosDeAnuncio(ctx, token, s.cfg.URLDoWebhook(webhookAnuncio, segredo), chave)
		})
	if err != nil {
		anotar("os avisos de status dos anúncios (só valem para anúncios importados)", err)
	}

	c.WebhooksErro = ""
	if len(recusas) > 0 {
		c.WebhooksErro = "A OLX não ativou " + strings.Join(recusas, "; ") +
			". Use \"Conferir os webhooks na OLX\" para tentar de novo."
	}
	if err := s.q().MarcarWebhooks(ctx, banco.MarcarWebhooksParams{
		ID: c.ID, ChatAtivo: c.ChatAtivo, LeadConfig: c.LeadConfig, AnuncioConfig: c.AnuncioConfig, WebhooksErro: c.WebhooksErro,
	}); err != nil {
		return c, err
	}
	if expirou {
		return s.expirar(ctx, c)
	}
	return c, nil
}

// cadastroVivo devolve o id de um cadastro que existe na OLX: o guardado, se
// ela ainda o tem, ou um novo. Erro de consulta que não seja "não existe"
// mantém o guardado — melhor não duplicar o cadastro por uma falha de rede.
func cadastroVivo(atual string, consultar func() error, cadastrar func() (string, error)) (string, error) {
	if atual != "" {
		err := consultar()
		if err == nil {
			return atual, nil
		}
		if !errors.Is(err, olxapi.ErrNaoEncontrado) {
			return atual, err
		}
	}
	id, err := cadastrar()
	if err != nil {
		return "", err
	}
	return id, nil
}

// desativarWebhooks desfaz os três cadastros na OLX. O que já não existia lá
// conta como desfeito; o resto vai para o log — quem desconecta não pode
// ficar preso a uma recusa da OLX.
func (s *Servico) desativarWebhooks(ctx context.Context, c banco.Conexao, token string) {
	falhou := func(o string, err error) {
		if err != nil && !errors.Is(err, olxapi.ErrNaoEncontrado) {
			s.log.WarnContext(ctx, "a OLX não desfez um webhook", "conta", c.AccountID, "vendedor", c.Externo, "webhook", o, "err", err)
		}
	}
	falhou("chat", s.olx.DesativarChat(ctx, token))
	if c.LeadConfig != "" {
		falhou("leads", s.olx.RemoverLeads(ctx, token, c.LeadConfig))
	}
	if c.AnuncioConfig != "" {
		falhou("anuncios", s.olx.RemoverAvisosDeAnuncio(ctx, token, c.AnuncioConfig))
	}
	if err := s.q().MarcarWebhooks(ctx, banco.MarcarWebhooksParams{ID: c.ID}); err != nil {
		s.log.WarnContext(ctx, "webhooks desfeitos mas não marcados", "conexao", c.ID, "err", err)
	}
}

// expirar marca a conexão cujo token a OLX recusou e avisa o núcleo — que
// avisa a equipe para reconectar.
func (s *Servico) expirar(ctx context.Context, c banco.Conexao) (banco.Conexao, error) {
	c.Status, c.Motivo = protocolo.ConexaoExpirada, "A OLX não aceitou mais o acesso a esta conta."
	if err := s.q().MarcarConexao(ctx, banco.MarcarConexaoParams{ID: c.ID, Status: c.Status, Motivo: c.Motivo}); err != nil {
		return c, err
	}
	c.Access = nil
	_, err := s.avisarConexao(ctx, c)
	return c, err
}

// tokenDaConexao abre o access token guardado.
func (s *Servico) tokenDaConexao(c banco.Conexao) (string, error) {
	if c.Status != protocolo.ConexaoConectada || len(c.Access) == 0 {
		return "", ErrConexaoInativa
	}
	return s.abrir(c.Access, aadDoAccess(c.ID))
}

// ErrConexaoInativa: a conexão não está conectada (expirou, foi desconectada).
var ErrConexaoInativa = errors.New("a conta da OLX não está conectada")
