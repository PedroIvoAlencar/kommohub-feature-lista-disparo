package handlers

import (
	"strings"
	"testing"
)

// TestCookieRefresh trava os atributos do cookie httpOnly — é o cerne do fix de
// sessão: sem eles, o refresh do front (que só conta com o cookie) não funciona.
func TestCookieRefresh(t *testing.T) {
	prod := &Servidor{cookieSeguro: true}

	set := prod.cookieRefresh("tok123", 604800)
	for _, atributo := range []string{
		"kh_refresh=tok123", // nome e valor
		"Path=/api/auth",    // só as rotas de sessão recebem
		"HttpOnly",          // JavaScript nunca lê (defesa XSS)
		"Secure",            // só HTTPS em produção
		"SameSite=Strict",   // dispensa CSRF token same-site
		"Max-Age=604800",    // vive o TTL do refresh
	} {
		if !strings.Contains(set, atributo) {
			t.Errorf("cookie de sessão não contém %q\n  veio: %s", atributo, set)
		}
	}

	// Em dev (localhost sem TLS) o Secure sai — senão o navegador descarta o cookie.
	dev := (&Servidor{cookieSeguro: false}).cookieRefresh("t", 60)
	if strings.Contains(dev, "Secure") {
		t.Errorf("em dev o cookie não pode ser Secure: %s", dev)
	}

	// Logout expira o cookie no navegador.
	limpo := prod.cookieRefresh("", -1)
	if !strings.Contains(limpo, "Max-Age=0") {
		t.Errorf("logout deveria expirar o cookie (Max-Age=0): %s", limpo)
	}
}
