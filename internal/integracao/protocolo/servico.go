package protocolo

import (
	"fmt"
	"time"
)

// Rotas internas que todo serviço de integração atende (porta interna, sem
// domínio público, todas assinadas). {conta} é o UUID da conta do KommoHub.
const (
	RotaManifesto   = "/interno/manifesto"
	RotaApp         = "/interno/contas/%s/app"
	RotaConectar    = "/interno/contas/%s/conectar"
	RotaConexoes    = "/interno/contas/%s/conexoes"
	RotaConexao     = "/interno/contas/%s/conexoes/%s"
	RotaSincronizar = "/interno/contas/%s/conexoes/%s/sincronizar"
	RotaConta       = "/interno/contas/%s"
	RotaEnviar      = "/interno/contas/%s/enviar"
	RotaCatalogo    = "/interno/contas/%s/catalogo"
)

// RotaEventos é a entrada do núcleo para os eventos de uma integração
// ({slug}). Também é o caminho que entra na assinatura.
const RotaEventos = "/webhooks/integracoes/%s"

// Rota monta uma rota com os parâmetros.
func Rota(modelo string, partes ...any) string { return fmt.Sprintf(modelo, partes...) }

// App é a configuração do app da conta NA plataforma (cada cliente cadastra o
// seu). O segredo nunca volta: só a dica, como em todo o painel.
type App struct {
	Configurado       bool   `json:"configurado"`
	ClientID          string `json:"client_id"`
	SegredoDica       string `json:"segredo_dica"`
	URLDeRetorno      string `json:"url_de_retorno"`
	URLDeNotificacoes string `json:"url_de_notificacoes"`
}

// AppEntrada grava o app. Segredo vazio mantém o que está guardado.
type AppEntrada struct {
	ClientID string `json:"client_id"`
	Segredo  string `json:"segredo"`
}

// URLDeConexao é para onde o painel manda o navegador para autorizar.
type URLDeConexao struct {
	URL string `json:"url"`
}

// ConexaoDoServico é o diagnóstico de uma conta conectada, como o serviço a
// vê: o núcleo tem o espelho (estado e interruptores), o serviço tem a saúde.
type ConexaoDoServico struct {
	ContaExterna        string     `json:"conta_externa"`
	Usuario             string     `json:"usuario"`
	Nome                string     `json:"nome"`
	Status              string     `json:"status"`
	Motivo              string     `json:"motivo,omitempty"`
	ConectadaEm         time.Time  `json:"conectada_em"`
	UltimaNotificacaoEm *time.Time `json:"ultima_notificacao_em,omitempty"`
	Pendentes           int        `json:"pendentes"`
	Falhas              int        `json:"falhas"`
	// O catálogo da conta, quando o serviço tem um: quantos itens ativos,
	// quando foi conferido por inteiro e o que deu errado na última vez.
	ItensNoCatalogo        int        `json:"itens_no_catalogo"`
	CatalogoSincronizadoEm *time.Time `json:"catalogo_sincronizado_em,omitempty"`
	ErroDoCatalogo         string     `json:"erro_do_catalogo,omitempty"`
}

// Origem de um envio: quem escreveu. A plataforma pode tratar diferente (no
// Mercado Livre, automação não responde pergunta pública).
const (
	OrigemIA        = "ia"
	OrigemHumano    = "humano"
	OrigemAutomacao = "automacao"
)

// PedidoDeEnvio pede ao serviço que responda numa thread.
type PedidoDeEnvio struct {
	ContaExterna string `json:"conta_externa"`
	Thread       Thread `json:"thread"`
	Texto        string `json:"texto"`
	// Idempotencia: o mesmo valor duas vezes é o mesmo envio — o serviço não
	// manda de novo, devolve o que já mandou.
	Idempotencia string `json:"idempotencia"`
	Origem       string `json:"origem"`
}

// RespostaDeEnvio confirma o envio.
type RespostaDeEnvio struct {
	IDExterno string `json:"id_externo"`
}

// PedidoDeCatalogo diz de quais contas conectadas o catálogo é feito — o
// núcleo é quem sabe em quais o interruptor está ligado.
type PedidoDeCatalogo struct {
	ContasExternas []string `json:"contas_externas"`
}

// URLDoCatalogo é o endereço MCP do catálogo e o token para usá-lo. A URL
// pode vir relativa ("/mcp/…"): ela é do serviço, e o endereço dele quem sabe
// é o núcleo (o mesmo das rotas internas).
type URLDoCatalogo struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}
