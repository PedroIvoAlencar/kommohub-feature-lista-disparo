// Package config carrega a configuração do processo a partir do ambiente.
//
// Toda configuração entra por variável de ambiente — não há arquivo de config.
// Em desenvolvimento o docker-compose injeta o .env; em produção os valores
// vêm da task definition do ECS e os segredos do Secrets Manager.
package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config é a configuração completa, compartilhada pelos binários api e worker.
// Cada binário usa o subconjunto que lhe interessa.
type Config struct {
	Env      string `env:"APP_ENV"   envDefault:"development"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`
	HTTPAddr string `env:"HTTP_ADDR" envDefault:":8080"`

	// DatabaseURL conecta como o role da aplicação (kommohub_app), que não tem
	// BYPASSRLS e não é dono de nenhuma tabela. É o que faz o Row-Level Security
	// valer: conectar como dono faria o Postgres ignorar todas as policies em
	// silêncio, e o isolamento entre clientes viraria decoração.
	DatabaseURL string `env:"DATABASE_URL,required"`

	// MigrationsURL conecta como o dono das tabelas. Só o binário migrate usa.
	// Vazio significa "use a DatabaseURL", o que só serve para teste.
	MigrationsURL string `env:"MIGRATIONS_URL"`

	// RedisAddr vazio desliga o Redis. Produção hoje roda sem ele (STORE=postgres),
	// e replicar o sistema não exige Redis — quem exige são as melhorias: filas
	// com retry, debounce por época, locks, rate limit e o fanout do SSE.
	RedisAddr string `env:"REDIS_ADDR"`
	RedisDB   int    `env:"REDIS_DB" envDefault:"0"`

	// SchemaBanco escolhe contra qual schema a aplicação fala.
	//   producao — as 29 tabelas que já existem (replicação)
	//   alvo     — o schema das migrations da v2 (desenvolvimento)
	// Ver docs/decisoes.md, decisão 8.
	SchemaBanco string `env:"SCHEMA_BANCO" envDefault:"alvo"`

	JWTSecret     string        `env:"JWT_SECRET,required"`
	JWTAccessTTL  time.Duration `env:"JWT_ACCESS_TTL"  envDefault:"15m"`
	JWTRefreshTTL time.Duration `env:"JWT_REFRESH_TTL" envDefault:"168h"`

	// SecretsKeyV1 é a chave que abre os segredos do sistema em produção (token
	// do Kommo, chave OpenAI, uazapi). É uma chave AES-256 em hex (64 caracteres).
	// Distinta da MasterKey, que é o esquema novo — os dois convivem enquanto a
	// v2 fala com o banco do v1. Vazia desliga a leitura de credenciais do Kommo.
	SecretsKeyV1 string `env:"SECRETS_KEY_V1"`

	// MasterKey é a chave de 32 bytes em base64 que abre os segredos de tenant.
	// Em produção ela é a data key entregue pelo KMS; em desenvolvimento é fixa
	// para que o ambiente local funcione sem AWS.
	MasterKey string `env:"MASTER_KEY,required"`

	// PublicAPIURL monta as URLs de webhook que o painel mostra para o usuário
	// copiar e colar no Kommo e no servidor de WhatsApp.
	PublicAPIURL string `env:"PUBLIC_API_URL" envDefault:"http://localhost:8080"`

	// MidiaBucket é o bucket S3 PRIVADO onde a mídia dos produtos é guardada.
	// Vazio desliga o upload: a tela diz que não há armazenamento configurado,
	// e o cadastro por URL externa continua funcionando.
	MidiaBucket string   `env:"MIDIA_BUCKET"`
	CORSOrigins []string `env:"CORS_ORIGINS"   envSeparator:","`

	// WebhookSecret assina os webhooks de entrada (X-KommoHub-Signature,
	// HMAC-SHA256 do corpo bruto) com replay protection por timestamp. Vazio
	// desliga a validação — só aceitável em desenvolvimento; em produção o
	// remetente (proxy de borda ou o v1 durante o cutover) assina com ele.
	WebhookSecret string `env:"WEBHOOK_SECRET"`

	// OpenAIAPIKey é a chave da PLATAFORMA: a conta que não tem a sua usa esta,
	// e o consumo entra na fatura da agência. Vazia é o padrão e mantém a regra
	// antiga — sem chave própria, sem IA. É o que o contrato chama de
	// CredentialSource "global".
	OpenAIAPIKey  string `env:"OPENAI_API_KEY"`
	OpenAIBaseURL string `env:"OPENAI_BASE_URL" envDefault:"https://api.openai.com/v1"`

	// ElevenLabsAPIKey segue o arranjo da OpenAI: é a chave de TTS da
	// PLATAFORMA, fallback de toda conta sem a sua. Vazia = sem chave própria,
	// sem resposta em áudio (o turno cai em texto e diz o motivo).
	ElevenLabsAPIKey  string `env:"ELEVENLABS_API_KEY"`
	ElevenLabsBaseURL string `env:"ELEVENLABS_BASE_URL" envDefault:"https://api.elevenlabs.io/v1"`

	// DeepSeekAPIKey segue o arranjo da OpenAI: é a chave da PLATAFORMA, usada
	// por toda conta que escolheu um modelo DeepSeek e não tem a sua. Vazia =
	// conta DeepSeek sem chave própria fica sem IA (e o painel não deixa
	// escolher o modelo sem uma chave que resolva).
	DeepSeekAPIKey  string `env:"DEEPSEEK_API_KEY"`
	DeepSeekBaseURL string `env:"DEEPSEEK_BASE_URL" envDefault:"https://api.deepseek.com"`

	// HermesBaseURL é o LiteLLM com os modelos da própria ZielHub (o Hermes da
	// página de integrações), no formato da OpenAI: "https://ia.zielhub.com/v1".
	// Vazio = instalação sem o Hermes (o card não aparece). HermesAPIKey é a
	// chave virtual da instalação, fallback de toda conta sem a sua, e
	// HermesModeloRapido o modelo das tarefas internas (resumo, intenção).
	HermesBaseURL      string `env:"HERMES_BASE_URL"`
	HermesAPIKey       string `env:"HERMES_API_KEY"`
	HermesModeloRapido string `env:"HERMES_MODELO_RAPIDO"`
	// HermesChaveAdmin é a chave de administrador do LiteLLM. Com ela, cada
	// conta que liga o Hermes ganha uma chave virtual só dela, gerada aqui —
	// ninguém cola chave nenhuma. Vazia, vale a chave da conta colada à mão ou
	// a da instalação.
	HermesChaveAdmin string `env:"HERMES_CHAVE_ADMIN"`

	// KommoBaseURL sobrescreve a URL do Kommo (normalmente derivada do subdomínio).
	// Vazio = comportamento normal; usado em staging e na varredura de simulação.
	KommoBaseURL string `env:"KOMMO_BASE_URL"`

	UazapiStubAddr string `env:"UAZAPI_STUB_ADDR" envDefault:":8090"`

	// APIInternalURL é como o stub alcança a API. Dentro do compose os serviços
	// se enxergam pelo nome ("http://api:8080"); PUBLIC_API_URL não serve aqui
	// porque ela é o endereço que o USUÁRIO usa, e "localhost" dentro do
	// container do stub é o próprio stub.
	APIInternalURL string `env:"API_INTERNAL_URL"`

	// Integracoes são os serviços de integração desta instalação, cada um no
	// endereço INTERNO dele: "mercadolivre=http://integracao-mercadolivre:8081".
	// Vazio = instalação sem integrações (a página diz isso). O segredo que
	// assina a conversa com cada um vem de SEGREDO_INTEGRACAO_<SLUG>; sem ele,
	// a integração fica desligada — conversa sem assinatura não existe.
	Integracoes map[string]string `env:"INTEGRACOES" envSeparator:"," envKeyValSeparator:"="`
}

