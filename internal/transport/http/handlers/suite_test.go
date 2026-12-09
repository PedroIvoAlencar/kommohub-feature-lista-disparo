package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/armazenamento"
	"github.com/agenciabs7/kommohub/internal/adapter/elevenlabs"
	"github.com/agenciabs7/kommohub/internal/adapter/instagram"
	adapterintegracao "github.com/agenciabs7/kommohub/internal/adapter/integracao"
	"github.com/agenciabs7/kommohub/internal/adapter/kommo"
	"github.com/agenciabs7/kommohub/internal/adapter/llm"
	"github.com/agenciabs7/kommohub/internal/adapter/mcp"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/chaveapi"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/domain/conversa"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// A suíte que um teste de integração ou de aceitação recebe pronta: banco real
// com o schema de produção, um *Servidor montado com os ADAPTERS REAIS, e uma
// conta já semeada.
//
// Existe por duas razões concretas.
//
// A primeira é que a alternativa — cada teste repetindo o preâmbulo de env var,
// pool, seed e a lista de DELETE — foi copiada 21 vezes, e é onde a tabela
// esquecida no cleanup deixa lixo que faz o teste SEGUINTE passar por engano.
//
// A segunda é que montar o Servidor com os adapters de verdade, apontados para
// servidores que falam o protocolo do provedor, é o que permite afirmar o que
// SAIU do processo. Ver servidores_de_teste_test.go.

// ---------------------------------------------------------------- o banco

var (
	umaVezBanco sync.Once
	poolDaSuite *pgxpool.Pool
	erroDoBanco error
)

// bancoDeTeste devolve um pool com o schema de produção — um por binário de
// teste, não por função.
//
// A ordem de resolução existe para que NUNCA haja um caminho em que a falta de
// banco vire pulo silencioso: foi assim que 21 testes ficaram verdes no CI sem
// exercitar nada. Sem -short e sem banco, o teste MORRE em vez de pular.
func bancoDeTeste(t *testing.T) *pgxpool.Pool {
	t.Helper()

	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		if testing.Short() {
			t.Skip("teste de banco: rode sem -short, ou defina VARREDURA_TEST_DB")
		}
		t.Fatal("teste de banco sem VARREDURA_TEST_DB definida.\n" +
			"  defina a variável (o CI a define no job Go), ou rode com -short para pular de propósito.\n" +
			"  pular em silêncio é o que deixou 21 testes decorativos por meses.")
	}

	umaVezBanco.Do(func() {
		poolDaSuite, erroDoBanco = pgxpool.New(context.Background(), url)
	})
	if erroDoBanco != nil {
		t.Fatalf("conectando no banco de teste: %v", erroDoBanco)
	}
	return poolDaSuite
}

// tabelasPorConta é a ordem de limpeza — filhas antes das mães.
//
// Vive aqui, e não espalhada em cada teste, porque a lista cresce a cada tabela
// nova e o teste que esquece uma deixa lixo. TestLimpezaCobreTodaTabelaDeConta
// é o guarda: o catálogo do Postgres é a fonte da verdade, não esta lista.
var tabelasPorConta = []string{
	"automation_dispatches", "automation_runs", "automation_rules",
	"followup_enrollments", "followup_cadences",
	"envios_automaticos", "ritmo_dos_numeros", "imported_leads", "lead_import_rows", "lead_imports",
	"movimentos_de_etapa", "summaries", "messages", "integracao_threads", "conversations", "instagram_contas", "integracao_contas", "integracoes_ativas",
	"notifications", "notification_prefs",
	"custom_field_values", "custom_fields",
	"maquina_etapas", "pipeline_stages", "pipelines", "tags",
	"agent_prompt_versions", "agent_actions", "ai_agents",
	"products", "digest_recipients", "digest_config", "assignment_config",
	"blueprints", "sync_operations", "webhook_events", "audit_log",
	"credentials", "whatsapp_instances", "chaves_api",
	"account_members", "accounts",
}

