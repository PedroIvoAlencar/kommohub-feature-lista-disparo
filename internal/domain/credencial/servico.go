// Package credencial resolve os segredos de integração de uma conta.
//
// Toda conta tem um token do Kommo, uma chave da OpenAI e os dados do uazapi,
// cifrados no banco. Este pacote os decifra sob demanda e entrega um cliente
// pronto — sem que o segredo em claro suba para a camada HTTP ou vaze em log.
package credencial

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// Tipo é o gênero de credencial. Espelha o CHECK da coluna credentials.kind.
type Tipo string

const (
	TipoKommoToken     Tipo = "kommo_token" //nolint:gosec // G101: é o valor de credentials.kind, não um segredo
	TipoOpenAIKey      Tipo = "openai_key"
	TipoUazapiURL      Tipo = "uazapi_url"
	TipoUazapiToken    Tipo = "uazapi_token"
	TipoUazapiInstance Tipo = "uazapi_instance"
	// O catálogo de produtos externo do agente: um servidor MCP por conta.
	// A URL também é cifrada — endereço de MCP hospedado às vezes carrega a
	// chave no próprio caminho.
	TipoMCPProdutosURL   Tipo = "mcp_produtos_url"
	TipoMCPProdutosToken Tipo = "mcp_produtos_token" //nolint:gosec // G101: idem, nome do tipo
	// A chave da ElevenLabs, para sintetizar a resposta do agente em nota de
	// voz. Por conta, com fallback na chave da plataforma — o arranjo da OpenAI.
	TipoElevenLabsKey Tipo = "elevenlabs_key"
	// A chave da DeepSeek, para a conta que escolheu um modelo deepseek-* no
	// agente. Mesmo arranjo: da conta, com fallback na chave da plataforma.
	TipoDeepSeekKey Tipo = "deepseek_key"
	// A chave virtual do LiteLLM do Hermes (os modelos da ZielHub), para a
	// conta que quer o próprio gasto medido à parte. Sem ela, vale a da
	// instalação.
	TipoHermesKey Tipo = "hermes_key"
	// O app da Meta do próprio cliente, para o Instagram Direct: o id e o
	// segredo do produto Instagram (OAuth), o segredo do app da Meta (há app
	// em que é ele que assina os webhooks) e o token que o cliente cola no
	// painel da Meta para ela confirmar o webhook.
	TipoInstagramAppID       Tipo = "instagram_app_id"
	TipoInstagramAppSecret   Tipo = "instagram_app_secret" //nolint:gosec // é o nome do tipo, não um segredo
	TipoMetaAppSecret        Tipo = "meta_app_secret"
	TipoInstagramVerifyToken Tipo = "instagram_verify_token" //nolint:gosec // é o nome do tipo, não um segredo
)

// Tipos lista todo gênero que o código sabe gravar. Existe para o teste que
// confere esta lista contra o CHECK do banco: tipo novo sem o CHECK alargado
// só aparece em produção, como 500 no primeiro "Salvar" da chave.
func Tipos() []Tipo {
	return []Tipo{
		TipoKommoToken, TipoOpenAIKey, TipoUazapiURL, TipoUazapiToken, TipoUazapiInstance,
		TipoMCPProdutosURL, TipoMCPProdutosToken, TipoElevenLabsKey, TipoDeepSeekKey, TipoHermesKey,
		TipoInstagramAppID, TipoInstagramAppSecret, TipoMetaAppSecret, TipoInstagramVerifyToken,
	}
}

// ErrNaoConfigurada indica que a conta não tem aquela credencial.
//
// Não é erro de sistema: uma conta só de WhatsApp não tem token do Kommo. Quem
// chama traduz para "conecte o Kommo desta conta", não para 500.
var ErrNaoConfigurada = errors.New("credencial não configurada para esta conta")

// Repositorio lê e grava os segredos cifrados.
type Repositorio interface {
	// BuscarCifrada devolve o secret_ref em hex, ou ErrNaoConfigurada.
	BuscarCifrada(ctx context.Context, contaID uuid.UUID, tipo Tipo) (string, error)
	// Subdominio devolve o subdomínio do Kommo da conta, para montar a URL da API.
	Subdominio(ctx context.Context, contaID uuid.UUID) (string, error)
	// Guardar grava (upsert) o secret_ref cifrado da credencial.
	Guardar(ctx context.Context, contaID uuid.UUID, tipo Tipo, secretRefHex string) error
	// Remover apaga a credencial. Ausente já é o estado desejado: não é erro.
	Remover(ctx context.Context, contaID uuid.UUID, tipo Tipo) error
}

// Abridor decifra e cifra um secret_ref. É a porta para crypto.AbridorV1.
type Abridor interface {
	Abrir(secretRefHex string) (string, error)
	Selar(claro string) (string, error)
}

