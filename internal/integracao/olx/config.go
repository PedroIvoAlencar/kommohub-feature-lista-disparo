// Package olx é o serviço de integração da OLX: um binário próprio
// (cmd/integracao-olx) que guarda o que é da plataforma — apps, tokens, o
// que os webhooks entregam — no schema dele e conversa com o núcleo pelo
// protocolo assinado. O núcleo continua dono das conversas, da IA e dos
// cards; ver docs/decisoes.md §14, docs/integracoes.md e
// docs/plano-integracao-olx.md.
package olx

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/caarlos0/env/v11"
)

// Config do serviço. É dele e pequena de propósito: o serviço não precisa do
// JWT, da chave mestra nem das chaves de IA do núcleo — e não deve tê-las.
type Config struct {
	Env      string `env:"APP_ENV"   envDefault:"development"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`

	// HTTPAddr é o lado público (retorno da autorização e os webhooks da
	// OLX). HTTPInternoAddr é o lado do núcleo, sem domínio público.
	HTTPAddr        string `env:"HTTP_ADDR"         envDefault:":8080"`
	HTTPInternoAddr string `env:"HTTP_INTERNO_ADDR" envDefault:":8081"`

	DatabaseURL string `env:"DATABASE_URL,required"`

	// NucleoURL é o núcleo pela rede interna ("http://api:8080"), e
	// SegredoNucleo assina a conversa com ele nos dois sentidos — o mesmo
	// valor do SEGREDO_INTEGRACAO_OLX do núcleo.
	NucleoURL     string `env:"NUCLEO_URL,required"`
	SegredoNucleo string `env:"SEGREDO_NUCLEO,required"`

	// ChaveSegredos (64 caracteres hex) sela os tokens, os segredos dos apps
	// e os das URLs dos webhooks. Trocar a chave torna ilegível tudo o que já
	// está guardado: as contas teriam de reconectar.
	ChaveSegredos string `env:"CHAVE_SEGREDOS,required"`

	// URLPublica é como a OLX e o navegador chegam ao serviço
	// ("https://kommohub.zielhub.com/integracao-olx"). Dela saem a URL de
	// retorno que o cliente pede no cadastro do app e as dos webhooks.
	URLPublica string `env:"URL_PUBLICA,required"`
	// URLPainel é para onde o navegador volta depois de autorizar.
	URLPainel string `env:"URL_PAINEL,required"`

	OLXAuth string `env:"OLX_AUTH_URL" envDefault:"https://auth.olx.com.br"`
	OLXAPI  string `env:"OLX_API_URL"  envDefault:"https://apps.olx.com.br"`

	// IPsPermitidos, quando definido, é de onde os webhooks podem vir (a OLX
	// publica o 54.162.151.93). Vazio, vale só o segredo da URL: a OLX não
	// assina o que manda, e um IP que ela troque sem avisar não pode fazer
	// lead se perder.
	IPsPermitidos []string `env:"OLX_IPS_PERMITIDOS" envSeparator:","`

	ips []netip.Addr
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
	c.ips = nil
	for _, ip := range c.IPsPermitidos {
		if ip = strings.TrimSpace(ip); ip == "" {
			continue
		}
		a, err := netip.ParseAddr(ip)
		if err != nil {
			return fmt.Errorf("OLX_IPS_PERMITIDOS tem um IP inválido: %q", ip)
		}
		c.ips = append(c.ips, a)
	}
	c.URLPublica = strings.TrimRight(c.URLPublica, "/")
	c.URLPainel = strings.TrimRight(c.URLPainel, "/")
	c.OLXAuth = strings.TrimRight(c.OLXAuth, "/")
	c.OLXAPI = strings.TrimRight(c.OLXAPI, "/")
	return nil
}

func (c Config) chave() ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(c.ChaveSegredos))
	if err != nil || len(b) != 32 {
		return nil, errors.New("CHAVE_SEGREDOS precisa ter 64 caracteres hexadecimais (32 bytes)")
	}
	return b, nil
}

// URLDeRetorno é a URL de retorno que o cliente pede no cadastro do app.
func (c Config) URLDeRetorno() string { return c.URLPublica + "/oauth/retorno" }

// URLDoWebhook é o endereço de um dos webhooks de uma conexão: o segredo na
// URL é o que a autentica, porque a OLX não assina o que manda.
func (c Config) URLDoWebhook(tipo, segredo string) string {
	return c.URLPublica + "/" + tipo + "/" + segredo
}