// filhasSemConta são as tabelas que NÃO têm account_id: elas penduram na
// conversa, na cadência ou na instância. Limpam ANTES de tabelasPorConta, pelo
// pai, porque apagar o pai primeiro deixa a filha órfã onde não há cascade.
//
// Ficam separadas em vez de na lista de cima porque um DELETE ... WHERE
// account_id nelas é erro de coluna, não limpeza — foi o que o guarda apontou.
var filhasSemConta = []string{
	`DELETE FROM agent_turn_claims WHERE conversation_id IN (SELECT id FROM conversations WHERE account_id=$1)`,
	`DELETE FROM conversation_instances WHERE conversation_id IN (SELECT id FROM conversations WHERE account_id=$1)`,
	`DELETE FROM followup_steps WHERE cadence_id IN (SELECT id FROM followup_cadences WHERE account_id=$1)`,
	`DELETE FROM whatsapp_instance_settings WHERE instance_id IN (SELECT id FROM whatsapp_instances WHERE account_id=$1)`,
}

// ---------------------------------------------------------------- a suíte

type suite struct {
	T   *testing.T
	DB  *pgxpool.Pool
	Srv *Servidor

	ContaID   uuid.UUID
	UsuarioID uuid.UUID

	// Os gravadores dos provedores: o teste afirma sobre a requisição que saiu.
	WhatsApp  *gravadorDeChamadas
	Instagram *gravadorDeChamadas
	OpenAI    *gravadorDeChamadas
	DeepSeek  *gravadorDeChamadas
	Hermes    *gravadorDeChamadas
	Voz       *gravadorDeChamadas
	Kommo     *gravadorDeChamadas
	MCP       *gravadorDeChamadas

	// S3 é o bucket falso de comMidia(): o teste afirma sobre o que ficou lá.
	S3 *s3Falso

	// Integracao é o serviço de integração falso de comIntegracao().
	Integracao *integracaoFalsa

	// Creds são as credenciais da conta, em memória: o teste grava ou apaga a
	// chave de um provedor para montar o cenário que quer.
	Creds *credenciaisEmMemoria

	// Preenchidos por comHTTP(): a pilha de produção atrás de httptest.
	HTTP  *httptest.Server
	Token string

	// Log é o que o servidor logou. Linha de log é saída do produto — é o que
	// o operador filtra no CloudWatch —, e o teste afirma sobre ela como
	// afirma sobre a requisição que saiu.
	Log *registroDeLog
}

// registroDeLog guarda o log do servidor da suíte. O mutex é porque turno,
// envio e webhook logam de goroutines diferentes.
type registroDeLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *registroDeLog) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(p)
}

// Linhas devolve as linhas do log que contêm o trecho.
func (r *registroDeLog) Linhas(trecho string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, l := range strings.Split(r.buf.String(), "\n") {
		if strings.Contains(l, trecho) {
			out = append(out, l)
		}
	}
	return out
}

type configSuite struct {
	comWhatsApp  bool
	comInstagram bool
	respostasIA  []string
	comIA        bool
	comVoz       bool
	vozQueFalha  bool
	comMidia     bool
	comHTTP      bool
	cenarioKommo *cenarioKommo

	comDeepSeek       bool
	respostasDeepSeek []string
	comHermes         bool
	respostasHermes   []string
	comGeradorHermes  bool
	catalogoMCP       *string
	catalogoTipado    bool
	catalogoForaDoAr  bool
	comIntegracao     bool
	// catalogoDaIntegracao: o serviço de integração falso serve um catálogo
	// MCP (os anúncios) com este resultado de busca.
	catalogoDaIntegracao *string
}

type opcaoSuite func(*configSuite)

// comWhatsApp liga o adapter uazapi REAL contra um servidor de teste, e semeia
// a credencial da conta apontando para ele.
func comWhatsApp() opcaoSuite { return func(c *configSuite) { c.comWhatsApp = true } }

// comInstagram liga o adapter do Instagram REAL contra o Instagram falso, e dá
// à instalação uma URL pública — é dela que saem a URL de retorno do OAuth e a
// do webhook. O app da Meta da conta NÃO vem semeado: conectar é um dos
// cenários testados.
func comInstagram() opcaoSuite { return func(c *configSuite) { c.comInstagram = true } }

// comIA liga o adapter da OpenAI REAL contra um servidor que responde no
// formato de chat/completions, consumindo as respostas em ordem.
func comIA(respostas ...string) opcaoSuite {
	return func(c *configSuite) { c.comIA = true; c.respostasIA = respostas }
}

// comDeepSeek liga o adapter da DeepSeek REAL contra um servidor que fala — e
// recusa — como a DeepSeek. A chave da conta não é semeada aqui: quem decide
// se a conta tem chave própria ou usa a da plataforma é o teste.
func comDeepSeek(respostas ...string) opcaoSuite {
	return func(c *configSuite) { c.comDeepSeek = true; c.respostasDeepSeek = respostas }
}