// DadosKommo é o que uma conta precisa para falar com o CRM.
type DadosKommo struct {
	Subdominio string
	Token      string
}

// DadosUazapi é o que uma conta precisa para falar com o servidor de WhatsApp.
type DadosUazapi struct {
	URL           string
	AdminToken    string
	InstanceToken string
}

// DadosMCPProdutos é o que uma conta precisa para consultar o catálogo de
// produtos externo (servidor MCP). Token pode vir vazio — servidor aberto.
type DadosMCPProdutos struct {
	URL   string
	Token string
}

// Servico decifra credenciais.
type Servico struct {
	repo    Repositorio
	abridor Abridor
}

func NovoServico(repo Repositorio, abridor Abridor) *Servico {
	return &Servico{repo: repo, abridor: abridor}
}

// Kommo devolve o subdomínio e o token do Kommo da conta, já decifrado.
//
// O token em claro existe só no retorno desta função e no tempo de vida da
// chamada que o usa. Nunca é gravado, logado, nem devolvido ao navegador.
func (s *Servico) Kommo(ctx context.Context, contaID uuid.UUID) (DadosKommo, error) {
	sub, err := s.repo.Subdominio(ctx, contaID)
	if err != nil {
		return DadosKommo{}, err
	}
	if sub == "" {
		// Sem subdomínio, é conta só de WhatsApp: não há CRM para consultar.
		return DadosKommo{}, ErrNaoConfigurada
	}

	cifrado, err := s.repo.BuscarCifrada(ctx, contaID, TipoKommoToken)
	if errors.Is(err, ErrNaoConfigurada) {
		return DadosKommo{}, ErrNaoConfigurada
	}
	if err != nil {
		return DadosKommo{}, fmt.Errorf("lendo credencial do Kommo: %w", err)
	}

	token, err := s.abridor.Abrir(cifrado)
	if err != nil {
		// Falha ao decifrar é grave e silenciosa por natureza — o painel
		// mostraria "Kommo não conectado" sem explicação. Vale o erro nomeado.
		return DadosKommo{}, fmt.Errorf("decifrando token do Kommo: %w", err)
	}

	return DadosKommo{Subdominio: sub, Token: token}, nil
}

// OpenAI devolve a chave da OpenAI da conta, decifrada. ErrNaoConfigurada
// quando a conta usa a chave global da plataforma.
func (s *Servico) OpenAI(ctx context.Context, contaID uuid.UUID) (string, error) {
	return s.decifrar(ctx, contaID, TipoOpenAIKey)
}

// Uazapi devolve o endereço e os tokens do servidor de WhatsApp da conta, já
// decifrados. O InstanceToken pode vir vazio (servidor dedicado).
func (s *Servico) Uazapi(ctx context.Context, contaID uuid.UUID) (DadosUazapi, error) {
	url, err := s.decifrar(ctx, contaID, TipoUazapiURL)
	if err != nil {
		return DadosUazapi{}, err
	}
	admin, err := s.decifrar(ctx, contaID, TipoUazapiToken)
	if err != nil && !errors.Is(err, ErrNaoConfigurada) {
		return DadosUazapi{}, err
	}
	inst, err := s.decifrar(ctx, contaID, TipoUazapiInstance)
	if err != nil && !errors.Is(err, ErrNaoConfigurada) {
		return DadosUazapi{}, err
	}
	return DadosUazapi{URL: url, AdminToken: admin, InstanceToken: inst}, nil
}

// ElevenLabs devolve a chave da ElevenLabs da conta, decifrada.
// ErrNaoConfigurada quando a conta usa a chave global da plataforma.
func (s *Servico) ElevenLabs(ctx context.Context, contaID uuid.UUID) (string, error) {
	return s.decifrar(ctx, contaID, TipoElevenLabsKey)
}

// DeepSeek devolve a chave da DeepSeek da conta, decifrada.
// ErrNaoConfigurada quando a conta usa a chave global da plataforma.
func (s *Servico) DeepSeek(ctx context.Context, contaID uuid.UUID) (string, error) {
	return s.decifrar(ctx, contaID, TipoDeepSeekKey)
}

// Hermes devolve a chave do Hermes da conta, decifrada.
// ErrNaoConfigurada quando a conta usa a chave da instalação.
func (s *Servico) Hermes(ctx context.Context, contaID uuid.UUID) (string, error) {
	return s.decifrar(ctx, contaID, TipoHermesKey)
}

