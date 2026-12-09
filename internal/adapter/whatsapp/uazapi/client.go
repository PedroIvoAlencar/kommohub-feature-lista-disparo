// Package uazapi implementa a porta WhatsAppProvider sobre o servidor uazapi
// (Baileys por baixo, não oficial). O mapeamento vem de docs/uazapi.md, que
// confronta o spec público com os dados reais de produção.
package uazapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// Provider fala com um servidor uazapi. É um só para todas as contas: as
// credenciais chegam por chamada, já decifradas, e nunca ficam guardadas aqui.
type Provider struct {
	http  *http.Client
	midia *http.Client
	log   *slog.Logger
}

func New(log *slog.Logger) *Provider {
	return &Provider{
		// Conexão e envio são chamadas de painel/fila; um servidor lento não
		// pode segurar o handler para sempre.
		http: &http.Client{Timeout: 20 * time.Second},
		// O envio de mídia espera o uazapi BAIXAR o arquivo antes de responder:
		// um vídeo de 16 MB passa dos 20 s de uma chamada comum, e o envio que
		// deu certo voltaria como erro.
		midia: &http.Client{Timeout: 60 * time.Second},
		log:   log,
	}
}

var _ conversation.WhatsAppProvider = (*Provider)(nil)

func (p *Provider) Nome() string { return "uazapi" }

func (p *Provider) Capacidades() conversation.Capacidades {
	return conversation.Capacidades{
		PareiaPorQR: true,
		// Não oficial: sem janela de template, mas com risco de banimento —
		// o painel avisa quando Oficial é falso.
		Oficial: false,
	}
}

// Conectar pede o pareamento. Sem telefone no corpo, o uazapi devolve um QR e
// a instância fica "connecting" até a leitura.
func (p *Provider) Conectar(ctx context.Context, conta conversation.Credenciais) (conversation.StatusCanal, error) {
	corpo, err := p.chamar(ctx, conta, http.MethodPost, "/instance/connect", map[string]any{})
	if err != nil {
		return conversation.StatusCanal{}, err
	}
	return interpretarInstancia(corpo), nil
}

// Status consulta a conexão. Enquanto "connecting", o uazapi renova o QR nesta
// mesma resposta — é daqui que a tela de pareamento se alimenta.
func (p *Provider) Status(ctx context.Context, conta conversation.Credenciais) (conversation.StatusCanal, error) {
	corpo, err := p.chamar(ctx, conta, http.MethodGet, "/instance/status", nil)
	if err != nil {
		return conversation.StatusCanal{}, err
	}
	return interpretarInstancia(corpo), nil
}

// Desconectar faz logout do número. Voltar exige novo QR.
func (p *Provider) Desconectar(ctx context.Context, conta conversation.Credenciais) error {
	_, err := p.chamar(ctx, conta, http.MethodPost, "/instance/disconnect", map[string]any{})
	return err
}

// Presenca mostra "digitando…" (ou "gravando…") no aplicativo do lead.
//
// O endpoint existe no provedor desde sempre (docs/uazapi.md §4) e nunca era
// usado: a resposta da IA aparecia do nada, instantânea, que é como robô
// escreve e pessoa nenhuma. Erro aqui é devolvido para quem chama decidir —
// e quem chama trata como enfeite, nunca como impedimento de enviar.
func (p *Provider) Presenca(ctx context.Context, conta conversation.Credenciais, para string, estado conversation.Presenca) error {
	_, err := p.chamar(ctx, conta, http.MethodPost, "/message/presence", map[string]any{
		"number":   para,
		"presence": string(estado),
	})
	return err
}