// comHermes liga o adapter do Hermes REAL contra um LiteLLM falso, que recusa
// o que o LiteLLM sem drop_params recusaria. A instalação passa a ter o
// Hermes; a conta não ganha chave nem integração ligada — isso é do teste.
func comHermes(respostas ...string) opcaoSuite {
	return func(c *configSuite) { c.comHermes = true; c.respostasHermes = respostas }
}

// comGeradorHermes dá à instalação a chave de administrador do LiteLLM: cada
// conta que liga o Hermes ganha a chave dela, gerada pelo KommoHub.
func comGeradorHermes() opcaoSuite {
	return func(c *configSuite) { c.comGeradorHermes = true }
}

// comCatalogoMCP conecta à conta um catálogo MCP que devolve sempre o mesmo
// resultado de busca, pelo cliente mcp.New de produção.
func comCatalogoMCP(resultado string) opcaoSuite {
	return func(c *configSuite) { c.catalogoMCP = &resultado }
}

// comCatalogoTipado conecta um catálogo no formato do servidor real da
// Sonhar: busca com filtros tipados e consulta de detalhe.
func comCatalogoTipado(resultado string) opcaoSuite {
	return func(c *configSuite) { c.catalogoMCP = &resultado; c.catalogoTipado = true }
}

// comCatalogoDaIntegracao liga o serviço de integração falso com um catálogo
// MCP — o dos anúncios — que devolve sempre o mesmo resultado. A conta NÃO
// ganha catálogo próprio: o que o teste liga é o interruptor da integração.
func comCatalogoDaIntegracao(resultado string) opcaoSuite {
	return func(c *configSuite) { c.comIntegracao = true; c.catalogoDaIntegracao = &resultado }
}

// comCatalogoForaDoAr conecta um catálogo cujo servidor responde 503 a tudo.
func comCatalogoForaDoAr() opcaoSuite {
	return func(c *configSuite) { vazio := ""; c.catalogoMCP = &vazio; c.catalogoForaDoAr = true }
}

// comVoz liga o adapter da ElevenLabs REAL contra um servidor que fala o
// protocolo de TTS, com o dublê de storage servindo de bucket.
func comVoz() opcaoSuite {
	return func(c *configSuite) { c.comVoz = true }
}

// comMidia liga o armazenamento de PRODUÇÃO (armazenamento.S3) contra um S3
// falso — o bucket de anexos e áudios das conversas.
func comMidia() opcaoSuite {
	return func(c *configSuite) { c.comMidia = true }
}

// comVozQueFalha é o mesmo arranjo com o servidor respondendo 500 — o caminho
// em que a síntese quebra e o lead PRECISA receber o texto.
func comVozQueFalha() opcaoSuite {
	return func(c *configSuite) { c.comVoz = true; c.vozQueFalha = true }
}