// SegredoDaIntegracao lê o segredo compartilhado com o serviço de uma
// integração. Fica fora da struct porque o nome da variável depende do slug.
func SegredoDaIntegracao(slug string) string {
	return os.Getenv("SEGREDO_INTEGRACAO_" + strings.ToUpper(slug))
}

// Load lê o ambiente e valida o que precisa ser válido antes do processo subir.
func Load() (*Config, error) {
	var c Config
	if err := env.Parse(&c); err != nil {
		return nil, fmt.Errorf("lendo configuração do ambiente: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) validate() error {
	key, err := base64.StdEncoding.DecodeString(c.MasterKey)
	if err != nil {
		return fmt.Errorf("MASTER_KEY não é base64 válido: %w", err)
	}
	if len(key) != 32 {
		return fmt.Errorf("MASTER_KEY precisa ter 32 bytes depois do base64, tem %d", len(key))
	}
	if c.IsProduction() && len(c.JWTSecret) < 32 {
		return fmt.Errorf("JWT_SECRET precisa de ao menos 32 caracteres em produção")
	}
	return nil
}

// MasterKeyBytes devolve a chave mestra já decodificada.
// Só é chamado depois de validate, então o erro aqui seria um bug.
func (c *Config) MasterKeyBytes() []byte {
	key, _ := base64.StdEncoding.DecodeString(c.MasterKey)
	return key
}

// MigrationsDSN devolve a conexão que o goose deve usar.
func (c *Config) MigrationsDSN() string {
	if c.MigrationsURL != "" {
		return c.MigrationsURL
	}
	return c.DatabaseURL
}

// APIInternalDSN é para onde o stub entrega os webhooks.
func (c *Config) APIInternalDSN() string {
	if c.APIInternalURL != "" {
		return c.APIInternalURL
	}
	return c.PublicAPIURL
}

// UsaRedis diz se esta instalação tem Redis disponível.
func (c *Config) UsaRedis() bool { return c.RedisAddr != "" }

// SchemaDeProducao diz se a aplicação fala com o banco do v1.
func (c *Config) SchemaDeProducao() bool { return c.SchemaBanco == "producao" }

func (c *Config) IsProduction() bool  { return c.Env == "production" }
func (c *Config) IsDevelopment() bool { return c.Env == "development" }