// EnviarTexto manda uma mensagem. O uazapi não tem idempotência server-side
// (docs/uazapi.md §6): o idempotencyKey viaja como track_id só para correlação,
// e a deduplicação de verdade é de quem chama.
func (p *Provider) EnviarTexto(ctx context.Context, conta conversation.Credenciais, para, texto, idempotencyKey string) (conversation.IDExterno, error) {
	corpo, err := p.chamar(ctx, conta, http.MethodPost, "/send/text", map[string]any{
		"number":   para,
		"text":     texto,
		"track_id": idempotencyKey,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		ID        string `json:"id"`
		MessageID string `json:"messageid"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		return "", fmt.Errorf("resposta do envio em formato inesperado: %w", err)
	}
	id := resp.ID
	if id == "" {
		id = resp.MessageID
	}
	return conversation.IDExterno(id), nil
}

// BaixarMidia recupera o binário de uma mídia recebida pelo id da mensagem.
//
// `file` chega em base64 (data URI ou puro — o spec não fixa qual, e não há
// tráfego real capturado para confirmar). decodificarMidia trata os dois: um
// `[]byte(resp.File)` ingênuo aqui gravaria o TEXTO base64 como se fosse o
// áudio, e a chamada de transcrição na OpenAI falharia sempre, sem pista do
// motivo — o corpo pareceria um arquivo e não seria um.
func (p *Provider) BaixarMidia(ctx context.Context, conta conversation.Credenciais, midiaID string) ([]byte, string, error) {
	corpo, err := p.chamar(ctx, conta, http.MethodPost, "/message/download", map[string]any{"id": midiaID})
	if err != nil {
		return nil, "", err
	}
	var resp struct {
		Mimetype string `json:"mimetype"`
		File     string `json:"file"`
		FileURL  string `json:"fileURL"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		return nil, "", fmt.Errorf("resposta do download em formato inesperado: %w", err)
	}

	// O uazapi de produção responde com um LINK (fileURL), não com o binário
	// inline — `file` vem vazio. O código antigo só lia `file`, decodificava a
	// string vazia em zero bytes e toda transcrição morria em "áudio baixado
	// veio vazio". O link é buscado SEM o token da instância: é storage público
	// do provedor, e mandar credencial para uma URL que veio numa resposta é
	// vazamento esperando acontecer.
	if resp.File == "" && resp.FileURL != "" {
		bin, err := p.baixarPorURL(ctx, resp.FileURL)
		if err != nil {
			return nil, "", fmt.Errorf("baixando a mídia pelo link do provedor: %w", err)
		}
		return bin, resp.Mimetype, nil
	}
	if resp.File == "" {
		return nil, "", fmt.Errorf("o download da mídia %s não devolveu nem file nem fileURL", midiaID)
	}

	bin, err := decodificarMidia(resp.File)
	if err != nil {
		return nil, "", fmt.Errorf("mídia baixada não decodificou: %w", err)
	}
	return bin, resp.Mimetype, nil
}

// baixarPorURL busca o binário no link que o download devolveu.
func (p *Provider) baixarPorURL(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("o link da mídia respondeu HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20)) // nota de voz não passa disso; um vídeo gigante não pode estourar a memória
}

// decodificarMidia aceita data URI (`data:audio/ogg;base64,...`) e base64 puro,
// com e sem padding. Erro em vez de devolver os bytes originais de propósito:
// um fallback silencioso aqui ressuscitaria o bug que esta função existe para
// corrigir — o texto base64 tratado como se já fosse o áudio.
func decodificarMidia(bruto string) ([]byte, error) {
	s := bruto
	if i := strings.Index(s, ","); i >= 0 && strings.HasPrefix(s, "data:") {
		s = s[i+1:]
	}
	if bin, err := base64.StdEncoding.DecodeString(s); err == nil {
		return bin, nil
	}
	if bin, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return bin, nil
	}
	return nil, fmt.Errorf("nem base64 padrão nem sem padding")
}

// filtrosDeEntrada é o excludeMessages de todo webhook nosso: wasSentByApi
// corta o eco (sem ele a IA reprocessa as próprias respostas) e isGroupYes
// corta grupos — atendimento é 1:1 e uma IA respondendo dentro de um grupo de
// clientes seria desastre. O v1 filtrava igual em produção.
var filtrosDeEntrada = []string{"wasSentByApi", "isGroupYes"}

// RegistrarWebhook aponta a instância para a nossa URL de entrada em modo
// simples (upsert do webhook gerenciado). O uazapi não assina com segredo
// próprio; o secret fica sem uso aqui.
func (p *Provider) RegistrarWebhook(ctx context.Context, conta conversation.Credenciais, url, _ string) error {
	_, err := p.chamar(ctx, conta, http.MethodPost, "/webhook", map[string]any{
		"url":             url,
		"events":          []string{"messages", "connection"},
		"excludeMessages": filtrosDeEntrada,
		"enabled":         true,
		// Os dois FALSE não são redundância: o uazapi tem opções que ACRESCENTAM
		// o tipo do evento ao fim da URL, e omiti-las aqui preserva o que a
		// instância já tinha. Com elas ligadas, o provedor passa a postar em
		// .../webhooks/whatsapp/<conta>/messages/text — caminho que a API não
		// serve — e TODA mensagem do lead vira 404 silencioso.
		//
		// Foi o que aconteceu na dakza: a instância vinha configurada assim, o
		// registro não mexeu nas opções, e nenhuma mensagem chegava.
		"addUrlEvents":        false,
		"addUrlTypesMessages": false,
	})
	return err
}

// EstadoWebhook é um webhook registrado na instância, como o servidor o vê.
// Todos os campos que o POST de update substitui precisam estar aqui: o update
// do uazapi troca o registro INTEIRO, então preservar é reenviar o que se leu.
type EstadoWebhook struct {
	ID              string   `json:"id"`
	URL             string   `json:"url"`
	Eventos         []string `json:"events"`
	ExcluiMensagens []string `json:"excludeMessages"`
	Ativo           bool     `json:"enabled"`
	EventoNaURL     bool     `json:"addUrlEvents"`
	TipoNaURL       bool     `json:"addUrlTypesMessages"`
}

// ConsultarWebhook lê o que a instância tem registrado HOJE. Existe para o
// corte v1→v2: antes de repontar, gravamos o destino anterior na trilha — o
// banco não tem backup e a trilha é o único caminho de volta.
func (p *Provider) ConsultarWebhook(ctx context.Context, conta conversation.Credenciais) ([]EstadoWebhook, error) {
	corpo, err := p.chamar(ctx, conta, http.MethodGet, "/webhook", nil)
	if err != nil {
		return nil, err
	}
	// docs/uazapi.md §5: GET /webhook devolve array SEMPRE, mesmo com um só —
	// mas o formato já mudou entre versões, então aceitamos objeto solto também.
	var lista []EstadoWebhook
	if err := json.Unmarshal(corpo, &lista); err == nil {
		return lista, nil
	}
	var um EstadoWebhook
	if err := json.Unmarshal(corpo, &um); err != nil {
		return nil, fmt.Errorf("resposta do webhook em formato inesperado: %w", err)
	}
	return []EstadoWebhook{um}, nil
}

// AdicionarWebhook registra um webhook NOVO em modo avançado (action add).
// O modo simples do RegistrarWebhook faz upsert de "um" webhook gerenciado —
// ambíguo numa instância que já tem vários (produção tem). O add é
// determinístico: cria uma entrada nova com id próprio e não toca nas demais.
func (p *Provider) AdicionarWebhook(ctx context.Context, conta conversation.Credenciais, url string) error {
	_, err := p.chamar(ctx, conta, http.MethodPost, "/webhook", map[string]any{
		"action":          "add",
		"url":             url,
		"events":          []string{"messages", "connection"},
		"excludeMessages": filtrosDeEntrada,
		"enabled":         true,
	})
	return err
}

// AtualizarWebhook regrava um webhook existente pelo id (action update). O
// servidor substitui TODOS os campos pelo que for enviado — quem chama passa o
// estado completo desejado, tipicamente o que leu no ConsultarWebhook com só o
// Ativo trocado (é assim que o corte desativa o v1 sem perder a configuração).
func (p *Provider) AtualizarWebhook(ctx context.Context, conta conversation.Credenciais, w EstadoWebhook) error {
	if w.ID == "" {
		return fmt.Errorf("o update de webhook exige o id lido no ConsultarWebhook")
	}
	_, err := p.chamar(ctx, conta, http.MethodPost, "/webhook", map[string]any{
		"action":              "update",
		"id":                  w.ID,
		"url":                 w.URL,
		"events":              w.Eventos,
		"excludeMessages":     w.ExcluiMensagens,
		"enabled":             w.Ativo,
		"addUrlEvents":        w.EventoNaURL,
		"addUrlTypesMessages": w.TipoNaURL,
	})
	return err
}

// InterpretarWebhook traduz o payload do uazapi para o modelo do domínio.
//
// O envelope confirmado traz EventType no topo; a forma exata do aninhamento
// ainda precisa ser fixada contra tráfego real (docs/uazapi.md §8), então o
// parser aceita os dados no topo ou sob "message". Timestamp em milissegundos.
func (p *Provider) InterpretarWebhook(corpo []byte, _ string, _ string) ([]conversation.EventoEntrada, error) {
	var bruto map[string]json.RawMessage
	if err := json.Unmarshal(corpo, &bruto); err != nil {
		return nil, fmt.Errorf("webhook ilegível: %w", err)
	}

	// SÓ mensagem nova acorda o pipeline. O webhook é registrado também para
	// messages_update (status de entrega/leitura) — que dispara quando o lead
	// ABRE ou LÊ o chat — e para connection. Sem esta porta, um recibo de
	// leitura entrava como "mensagem do lead" e a IA respondia como se a
	// conversa tivesse recomeçado. connection já caía por não ter telefone;
	// messages_update tinha id e texto e passava direto.
	if !ehMensagemNova(bruto) {
		return nil, nil
	}

	// O token da instância vem no ENVELOPE, não no corpo da mensagem: é ele que
	// diz por qual dos números da conta o lead escreveu.
	var tokenInstancia string
	if t, ok := bruto["token"]; ok {
		_ = json.Unmarshal(t, &tokenInstancia)
	}

	dados := corpo
	if m, ok := bruto["message"]; ok {
		dados = m
	}

	var msg struct {
		ID               string `json:"id"`
		MessageID        string `json:"messageid"`
		Sender           string `json:"sender"`
		From             string `json:"from"`
		SenderName       string `json:"senderName"`
		PushName         string `json:"pushName"` // o stub antigo; o real é senderName
		MessageType      string `json:"messageType"`
		Tipo             string `json:"type"`
		Text             string `json:"text"`
		Chatid           string `json:"chatid"`
		SenderPN         string `json:"sender_pn"`  // telefone real do remetente (JID)
		SenderLID        string `json:"sender_lid"` // o LID do remetente
		Chatlid          string `json:"chatlid"`    // o LID do chat
		IsGroup          bool   `json:"isGroup"`
		FromMe           bool   `json:"fromMe"`
		WasSentByAPI     bool   `json:"wasSentByApi"`
		MessageTimestamp int64  `json:"messageTimestamp"`
		Timestamp        int64  `json:"timestamp"`
		// Content é a mensagem crua do WhatsApp; do documento, é dela que sai
		// o nome do arquivo.
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(dados, &msg); err != nil {
		return nil, fmt.Errorf("mensagem do webhook ilegível: %w", err)
	}

	// Grupo não é atendimento: o filtro do webhook já exclui isGroupYes, mas
	// webhooks registrados antes do filtro (ou configurados à mão) ainda podem
	// entregar — a segunda linha de defesa é descartar aqui, antes de virar
	// conversa e acordar a IA.
	if msg.IsGroup {
		return nil, nil
	}
	// A guarda acima confia num ÚNICO booleano do provedor. O sufixo do chat é
	// a verdade que não depende dele: @g.us é grupo, @newsletter/@broadcast é
	// difusão, e status@broadcast é atualização de status — nesse último o
	// sender_pn vem com o número REAL do autor, então sem este corte o status
	// de um contato virava conversa (e card) como se ele tivesse nos escrito.
	if chat := strings.ToLower(msg.Chatid); strings.HasSuffix(chat, "@g.us") ||
		strings.HasSuffix(chat, "@newsletter") || strings.HasSuffix(chat, "@broadcast") {
		return nil, nil
	}

	id := msg.ID
	if id == "" {
		id = msg.MessageID
	}
	if id == "" {
		// Sem id não há deduplicação; evento inútil para o pipeline.
		return nil, nil
	}

	nome := msg.SenderName
	if nome == "" {
		nome = msg.PushName
	}

	// O telefone REAL, não o LID. O WhatsApp migrou contatos para @lid
	// (identificador de privacidade que NÃO é o número); chavear a conversa nele
	// criava uma duplicata que não casa com o card por telefone. O uazapi entrega
	// o número real em sender_pn (do remetente) e em chatid (do chat). Regra:
	//   - entrada: o remetente é o cliente → sender_pn é o telefone dele;
	//   - saída (fromMe): o remetente é a PRÓPRIA conta → a conversa é com o
	//     destinatário, que é o chat (chatid), nunca o remetente — senão nasce
	//     uma conversa-espelho do próprio número.
	// Em todos os casos preferimos um identificador que NÃO seja @lid; só caímos
	// para o @lid como último recurso (contato que só expõe o LID).
	var telefone string
	if msg.FromMe {
		telefone = primeiroTelefone(msg.Chatid, msg.Sender, msg.From)
	} else {
		telefone = primeiroTelefone(msg.SenderPN, msg.Chatid, msg.Sender, msg.From)
	}

	// Visibilidade enquanto o LID é novidade: registra o que veio e o que foi
	// escolhido, para conferir a resolução no tráfego real sem adivinhação.
	if ehLID(msg.Sender) || ehLID(msg.Chatid) || msg.SenderLID != "" {
		p.log.Info("mensagem com LID resolvida",
			slog.Bool("fromMe", msg.FromMe),
			slog.String("sender", msg.Sender), slog.String("sender_pn", msg.SenderPN),
			slog.String("chatid", msg.Chatid), slog.String("escolhido", telefone))
	}

	quando := time.Now()
	switch {
	case msg.MessageTimestamp > 0:
		quando = time.UnixMilli(msg.MessageTimestamp)
	case msg.Timestamp > 0:
		quando = time.Unix(msg.Timestamp, 0)
	}

	tipo := tipoDaMensagem(coalesce(msg.MessageType, msg.Tipo))

	// MidiaID é o `id` que /message/download espera (docs/uazapi.md §4). Só faz
	// sentido preenchê-lo quando a mensagem É mídia — para texto, BaixarMidia
	// nunca é chamado, então o campo ficaria só ocupando espaço.
	var midiaID, nomeArquivo string
	if tipo != conversation.Texto {
		midiaID = id
	}
	if tipo == conversation.Documento {
		nomeArquivo = nomeDoDocumento(msg.Content)
	}

	return []conversation.EventoEntrada{{
		IDExterno:      conversation.IDExterno(id),
		Telefone:       telefone,
		NomeContato:    nome,
		Tipo:           tipo,
		Texto:          msg.Text,
		MidiaID:        midiaID,
		NomeArquivo:    nomeArquivo,
		DeNos:          msg.FromMe || msg.WasSentByAPI,
		Em:             quando,
		TokenInstancia: tokenInstancia,
	}}, nil
}

// ehLID diz se o identificador é um LinkedID do WhatsApp (`<numero>@lid`) — um
// identificador de privacidade que NÃO é o telefone do contato.
func ehLID(jid string) bool {
	return strings.HasSuffix(jid, "@lid")
}

// primeiroTelefone devolve o primeiro candidato que NÃO seja um @lid; se todos
// forem @lid (ou vazios), devolve o primeiro não vazio como último recurso —
// melhor um LID do que perder o evento.
func primeiroTelefone(candidatos ...string) string {
	ultimoRecurso := ""
	for _, c := range candidatos {
		if c == "" {
			continue
		}
		if ultimoRecurso == "" {
			ultimoRecurso = c
		}
		if !ehLID(c) {
			return c
		}
	}
	return ultimoRecurso
}

// ehMensagemNova diz se o envelope é de uma mensagem nova (a única coisa que
// vira conversa e turno de IA). O tipo vem em `EventType` (uazapi real) ou
// `event` (o stub, estilo Baileys); ausente = payload cru sem envelope
// (compatibilidade e testes de unidade), tratado como mensagem. Qualquer outro
// tipo — messages_update, connection, presence, chats… — é ignorado.
func ehMensagemNova(bruto map[string]json.RawMessage) bool {
	tipo := strings.ToLower(envelopeTipo(bruto))
	switch {
	case tipo == "":
		return true
	case tipo == "messages", strings.Contains(tipo, "upsert"), strings.Contains(tipo, "received"):
		return true
	default:
		return false
	}
}

// envelopeTipo lê o tipo do evento do topo do payload. Só `EventType` e `event`
// são chaves de envelope; `type` NÃO entra aqui porque no formato achatado ela
// é o tipo da mensagem (text/image), não do evento.
func envelopeTipo(bruto map[string]json.RawMessage) string {
	for _, chave := range []string{"EventType", "event"} {
		if raw, ok := bruto[chave]; ok {
			var s string
			if json.Unmarshal(raw, &s) == nil && s != "" {
				return s
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------- transporte

// chamar faz uma requisição autenticada pelo token da instância e devolve o
// corpo. Os erros que o pipeline trata diferente viram os erros nomeados da
// porta; o resto vira mensagem curta sem vazar o corpo do servidor.
func (p *Provider) chamar(ctx context.Context, conta conversation.Credenciais, metodo, caminho string, corpo any) ([]byte, error) {
	return p.chamarComCabecalho(ctx, conta, metodo, caminho, corpo, "token")
}

// chamarComCabecalho é o transporte. O cabeçalho do token é parâmetro porque os
// endpoints de plataforma querem `admintoken` e os de instância querem `token` —
// e mandar o admin token onde bastava o da instância aumenta o estrago de um
// vazamento.
func (p *Provider) chamarComCabecalho(ctx context.Context, conta conversation.Credenciais, metodo, caminho string, corpo any, cabecalhoToken string) ([]byte, error) {
	return p.chamarCom(ctx, p.http, conta, metodo, caminho, corpo, cabecalhoToken)
}

func (p *Provider) chamarCom(ctx context.Context, cli *http.Client, conta conversation.Credenciais, metodo, caminho string, corpo any, cabecalhoToken string) ([]byte, error) {
	if conta.URLServidor == "" || conta.InstanceToken == "" {
		return nil, conversation.ErrCanalDesconectado
	}

	var leitor io.Reader
	if corpo != nil {
		b, err := json.Marshal(corpo)
		if err != nil {
			return nil, err
		}
		leitor = bytes.NewReader(b)
	}

	url := strings.TrimRight(conta.URLServidor, "/") + caminho
	req, err := http.NewRequestWithContext(ctx, metodo, url, leitor)
	if err != nil {
		return nil, fmt.Errorf("montando requisição ao uazapi: %w", err)
	}
	req.Header.Set(cabecalhoToken, conta.InstanceToken)
	if corpo != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("o servidor de WhatsApp não respondeu: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	dados, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("lendo resposta do uazapi: %w", err)
	}

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, conversation.ErrLimiteDeEnvio
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return nil, conversation.ErrCanalDesconectado
	case resp.StatusCode >= 400:
		// O corpo do erro do uazapi diz o motivo real (número fora do WhatsApp,
		// instância caída, limite…). Sem ele, um 500 é indistinguível de outro —
		// e era o que faltava para diagnosticar as falhas de envio da IA.
		p.log.Warn("uazapi respondeu erro",
			slog.String("caminho", caminho), slog.Int("status", resp.StatusCode),
			slog.String("corpo", detalheUazapi(dados)))
		return nil, fmt.Errorf("o servidor de WhatsApp recusou a operação (HTTP %d)", resp.StatusCode)
	}
	return dados, nil
}

// detalheUazapi recorta o corpo de erro para uma linha de log, sem despejar a
// resposta inteira do servidor.
func detalheUazapi(corpo []byte) string {
	t := strings.Join(strings.Fields(string(corpo)), " ")
	if t == "" {
		return "sem corpo"
	}
	if len(t) > 300 {
		return t[:300] + "…"
	}
	return t
}

// interpretarInstancia lê o estado da instância. O servidor real aninha em
// {instance, status}; o stub de desenvolvimento devolve achatado — o parser
// aceita os dois para o mesmo código servir em dev e produção.
func interpretarInstancia(corpo []byte) conversation.StatusCanal {
	var flat struct {
		Status   string `json:"status"`
		Phone    string `json:"phone"`
		QRCode   string `json:"qrcode"`
		Instance *struct {
			Status string `json:"status"`
			Phone  string `json:"phone"`
			QRCode string `json:"qrcode"`
		} `json:"instance"`
	}
	_ = json.Unmarshal(corpo, &flat)

	status, phone, qr := flat.Status, flat.Phone, flat.QRCode
	if flat.Instance != nil {
		if flat.Instance.Status != "" {
			status = flat.Instance.Status
		}
		if flat.Instance.Phone != "" {
			phone = flat.Instance.Phone
		}
		if flat.Instance.QRCode != "" {
			qr = flat.Instance.QRCode
		}
	}

	return conversation.StatusCanal{
		Estado:   estadoDoCanal(status),
		Telefone: phone,
		QR:       qr,
		Desde:    time.Now(),
	}
}

func estadoDoCanal(bruto string) conversation.Estado {
	switch bruto {
	case "connected":
		return conversation.Conectado
	case "connecting", "waiting":
		return conversation.Aguardando
	default:
		// disconnected, hibernated e qualquer estado novo caem no seguro.
		return conversation.Desconectado
	}
}

// tipoDaMensagem compara em minúsculas porque o uazapi REAL manda o messageType
// em CamelCase — "AudioMessage", "ImageMessage" —, não "audioMessage" como a
// nossa cópia da doc dizia. Sem o ToLower, NENHUMA mídia casava: todo áudio
// entrava como texto de corpo vazio, invisível para a IA (363 áudios em dois
// dias numa conta só, confirmado no webhook_events de produção).
//
// Vídeo (e o vídeo redondo, ptv) entrava como texto de corpo vazio — invisível
// na conversa. Figurinha é imagem: é assim que ela aparece para quem lê.
func tipoDaMensagem(bruto string) conversation.TipoMensagem {
	bruto = strings.ToLower(bruto)
	switch {
	case strings.Contains(bruto, "image"), strings.Contains(bruto, "sticker"):
		return conversation.Imagem
	case strings.Contains(bruto, "audio"), strings.Contains(bruto, "ptt"):
		return conversation.Audio
	case strings.Contains(bruto, "video"), strings.Contains(bruto, "ptv"):
		return conversation.Video
	case strings.Contains(bruto, "document"):
		return conversation.Documento
	default:
		return conversation.Texto
	}
}

// nomeDoDocumento lê o nome do arquivo da mensagem crua do WhatsApp. O campo
// é casado sem diferença de maiúsculas (fileName, FileName), e o conteúdo que
// não é objeto — texto puro, em mensagem que não é documento — fica sem nome.
func nomeDoDocumento(conteudo json.RawMessage) string {
	var c struct {
		NomeArquivo string `json:"fileName"`
	}
	if len(conteudo) == 0 || json.Unmarshal(conteudo, &c) != nil {
		return ""
	}
	return strings.TrimSpace(c.NomeArquivo)
}

func coalesce(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// FiltrosDeEntradaPublicos expõe os filtros que todo webhook nosso precisa ter.
// Existe para a rotina de conserto poder repor exatamente o mesmo conjunto que
// o registro usa — duas listas que precisam concordar e moram em arquivos
// diferentes é como uma delas envelhece sozinha.
func FiltrosDeEntradaPublicos() []string {
	return append([]string(nil), filtrosDeEntrada...)
}

// EnviarMidia manda imagem, vídeo, documento ou nota de voz por URL
// (docs/uazapi.md §4).
//
// O `type` do uazapi tem nove valores; usamos quatro. Os três primeiros são o
// que a IA oferece do catálogo; `ptt` (nota de voz) só chega aqui pelo
// microfone do painel, nunca pelo modelo — ptv, sticker e videoplay ficam de
// fora porque oferecê-los ao modelo só aumentaria a chance de mandar uma tabela
// de preços como figurinha.
func (p *Provider) EnviarMidia(ctx context.Context, conta conversation.Credenciais,
	para string, tipo conversation.TipoMidia, url, legenda, nomeArquivo, idempotencyKey string,
) (conversation.IDExterno, error) {
	req := map[string]any{
		"number":   para,
		"type":     string(tipo),
		"file":     url,
		"track_id": idempotencyKey,
	}
	if legenda != "" {
		req["text"] = legenda
	}
	if tipo == conversation.MidiaDocumento && nomeArquivo != "" {
		req["docName"] = nomeArquivo
	}
	corpo, err := p.chamarCom(ctx, p.midia, conta, http.MethodPost, "/send/media", req, "token")
	if err != nil {
		return "", err
	}
	var resp struct {
		ID        string `json:"id"`
		MessageID string `json:"messageid"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		return "", fmt.Errorf("resposta do envio de mídia em formato inesperado: %w", err)
	}
	id := resp.ID
	if id == "" {
		id = resp.MessageID
	}
	return conversation.IDExterno(id), nil
}
