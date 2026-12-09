package http

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// A assinatura cobre o CORPO BRUTO, então a validação mora aqui — num
// middleware que roda antes do binding do contrato. Depois do parse não há
// mais corpo bruto para conferir.

// janelaDeReplay é a tolerância do timestamp. Mais que isso é replay ou relógio
// quebrado; nos dois casos, recusar é o comportamento seguro.
const janelaDeReplay = 5 * time.Minute

// corpoMaximoWebhook limita o quanto lemos para assinar. Um webhook legítimo é
// pequeno; sem o teto, um corpo gigante viraria memória alocada antes de
// qualquer autenticação.
const corpoMaximoWebhook = 1 << 20 // 1 MiB

// prefixosVerificaveis são os webhooks de provedor onde uma assinatura, SE
// vier, é conferida estritamente. Nem o Kommo nem o uazapi assinam (o segredo
// do RegistrarWebhook do uazapi fica sem uso) — exigir HMAC aqui recusava com
// 401 todo webhook legítimo de produção. A autenticação real desses caminhos é
// a URL-capacidade: o UUID da conta precisa existir, o mesmo modelo do gatilho
// de automação (/webhooks/automation/). Os headers continuam valendo para quem
// assina de verdade — a dupla entrega assinada do cutover e os testes — e
// nesses casos assinatura errada ou timestamp velho seguem sendo recusados.
var prefixosVerificaveis = []string{"/webhooks/kommo/", "/webhooks/whatsapp/"}

// ValidarWebhook confere a assinatura HMAC-SHA256 e o timestamp dos webhooks
// de provedor QUANDO presentes. Sem os dois headers a requisição passa — o
// provedor real não assina — e com qualquer um deles a conferência é estrita.
// Com o segredo vazio a validação desliga (desenvolvimento).
func ValidarWebhook(segredo string, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !webhookVerificavel(r.URL.Path) || segredo == "" {
				next.ServeHTTP(w, r)
				return
			}
			if r.Header.Get("X-KommoHub-Signature") == "" && r.Header.Get("X-KommoHub-Timestamp") == "" {
				next.ServeHTTP(w, r) // remetente que não assina (Kommo, uazapi)
				return
			}

			corpo, err := io.ReadAll(io.LimitReader(r.Body, corpoMaximoWebhook+1))
			if err != nil || int64(len(corpo)) > corpoMaximoWebhook {
				EscreverErro(w, r, log, BadRequest("Não consegui ler o corpo do webhook."))
				return
			}
			// O binding do contrato ainda vai ler o corpo; devolve o que consumimos.
			r.Body = io.NopCloser(bytes.NewReader(corpo))

			ts, err := strconv.ParseInt(r.Header.Get("X-KommoHub-Timestamp"), 10, 64)
			if err != nil {
				EscreverErro(w, r, log, Unauthorized("Timestamp do webhook ausente ou ilegível."))
				return
			}
			if desvio := time.Since(time.Unix(ts, 0)); desvio > janelaDeReplay || desvio < -janelaDeReplay {
				EscreverErro(w, r, log, Unauthorized("Timestamp do webhook fora da janela aceita."))
				return
			}

			if !assinaturaConfere(segredo, corpo, r.Header.Get("X-KommoHub-Signature")) {
				EscreverErro(w, r, log, Unauthorized("Assinatura do webhook não confere."))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// NormalizarFormWebhook converte o corpo form-urlencoded dos webhooks em JSON
// antes do binding do contrato.
//
// O porquê: o WebhookPayload do contrato é um `map[string]interface{}`, e o
// binding de form gerado pelo oapi-codegen (`runtime.BindForm`) SÓ aceita
// struct — com map ele falha com "form data body should be a struct", e o
// handler nunca chega a rodar. Resultado: todo POST form-encoded do Kommo
// (que é como o CRM entrega, `leads[status][0][id]=...`) tomava 400, e ao
// assinar o webhook o Kommo lia esse 400 como "Invalid URL". A ponte só
// funcionava nos testes, que chamam o handler com o map já montado.
//
// Aqui o corpo vira um JSON achatado — cada par do form (chave literal de
// colchete inclusa) vira uma entrada do objeto — que o caminho JSON do handler
// decodifica direto no map. O parser da ponte (leadsDaSecao) já entende essas
// chaves literais. Roda DEPOIS do ValidarWebhook: o HMAC, quando presente,
// já conferiu o corpo bruto original.
func NormalizarFormWebhook(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ehForm := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
			if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/webhooks/") || !ehForm {
				next.ServeHTTP(w, r)
				return
			}

			corpo, err := io.ReadAll(io.LimitReader(r.Body, corpoMaximoWebhook+1))
			if err != nil || int64(len(corpo)) > corpoMaximoWebhook {
				EscreverErro(w, r, log, BadRequest("Não consegui ler o corpo do webhook."))
				return
			}
			valores, err := url.ParseQuery(string(corpo))
			if err != nil {
				EscreverErro(w, r, log, BadRequest("Corpo do webhook em formato inválido."))
				return
			}

			// Um valor só vira string (o comum); repetidos viram lista. O parser
			// da ponte (inteiroDe) trata os dois.
			plano := make(map[string]any, len(valores))
			for chave, vs := range valores {
				if len(vs) == 1 {
					plano[chave] = vs[0]
				} else {
					plano[chave] = vs
				}
			}
			jsonBytes, err := json.Marshal(plano)
			if err != nil {
				EscreverErro(w, r, log, BadRequest("Não consegui normalizar o corpo do webhook."))
				return
			}

			r.Body = io.NopCloser(bytes.NewReader(jsonBytes))
			r.ContentLength = int64(len(jsonBytes))
			r.Header.Set("Content-Type", "application/json")
			next.ServeHTTP(w, r)
		})
	}
}

