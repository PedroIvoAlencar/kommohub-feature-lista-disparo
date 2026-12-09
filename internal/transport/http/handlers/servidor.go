// Package handlers implementa a interface de servidor gerada do contrato.
//
// A struct Servidor embute NaoImplementado, que responde 501 nas 109 operações.
// Cada fase sobrescreve as suas — assim o contrato inteiro já existe no código
// desde o começo, e o que ainda não foi escrito diz isso em vez de dar 404.
package handlers

import (
	"context"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/acesso"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/chaveapi"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/domain/conversa"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/domain/ritmo"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// authClaims é o que o middleware de autenticação deixou no contexto.
type authClaims = auth.Claims

type Servidor struct {
	NaoImplementado

	acesso      *acesso.Servico
	contas      *conta.Servico
	conversas   *conversa.Servico
	credenciais *credencial.Servico
	// chaves é nulo fora do schema de produção, onde a tabela não existe.
	chaves    *chaveapi.Servico
	novoKommo FabricaKommo
	novoLLM   FabricaLLM
	novoMCP   FabricaMCP
	// catalogos guarda por um tempo o que o catálogo MCP de cada conta
	// declara — ver descricaoDoCatalogo; enderecos, o endereço do catálogo
	// que vem de uma integração — ver catalogoDaIntegracao.
	catalogos   cacheDeDescricoes
	enderecos   cacheDeEnderecos
	novoVoz     FabricaVoz
	eventos     *sse.Hub
	whatsapp    conversation.WhatsAppProvider
	instagram   conversation.InstagramProvider
	integracoes *integracao.Registro
	// manifestos guarda por alguns minutos o que cada serviço de integração
	// declara — ver manifestoDe.
	manifestos        cacheDeManifestos
	midia             conversation.Armazenamento
	pool              *pgxpool.Pool
	publicURL         string
	chaveDaPlataforma string
	openaiBaseURL     string

	// chaveElevenLabsDaPlataforma é a chave de TTS da agência, fallback de
	// toda conta sem a sua — o mesmo arranjo da chaveDaPlataforma da OpenAI.
	chaveElevenLabsDaPlataforma string

	// novoLLMDeepSeek e chaveDeepSeekDaPlataforma são o segundo provedor de
	// LLM. Quem escolhe entre os dois é o NOME do modelo da conta (ver
	// agent.ProvedorDoModelo e rotaDaIA) — conta que não escolheu DeepSeek
	// nunca passa por aqui.
	novoLLMDeepSeek           FabricaLLM
	chaveDeepSeekDaPlataforma string
	// novoLLMHermes é o terceiro: os modelos da própria ZielHub (o LiteLLM do
	// ambiente zielhub). Nulo quando a instalação não tem o Hermes — o card
	// some da página de integrações. chaveHermesDaPlataforma é a chave da
	// instalação, e modeloRapidoHermes o modelo das tarefas internas.
	novoLLMHermes           FabricaLLM
	chaveHermesDaPlataforma string
	modeloRapidoHermes      string
	// geradorHermes cria a chave de cada conta no LiteLLM. Nulo: a instalação
	// não tem a chave de administrador, e a conta usa a colada ou a global.
	geradorHermes agent.GeradorDeChaves
	cookieSeguro  bool
	log           *slog.Logger

	// midiaRecebida acompanha os downloads em segundo plano da mídia que o
	// lead manda (ver guardarMidiaRecebida): o webhook responde sem esperar
	// por eles, e quem precisa saber que terminaram espera aqui.
	midiaRecebida sync.WaitGroup

	// disparosEmVoo acompanha as execuções da URL de automação: o webhook
	// responde antes delas (o Kommo espera 2 segundos), e quem precisa saber
	// que terminaram espera aqui.
	disparosEmVoo sync.WaitGroup

	// enviosDeAnexo trava o envio de anexos por (conta, chave) enquanto ele
	// sai: o segundo pedido com a mesma chave chegaria antes de o primeiro
	// gravar, não acharia nada para devolver e mandaria os arquivos de novo.
	enviosDeAnexo sync.Map

	// turnosEmVoo garante um turno de IA por conversa por vez: uma rajada de
	// mensagens arma um turno só, que responde ao histórico inteiro.
	muTurnos    sync.Mutex
	turnosEmVoo map[uuid.UUID]bool

	// criacoesDeConversa garante UMA criação de conversa (e de card no Kommo)
	// por conta+telefone por vez — ver conversaParaEntrada.
	criacoesDeConversa singleflight.Group

	// sortearRitmo sorteia o intervalo entre envios automáticos. Nulo usa
	// math/rand; os testes põem um fixo para provar a faixa.
	sortearRitmo ritmo.Sorteio
}

// FabricaKommo monta um cliente do Kommo para uma conta. Injetada para os
// handlers não dependerem do adapter direto (o domínio não conhece o transporte).
type FabricaKommo func(subdominio, token, contaID string) account.KommoClient

// FabricaMCP monta a conexão com o servidor MCP do catálogo de produtos de uma
// conta. Injetada pela mesma razão das outras fábricas: o turno do agente fala
// com a porta agent.CatalogoRemoto, não com o adapter.
type FabricaMCP func(url, token string) agent.CatalogoRemoto

// FabricaLLM monta o LLM de uma conta a partir da chave dela. Injetada para o
// handler depender da porta agent.LLM, não do adapter da OpenAI.
type FabricaLLM func(chave string) agent.LLM

// FabricaVoz monta o sintetizador de voz de uma conta a partir da chave dela
// (ElevenLabs hoje). Injetada pela mesma razão das outras: o turno fala com a
// porta agent.Voz, não com o adapter.
type FabricaVoz func(chave string) agent.Voz

// Deps são os serviços de domínio que os handlers usam.
type Deps struct {
	Acesso      *acesso.Servico
	Contas      *conta.Servico
	Conversas   *conversa.Servico
	Credenciais *credencial.Servico
	// ChavesAPI gerencia as chaves de API. Nulo fora do schema de produção.
	ChavesAPI *chaveapi.Servico
	NovoKommo FabricaKommo
	// NovoLLM monta o modelo de linguagem da OpenAI de uma conta — e é sempre
	// ele que transcreve áudio, qualquer que seja o modelo da conta. Injetado
	// para o turno do agente falar com a porta, não com o adapter.
	NovoLLM FabricaLLM
	// CatalogoMCP monta a conexão com o servidor MCP do catálogo de produtos —
	// a ferramenta buscar_produtos do agente. Nulo quando o processo não a tem.
	CatalogoMCP FabricaMCP
	// NovoVoz monta o sintetizador da resposta em áudio. Nulo quando o
	// processo não fala (worker) — o turno cai em texto e diz o motivo.
	NovoVoz FabricaVoz
	// ChaveElevenLabsPlataforma é a chave de TTS da agência (ELEVENLABS_API_KEY),
	// usada por toda conta que não tem a sua. Vazia: sem chave própria, sem áudio.
	ChaveElevenLabsPlataforma string
	// NovoLLMDeepSeek monta o LLM das contas cujo modelo é da DeepSeek. Nulo
	// quando o processo não a tem — a conta DeepSeek fica sem IA ali e o log
	// diz o motivo.
	NovoLLMDeepSeek FabricaLLM
	// ChaveDeepSeekPlataforma é a chave da agência na DeepSeek
	// (DEEPSEEK_API_KEY), fallback de toda conta DeepSeek sem a sua.
	ChaveDeepSeekPlataforma string
	// NovoLLMHermes monta o LLM dos modelos do Hermes. Nulo: a instalação não
	// tem o Hermes (HERMES_BASE_URL vazio).
	NovoLLMHermes FabricaLLM
	// ChaveHermesPlataforma é a chave virtual do LiteLLM da instalação
	// (HERMES_API_KEY), fallback de toda conta sem a sua.
	ChaveHermesPlataforma string
	// ModeloRapidoHermes é o modelo das tarefas internas (resumo, intenção) de
	// quem está no Hermes (HERMES_MODELO_RAPIDO). Vazio: o do agente.
	ModeloRapidoHermes string
	// GeradorHermes cria as chaves virtuais das contas no LiteLLM
	// (HERMES_CHAVE_ADMIN). Nulo: sem geração automática.
	GeradorHermes agent.GeradorDeChaves
	// Eventos é o hub de tempo real do painel. Nulo no tick e na varredura —
	// as publicações de lá viram no-op (ver publicarEvento).
	Eventos *sse.Hub
	// WhatsApp é o canal de mensagens (uazapi hoje; a API oficial entra como
	// segunda implementação sem tocar nos handlers).
	WhatsApp conversation.WhatsAppProvider
	// Instagram é o Direct pela API oficial. Nulo: a instalação não conecta
	// Instagram, e as rotas dizem isso em vez de quebrar.
	Instagram conversation.InstagramProvider
	// Integracoes são os serviços de integração desta instalação (Mercado
	// Livre, …). Nulo vale como nenhum — a página diz isso.
	Integracoes *integracao.Registro
	// Midia guarda os arquivos dos produtos. Nulo quando a instalação não tem
	// bucket configurado — e aí o upload responde dizendo isso, em vez de a
	// tela quebrar.
	Midia conversation.Armazenamento
	Pool  *pgxpool.Pool
	// PublicURL é a base pública da API (PUBLIC_API_URL), usada para montar a
	// URL de webhook que o Kommo deve chamar.
	PublicURL string
	// ChaveOpenAIPlataforma é a chave da agência, usada por toda conta que não
	// tem a sua. Vazia mantém o comportamento antigo — sem chave própria, sem
	// IA. Ver chaveOpenAI.
	ChaveOpenAIPlataforma string
	// OpenAIBaseURL é a MESMA base que a fábrica NovoLLM recebe
	// (OPENAI_BASE_URL). Vazia cai no endpoint público, como em NovoOpenAI.
	// Existe porque o playground, os jobs de IA e o classificador de intenções
	// falam chat/completions direto (chamarChatOpenAI), sem passar pelo
	// adapter — e um gateway configurado tem que valer para o processo INTEIRO,
	// não só para o turno do agente.
	OpenAIBaseURL string
	// CookieSeguro liga o atributo Secure do cookie de refresh — verdadeiro em
	// produção (HTTPS), falso em desenvolvimento (localhost sem TLS).
	CookieSeguro bool
	Log          *slog.Logger
}

func NovoServidor(d Deps) *Servidor {
	return &Servidor{
		acesso:            d.Acesso,
		contas:            d.Contas,
		conversas:         d.Conversas,
		credenciais:       d.Credenciais,
		chaves:            d.ChavesAPI,
		novoKommo:         d.NovoKommo,
		novoLLM:           d.NovoLLM,
		novoMCP:           d.CatalogoMCP,
		novoVoz:           d.NovoVoz,
		eventos:           d.Eventos,
		whatsapp:          d.WhatsApp,
		instagram:         d.Instagram,
		integracoes:       d.Integracoes,
		midia:             d.Midia,
		pool:              d.Pool,
		publicURL:         d.PublicURL,
		chaveDaPlataforma: d.ChaveOpenAIPlataforma,
		openaiBaseURL:     d.OpenAIBaseURL,

		chaveElevenLabsDaPlataforma: d.ChaveElevenLabsPlataforma,
		novoLLMDeepSeek:             d.NovoLLMDeepSeek,
		chaveDeepSeekDaPlataforma:   d.ChaveDeepSeekPlataforma,
		novoLLMHermes:               d.NovoLLMHermes,
		chaveHermesDaPlataforma:     d.ChaveHermesPlataforma,
		modeloRapidoHermes:          d.ModeloRapidoHermes,
		geradorHermes:               d.GeradorHermes,
		cookieSeguro:                d.CookieSeguro,
		log:                         d.Log,
	}
}

// q devolve as queries do schema de produção sobre o pool.
//
// É o atalho que os handlers de leitura usam para falar com as 29 tabelas do v1
// sem cada um carregar seu próprio repositório. A autorização de acesso à conta
// continua sendo feita por s.autorizarConta antes de qualquer consulta.
func (s *Servidor) q() *dbv1.Queries { return dbv1.New(s.pool) }

// autorizarConta confere que o usuário do contexto enxerga a conta.
// Devolve as claims e, em caso de negativa, o erro HTTP pronto (404, para não
// vazar a existência da conta).
func (s *Servidor) autorizarConta(ctx context.Context, contaID uuid.UUID) (*authClaims, error) {
	claims, err := exigirClaims(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.conversas.AutorizarLeitura(ctx, claims.UserID, contaID); err != nil {
		return nil, erroDeConversa(err)
	}
	return claims, nil
}

var _ gen.StrictServerInterface = (*Servidor)(nil)