// MCPProdutos devolve o servidor MCP do catálogo de produtos da conta, com o
// token já decifrado. ErrNaoConfigurada quando a conta não conectou nenhum —
// e aí o agente simplesmente não ganha a ferramenta buscar_produtos.
func (s *Servico) MCPProdutos(ctx context.Context, contaID uuid.UUID) (DadosMCPProdutos, error) {
	url, err := s.decifrar(ctx, contaID, TipoMCPProdutosURL)
	if err != nil {
		return DadosMCPProdutos{}, err
	}
	token, err := s.decifrar(ctx, contaID, TipoMCPProdutosToken)
	if err != nil && !errors.Is(err, ErrNaoConfigurada) {
		return DadosMCPProdutos{}, err
	}
	return DadosMCPProdutos{URL: url, Token: token}, nil
}

// DadosInstagram é o app da Meta da conta, já decifrado.
type DadosInstagram struct {
	AppID     string
	AppSecret string
	// MetaAppSecret é opcional: em parte dos apps é o segredo do app da Meta,
	// e não o do produto Instagram, que assina os webhooks.
	MetaAppSecret string
	// VerifyToken é o que a Meta devolve ao confirmar o webhook.
	VerifyToken string
}

// Instagram devolve o que a conta tem do app da Meta — cada campo vazio quando
// não foi gravado, e quem chama decide o que falta. Não desiste no primeiro
// ausente: o token de verificação existe antes do app ser colado (é ele que o
// cliente copia para a Meta), e sumir com ele a cada leitura mudaria o token
// que o cliente acabou de copiar.
func (s *Servico) Instagram(ctx context.Context, contaID uuid.UUID) (DadosInstagram, error) {
	var d DadosInstagram
	for tipo, destino := range map[Tipo]*string{
		TipoInstagramAppID: &d.AppID, TipoInstagramAppSecret: &d.AppSecret,
		TipoMetaAppSecret: &d.MetaAppSecret, TipoInstagramVerifyToken: &d.VerifyToken,
	} {
		v, err := s.decifrar(ctx, contaID, tipo)
		if err != nil && !errors.Is(err, ErrNaoConfigurada) {
			return DadosInstagram{}, err
		}
		*destino = v
	}
	return d, nil
}

// AbrirRef e SelarRef existem para os segredos que NÃO moram em credentials.
//
// O token de cada número de WhatsApp mora em whatsapp_instances.token_ref,
// porque credentials tem UNIQUE (account_id, kind) e só caberia um por conta.
// A cifra, porém, tem de ser a mesma do resto — uma segunda chave seria uma
// segunda coisa para perder. Daí abrir o abridor aqui, e só ele.
func (s *Servico) AbrirRef(ref string) (string, error) {
	claro, err := s.abridor.Abrir(ref)
	if err != nil {
		return "", fmt.Errorf("decifrando o token do número: %w", err)
	}
	return claro, nil
}

func (s *Servico) SelarRef(claro string) (string, error) {
	ref, err := s.abridor.Selar(claro)
	if err != nil {
		return "", fmt.Errorf("cifrando o token do número: %w", err)
	}
	return ref, nil
}

// decifrar lê e abre uma credencial da conta. Fica em um lugar só porque o
// tratamento — ausente vira ErrNaoConfigurada, falha de cifra vira erro
// nomeado — precisa ser idêntico para toda credencial.
func (s *Servico) decifrar(ctx context.Context, contaID uuid.UUID, tipo Tipo) (string, error) {
	cifrado, err := s.repo.BuscarCifrada(ctx, contaID, tipo)
	if errors.Is(err, ErrNaoConfigurada) {
		return "", ErrNaoConfigurada
	}
	if err != nil {
		return "", fmt.Errorf("lendo credencial %s: %w", tipo, err)
	}
	claro, err := s.abridor.Abrir(cifrado)
	if err != nil {
		return "", fmt.Errorf("decifrando credencial %s: %w", tipo, err)
	}
	return claro, nil
}

// Definir cifra e grava uma credencial da conta. O valor em claro entra por
// aqui, é cifrado na hora e nunca é guardado, logado ou devolvido — o painel
// recebe só a dica (crypto.Hint), montada por quem chama a partir do próprio
// valor que enviou.
func (s *Servico) Definir(ctx context.Context, contaID uuid.UUID, tipo Tipo, claro string) error {
	cifrado, err := s.abridor.Selar(claro)
	if err != nil {
		return fmt.Errorf("cifrando credencial %s: %w", tipo, err)
	}
	if err := s.repo.Guardar(ctx, contaID, tipo, cifrado); err != nil {
		return fmt.Errorf("gravando credencial %s: %w", tipo, err)
	}
	return nil
}

// Remover apaga uma credencial da conta.
func (s *Servico) Remover(ctx context.Context, contaID uuid.UUID, tipo Tipo) error {
	if err := s.repo.Remover(ctx, contaID, tipo); err != nil {
		return fmt.Errorf("removendo credencial %s: %w", tipo, err)
	}
	return nil
}
