// Package mercadolivre é o serviço de integração do Mercado Livre: um binário
// próprio (cmd/integracao-mercadolivre) que guarda o que é da plataforma —
// apps, tokens, notificações — no schema dele e conversa com o núcleo pelo
// protocolo assinado. O núcleo continua dono das conversas, da IA e dos
// cards; ver docs/decisoes.md §14 e docs/integracoes.md.
package mercadolivre

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/caarlos0/env/v11"
)

// Config do serviço. É dele e pequena de propósito: o serviço não precisa do
// JWT, da chave mestra nem das chaves de IA do núcleo — e não deve tê-las.
type Config struct {
	Env      string `env:"APP_ENV"   envDefault:"development"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`

	// HTTPAddr é o lado público (retorno da autorização e notificações do
	// Mercado Livre). HTTPInternoAddr é o lado do núcleo, sem domínio público.
	HTTPAddr        string `env:"HTTP_ADDR"         envDefault:":8080"`
	HTTPInternoAddr string `env:"HTTP_INTERNO_ADDR" envDefault:":8081"`

	DatabaseURL string `env:"DATABASE_URL,required"`

	// NucleoURL é o núcleo pela rede interna ("http://api:8080"), e
	// SegredoNucleo assina a conversa com ele nos dois sentidos — o mesmo
	// valor do SEGREDO_INTEGRACAO_MERCADOLIVRE do núcleo.
	NucleoURL     string `env:"NUCLEO_URL,required"`
	SegredoNucleo string `env:"SEGREDO_NUCLEO,required"`

	// ChaveSegredos (64 caracteres hex) sela os tokens e os segredos dos apps.
	// Trocar a chave torna ilegível tudo o que já está guardado: as contas
	// teriam de reconectar.
	ChaveSegredos string `env:"CHAVE_SEGREDOS,required"`

	// URLPublica é como o Mercado Livre e o navegador chegam ao serviço
	// ("https://kommohub.zielhub.com/integracao-mercadolivre"). É dela que
	// saem a URL de retorno e a de notificações que o cliente cola no app.
	URLPublica string `env:"URL_PUBLICA,required"`
	// URLPainel é para onde o navegador volta depois de autorizar.
	URLPainel string `env:"URL_PAINEL,required"`

	MLAPI  string `env:"ML_API_URL"  envDefault:"https://api.mercadolibre.com"`
	MLAuth string `env:"ML_AUTH_URL" envDefault:"https://auth.mercadolivre.com.br"`
}

// CarregarConfig lê o ambiente e confere o que precisa estar certo antes de
// o serviço aceitar qualquer requisição.
func CarregarConfig() (Config, error) {
	var c Config
	if err := env.Parse(&c); err != nil {
		return c, fmt.Errorf("lendo a configuração do ambiente: %w", err)
	}
	return c, c.validar()
}

func (c *Config) validar() error {
	if len(strings.TrimSpace(c.SegredoNucleo)) < 32 {
		return errors.New("SEGREDO_NUCLEO precisa de ao menos 32 caracteres (o Coolify gera 64)")
	}
	if _, err := c.chave(); err != nil {
		return err
	}
	for nome, u := range map[string]string{"URL_PUBLICA": c.URLPublica, "URL_PAINEL": c.URLPainel, "NUCLEO_URL": c.NucleoURL} {
		p, err := url.Parse(u)
		if err != nil || p.Scheme == "" || p.Host == "" {
			return fmt.Errorf("%s precisa ser um endereço completo (com http:// ou https://): %q", nome, u)
		}
	}
	c.URLPublica = strings.TrimRight(c.URLPublica, "/")
	c.URLPainel = strings.TrimRight(c.URLPainel, "/")
	return nil
}

func (c Config) chave() ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(c.ChaveSegredos))
	if err != nil || len(b) != 32 {
		return nil, errors.New("CHAVE_SEGREDOS precisa ter 64 caracteres hexadecimais (32 bytes)")
	}
	return b, nil
}

// URLDeRetorno é a redirect URI do app no DevCenter.
func (c Config) URLDeRetorno() string { return c.URLPublica + "/oauth/retorno" }

// URLDeNotificacoes é a URL de notificações do app da conta.
func (c Config) URLDeNotificacoes(conta string) string {
	return c.URLPublica + "/notificacoes/" + conta
}
