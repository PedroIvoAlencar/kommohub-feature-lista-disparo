package protocolo

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Códigos de erro que um serviço devolve (4xx com corpo Erro). O núcleo
// traduz cada um num erro de domínio; a Mensagem já vem escrita para o usuário
// e vai para a tela como está.
const (
	ErroForaDaJanela   = "fora_da_janela"  // a thread não aceita resposta agora
	ErroJaRespondida   = "ja_respondida"   // resposta única que já foi dada
	ErroBloqueada      = "bloqueada"       // a plataforma bloqueou a conversa
	ErroDesconectada   = "desconectada"    // conta sem token válido
	ErroTextoInvalido  = "texto_invalido"  // longo demais ou com caractere recusado
	ErroNaoPermitido   = "nao_permitido"   // a origem não pode falar nesta thread
	ErroNaoEncontrado  = "nao_encontrado"  // conta, conexão ou thread inexistente
	ErroInvalido       = "invalido"        // pedido mal formado
	ErroNaoConfigurado = "nao_configurado" // o app da conta ainda não foi cadastrado
)

// Erro é o corpo de toda resposta de erro.
type Erro struct {
	Codigo   string `json:"codigo"`
	Mensagem string `json:"mensagem"`
	// Status é o HTTP da recusa, preenchido por quem recebeu. Não viaja.
	Status int `json:"-"`
}

func (e *Erro) Error() string { return e.Mensagem }

// ErrIndisponivel: o serviço não respondeu, ou respondeu 5xx. Diferente de
// *Erro, aqui tentar de novo pode dar certo.
var ErrIndisponivel = errors.New("o serviço de integração não respondeu")

// CodigoDe devolve o código de um erro do protocolo, ou "".
func CodigoDe(err error) string {
	var e *Erro
	if errors.As(err, &e) {
		return e.Codigo
	}
	return ""
}

// EscreverErro responde um erro do protocolo.
func EscreverErro(w http.ResponseWriter, status int, codigo, mensagem string) {
	EscreverJSON(w, status, Erro{Codigo: codigo, Mensagem: mensagem})
}

// EscreverJSON responde JSON.
func EscreverJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}