func webhookVerificavel(path string) bool {
	for _, p := range prefixosVerificaveis {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// assinaturaConfere calcula o HMAC esperado e compara em tempo constante.
func assinaturaConfere(segredo string, corpo []byte, recebida string) bool {
	mac := hmac.New(sha256.New, []byte(segredo))
	mac.Write(corpo)
	esperada := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(esperada), []byte(recebida))
}

// corpoMaximoInstagram: a Meta junta até mil atualizações num POST só.
const corpoMaximoInstagram = 4 << 20 // 4 MiB

type chaveCorpoCru struct{}

// GuardarCorpoCru guarda no contexto o corpo bruto do webhook do Instagram.
//
// A Meta assina o corpo exatamente como o enviou, e o segredo que confere é o
// do app da Meta de CADA conta — só o handler, que sabe de qual conta é a
// URL, consegue buscá-lo. Depois do binding do contrato o corpo já virou mapa,
// e um JSON remontado não bate byte a byte com o que foi assinado.
func GuardarCorpoCru(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// O Instagram e as integrações são conferidos pela assinatura do
			// corpo cru, com um segredo que só o handler conhece.
			if r.Method != http.MethodPost || (!strings.HasPrefix(r.URL.Path, "/webhooks/instagram/") &&
				!strings.HasPrefix(r.URL.Path, "/webhooks/integracoes/")) {
				next.ServeHTTP(w, r)
				return
			}
			corpo, err := io.ReadAll(io.LimitReader(r.Body, corpoMaximoInstagram+1))
			if err != nil || int64(len(corpo)) > corpoMaximoInstagram {
				EscreverErro(w, r, log, BadRequest("Não consegui ler o corpo do webhook."))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(corpo))
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), chaveCorpoCru{}, corpo)))
		})
	}
}

// CorpoCru devolve o corpo bruto guardado por GuardarCorpoCru, ou nil.
func CorpoCru(ctx context.Context) []byte {
	b, _ := ctx.Value(chaveCorpoCru{}).([]byte)
	return b
}