// novaSuite monta tudo e registra a limpeza.
//
// O padrão é conta SOLO — sem Kommo, sem WhatsApp. É a configuração em que o
// bug do atribuir_responsavel morreu e em que quase nenhum teste rodava, e
// deixá-la como padrão faz o caminho menos coberto ser o mais exercitado.
func novaSuite(t *testing.T, opcoes ...opcaoSuite) *suite {
	t.Helper()

	var cfg configSuite
	for _, o := range opcoes {
		o(&cfg)
	}

	db := bancoDeTeste(t)
	contaID := uuid.New()
	ctx := context.Background()

	t.Cleanup(func() {
		for _, sql := range filhasSemConta {
			if _, err := db.Exec(ctx, sql, contaID); err != nil {
				t.Logf("limpeza de filha falhou: %v", err)
			}
		}
		for _, tabela := range tabelasPorConta {
			coluna := "account_id"
			if tabela == "accounts" {
				coluna = "id"
			}
			if _, err := db.Exec(ctx, "DELETE FROM "+tabela+" WHERE "+coluna+"=$1", contaID); err != nil {
				// Erro de limpeza NÃO é silenciado: lixo entre testes faz o
				// próximo passar ou falhar por engano, e descobrir isso custa
				// mais do que o barulho aqui.
				t.Logf("limpeza de %s falhou: %v", tabela, err)
			}
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Conta da Suite','')`, contaID)

	s := &suite{T: t, DB: db, ContaID: contaID, Log: &registroDeLog{}}
	deps := Deps{
		Pool: db,
		Log:  slog.New(slog.NewTextHandler(s.Log, nil)),
	}

	// As credenciais vêm de um repositório em memória com abridor identidade.
	// Montar cripto de verdade exigiria SECRETS_KEY_V1 no ambiente de teste e
	// não provaria nada sobre automação — o que importa aqui é que o serviço
	// devolva credenciais válidas para o adapter usar.
	creds := &credenciaisEmMemoria{valores: map[credencial.Tipo]string{}}
	deps.Credenciais = credencial.NovoServico(creds, abridorIdentidade{})
	s.Creds = creds

	if cfg.comWhatsApp {
		conn, grav := servidorUazapi(t)
		s.WhatsApp = grav
		deps.WhatsApp = uazapi.New(deps.Log) // o adapter de PRODUÇÃO
		creds.valores[credencial.TipoUazapiURL] = conn.URLServidor
		creds.valores[credencial.TipoUazapiToken] = conn.AdminToken
		creds.valores[credencial.TipoUazapiInstance] = conn.InstanceToken
	}

	if cfg.comInstagram {
		base, grav := servidorInstagram(t)
		s.Instagram = grav
		deps.Instagram = instagram.New(deps.Log, instagram.ComBase(base)) // o adapter de PRODUÇÃO
		deps.PublicURL = "https://painel.teste/api"
	}

	if cfg.comIA {
		base, grav := servidorOpenAI(t, cfg.respostasIA...)
		s.OpenAI = grav
		creds.valores[credencial.TipoOpenAIKey] = "sk-de-teste"
		deps.NovoLLM = func(chave string) agent.LLM { return llm.NovoOpenAI(chave, base) } // adapter de PRODUÇÃO
		deps.OpenAIBaseURL = base                                                          // e o caminho chat direto (intenção, jobs de IA) fala com o MESMO servidor
	}

	if cfg.comDeepSeek {
		base, grav := servidorDeepSeek(t, cfg.respostasDeepSeek...)
		s.DeepSeek = grav
		deps.NovoLLMDeepSeek = func(chave string) agent.LLM { return llm.NovoDeepSeek(chave, base) } // adapter de PRODUÇÃO
	}

	if cfg.comHermes {
		base, grav := servidorHermes(t, cfg.respostasHermes...)
		s.Hermes = grav
		deps.NovoLLMHermes = func(chave string) agent.LLM { return llm.NovoHermes(chave, base) } // adapter de PRODUÇÃO
		if cfg.comGeradorHermes {
			deps.GeradorHermes = llm.NovoGeradorHermes(base, chaveAdminHermesDeTeste) // adapter de PRODUÇÃO
		}
	}

	if cfg.catalogoMCP != nil {
		ferramentas := ferramentasDoCatalogoDeTexto
		if cfg.catalogoTipado {
			ferramentas = ferramentasDoCatalogoTipado
		}
		base, grav := servidorMCPCom(t, ferramentas, *cfg.catalogoMCP, cfg.catalogoForaDoAr)
		s.MCP = grav
		creds.valores[credencial.TipoMCPProdutosURL] = base
		creds.valores[credencial.TipoMCPProdutosToken] = "token-mcp-de-teste"
		deps.CatalogoMCP = mcp.New(deps.Log) // o cliente de PRODUÇÃO
	}

	if cfg.comVoz {
		base, grav := servidorElevenLabs(t)
		if cfg.vozQueFalha {
			base, grav = servidorElevenLabsQueFalha(t)
		}
		s.Voz = grav
		creds.valores[credencial.TipoElevenLabsKey] = "el-de-teste"
		deps.NovoVoz = func(chave string) agent.Voz { return elevenlabs.NovoCliente(chave, base) } // adapter de PRODUÇÃO
		deps.Midia = &armazenamentoFalso{}
	}

	if cfg.comMidia {
		f := servidorS3(t)
		midia, err := armazenamento.Novo(context.Background(), bucketDeTeste, armazenamento.ComEndpoint(f.URL)) // o adapter de PRODUÇÃO
		if err != nil {
			t.Fatalf("montando o armazenamento: %v", err)
		}
		deps.Midia = midia
		s.S3 = f
	}

	if cfg.comIntegracao {
		f := servidorIntegracao(t)
		s.Integracao = f
		reg := integracao.NovoRegistro()
		reg.Registrar(adapterintegracao.Novo("mercadolivre", f.URL, segredoDeTesteIntegracao), segredoDeTesteIntegracao) // o cliente de PRODUÇÃO
		deps.Integracoes = reg
		if cfg.catalogoDaIntegracao != nil {
			base, grav := servidorMCPCom(t, ferramentasDoCatalogoDeTexto, *cfg.catalogoDaIntegracao, false)
			s.MCP = grav
			f.servirCatalogo(t, base)
			deps.CatalogoMCP = mcp.New(deps.Log) // o cliente de PRODUÇÃO
		}
	}

	if cfg.cenarioKommo != nil {
		base, grav := servidorKommo(t, *cfg.cenarioKommo)
		s.Kommo = grav
		// O subdomínio e o token são o que clienteKommo exige para montar o
		// cliente; a base aponta o cliente de PRODUÇÃO para o servidor de teste.
		creds.subdominio = "contaID-de-teste"
		creds.valores[credencial.TipoKommoToken] = "token-kommo-de-teste"
		deps.NovoKommo = func(subdominio, token, contaID string) account.KommoClient {
			return kommo.New(subdominio, token, nil, contaID, deps.Log, kommo.ComBase(base+"/api/v4"))
		}
		// O caminho com Kommo pressupõe contaID com subdomínio gravado — é o que
		// separa "solo" de "com CRM" no banco.
		mustExec(t, db, `UPDATE accounts SET subdomain='contaID-de-teste' WHERE id=$1`, contaID)
	}

	if cfg.comHTTP {
		// A MESMA fiação do cmd/api, sobre o mesmo pool: repositórios reais,
		// serviços reais, router real. O que muda é só o endereço.
		sealer, err := crypto.NewSealer(bytes.Repeat([]byte{7}, 32))
		if err != nil {
			t.Fatalf("montando o sealer de teste: %v", err)
		}
		issuer := auth.NewIssuer("segredo-de-teste-nao-use-fora-daqui", 15*time.Minute, time.Hour)
		repoContas := postgres.NovoContaRepoV1(db)
		servicoContas := conta.NovoServico(repoContas, postgres.NovoCofre(sealer), kommo.NovoTestador(nil, deps.Log))
		servicoConversas := conversa.NovoServico(postgres.NovoConversaRepoV1(db), servicoContas)
		deps.Contas = servicoContas
		deps.Conversas = servicoConversas
		servicoChaves := chaveapi.NovoServico(postgres.NovoChaveAPIRepoV1(db))
		deps.ChavesAPI = servicoChaves

		// O admin da contaID, com o papel gravado onde a autorização olha.
		usuario := uuid.New()
		s.UsuarioID = usuario
		mustExec(t, db, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Admin da Suite','x')`,
			usuario, "admin-"+usuario.String()[:8]+"@suite.teste")
		mustExec(t, db, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'admin')`, contaID, usuario)
		t.Cleanup(func() {
			_, _ = db.Exec(ctx, `DELETE FROM users WHERE id=$1`, usuario)
		})

		token, err := issuer.IssueAccess(usuario, uuid.Nil, "admin@suite.teste", false)
		if err != nil {
			t.Fatalf("emitindo o token de teste: %v", err)
		}
		s.Token = token

		s.Srv = NovoServidor(deps)
		roteador := transport.NewRouter(transport.Deps{
			Cfg:    &config.Config{CORSOrigins: []string{"*"}, WebhookSecret: ""},
			Log:    deps.Log,
			DB:     db,
			Issuer: issuer,
			API:    s.Srv,

			AutenticarChave: AutenticadorDeChave(servicoChaves),
		})
		s.HTTP = httptest.NewServer(roteador)
		t.Cleanup(s.HTTP.Close)
		return s
	}

	s.Srv = NovoServidor(deps)
	return s
}

// ---------------------------------------------------------------- credenciais

// credenciaisEmMemoria implementa credencial.Repositorio sem banco nem cifra.
//
// Não é dublê de regra de negócio: é o armário onde os segredos ficam. O que se
// quer testar é a automação usando a credencial, não o AES.
type credenciaisEmMemoria struct {
	mu         sync.Mutex
	valores    map[credencial.Tipo]string
	subdominio string
}

func (c *credenciaisEmMemoria) BuscarCifrada(_ context.Context, _ uuid.UUID, tipo credencial.Tipo) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.valores[tipo]
	if !ok {
		return "", credencial.ErrNaoConfigurada
	}
	return v, nil
}

func (c *credenciaisEmMemoria) Subdominio(context.Context, uuid.UUID) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.subdominio, nil
}

func (c *credenciaisEmMemoria) Guardar(_ context.Context, _ uuid.UUID, tipo credencial.Tipo, ref string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.valores[tipo] = ref
	return nil
}

func (c *credenciaisEmMemoria) Remover(_ context.Context, _ uuid.UUID, tipo credencial.Tipo) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.valores, tipo)
	return nil
}

// abridorIdentidade guarda em claro. O valor "cifrado" é o próprio valor.
type abridorIdentidade struct{}

func (abridorIdentidade) Abrir(ref string) (string, error)   { return ref, nil }
func (abridorIdentidade) Selar(claro string) (string, error) { return claro, nil }

// ---------------------------------------------------------------- Kommo e HTTP

// comKommo liga o cliente kommo.New de PRODUÇÃO contra um servidor que fala o
// protocolo do CRM, e semeia o subdomínio + token que clienteKommo exige.
func comKommo(cenario cenarioKommo) opcaoSuite {
	return func(c *configSuite) { c.cenarioKommo = &cenario }
}

// comIntegracao liga o serviço de integração do Mercado Livre — um servidor
// que fala o protocolo e exige a assinatura — pelo cliente de PRODUÇÃO.
func comIntegracao() opcaoSuite { return func(c *configSuite) { c.comIntegracao = true } }

// comHTTP sobe a pilha inteira de produção — router, CORS, middleware de
// autenticação com JWT de verdade — e emite um token de admin da conta.
//
// É a camada de aceitação: o teste fala com a API pelo MESMO caminho que o
// painel, incluindo binding do contrato e formatação de erro. Um teste que
// chama o método do Servidor direto não vê nada disso.
func comHTTP() opcaoSuite { return func(c *configSuite) { c.comHTTP = true } }

// fazerJSON manda uma requisição autenticada para a API da suíte e devolve o
// status e o corpo. O corpo de envio é serializado como o painel serializaria.
func (s *suite) fazerJSON(metodo, caminho string, corpo any) (int, []byte) {
	s.T.Helper()
	if s.HTTP == nil {
		s.T.Fatal("a suíte não subiu HTTP; monte com novaSuite(t, comHTTP())")
	}
	var leitor io.Reader
	if corpo != nil {
		b, err := json.Marshal(corpo)
		if err != nil {
			s.T.Fatalf("serializando o corpo: %v", err)
		}
		leitor = bytes.NewReader(b)
	}
	req, err := http.NewRequest(metodo, s.HTTP.URL+caminho, leitor)
	if err != nil {
		s.T.Fatalf("montando %s %s: %v", metodo, caminho, err)
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.T.Fatalf("chamando %s %s: %v", metodo, caminho, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		s.T.Fatalf("lendo a resposta de %s %s: %v", metodo, caminho, err)
	}
	return resp.StatusCode, b
}

// fazerMultipart envia um arquivo no campo "file" — o formato do upload de
// planilha e de mídia. Mesma pilha de produção, mesmo token.
func (s *suite) fazerMultipart(caminho, nomeArquivo string, conteudo []byte) (int, []byte) {
	s.T.Helper()
	if s.HTTP == nil {
		s.T.Fatal("a suíte não subiu HTTP; monte com novaSuite(t, comHTTP())")
	}
	var corpo bytes.Buffer
	w := multipart.NewWriter(&corpo)
	parte, err := w.CreateFormFile("file", nomeArquivo)
	if err != nil {
		s.T.Fatalf("montando o multipart: %v", err)
	}
	if _, err := parte.Write(conteudo); err != nil {
		s.T.Fatalf("escrevendo o arquivo: %v", err)
	}
	if err := w.Close(); err != nil {
		s.T.Fatalf("fechando o multipart: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, s.HTTP.URL+caminho, &corpo)
	if err != nil {
		s.T.Fatalf("montando POST %s: %v", caminho, err)
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.T.Fatalf("chamando POST %s: %v", caminho, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		s.T.Fatalf("lendo a resposta de POST %s: %v", caminho, err)
	}
	return resp.StatusCode, b
}
