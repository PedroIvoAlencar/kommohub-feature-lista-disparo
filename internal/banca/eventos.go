package banca

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Os eventos da banca, uma linha JSON cada.
//
// A banca roda como task Fargate e a saída chega pelo CloudWatch, onde cada
// linha vira um evento com carimbo e prefixo. Por isso toda linha começa com
// MarcaDeLinha: o relatório acha as linhas da banca no meio de qualquer outra
// coisa que o processo tenha escrito, e lê a partir da marca.
//
// O relatório é calculado a partir dos eventos, não de um resumo final — uma
// banca interrompida pelo teto de custo ainda gera relatório do que rodou.

// MarcaDeLinha abre toda linha de evento.
const MarcaDeLinha = "BANCA\t"

// tetoDeCampo mantém cada linha bem abaixo dos 256 KB de um evento do
// CloudWatch: o prompt de uma conta passa de 12 mil caracteres.
const tetoDeCampo = 20000

type EventoInicio struct {
	Tipo        string    `json:"tipo"` // banca_inicio
	Quando      time.Time `json:"quando"`
	Candidatos  []string  `json:"candidatos"`
	Juizes      []string  `json:"juizes"`
	Fichas      []string  `json:"fichas,omitempty"`
	Contas      int       `json:"contas"`
	Dias        int       `json:"dias"`
	Semente     int64     `json:"semente"`
	Orcamento   float64   `json:"orcamento_usd"`
	PrecosDe    string    `json:"precos_de"`
	RegraDecide string    `json:"regra_de_decisao"`
}

type EventoMomento struct {
	Tipo                  string       `json:"tipo"` // banca_momento
	Momento               string       `json:"momento"`
	Conta                 string       `json:"conta"`
	NomeConta             string       `json:"nome_conta"`
	ModeloAtual           string       `json:"modelo_atual"`
	Categoria             string       `json:"categoria"`
	RespondidaEm          time.Time    `json:"respondida_em"`
	Sistema               string       `json:"sistema"`
	ContextoFinal         string       `json:"contexto_final"`
	Historico             []FalaDaCena `json:"historico"`
	RespostaGravada       string       `json:"resposta_gravada"`
	FerramentasOferecidas []string     `json:"ferramentas_oferecidas"`
	CatalogoOferecido     bool         `json:"catalogo_oferecido"`
}

type EventoCandidato struct {
	Tipo          string              `json:"tipo"` // banca_candidato
	Momento       string              `json:"momento"`
	Conta         string              `json:"conta"`
	Candidato     string              `json:"candidato"`
	Modelo        string              `json:"modelo"`
	Resposta      string              `json:"resposta"`
	Chamadas      []ChamadaRegistrada `json:"chamadas,omitempty"`
	Voltas        int                 `json:"voltas"`
	TokensEntrada int                 `json:"tokens_entrada"`
	TokensCache   int                 `json:"tokens_cache"`
	TokensSaida   int                 `json:"tokens_saida"`
	LatenciaMs    int64               `json:"latencia_ms"`
	CustoUSD      float64             `json:"custo_usd"`
	Erro          string              `json:"erro,omitempty"`
	Sinais        Sinais              `json:"sinais"`
}

type EventoJuiz struct {
	Tipo       string                 `json:"tipo"` // banca_juiz
	Momento    string                 `json:"momento"`
	Juiz       string                 `json:"juiz"`
	Ordem      int                    `json:"ordem"`
	Avaliacoes []AvaliacaoDoCandidato `json:"avaliacoes,omitempty"`
	Ranking    []string               `json:"ranking,omitempty"` // nomes dos candidatos, do melhor ao pior
	CustoUSD   float64                `json:"custo_usd"`
	Erro       string                 `json:"erro,omitempty"`
}

// AvaliacaoDoCandidato é a Avaliacao já traduzida do rótulo para o candidato.
type AvaliacaoDoCandidato struct {
	Candidato string `json:"candidato"`
	Avaliacao
}

type EventoFicha struct {
	Tipo       string  `json:"tipo"` // banca_ficha
	Conta      string  `json:"conta"`
	Conversa   string  `json:"conversa"`
	Candidato  string  `json:"candidato"`
	JSONValido bool    `json:"json_valido"`
	Extraidos  int     `json:"extraidos"`
	ComProva   int     `json:"com_prova"`
	Gravaria   int     `json:"gravaria"`
	Gabarito   int     `json:"gabarito"`
	Acertos    int     `json:"acertos"`
	Errados    int     `json:"errados"`
	LatenciaMs int64   `json:"latencia_ms"`
	CustoUSD   float64 `json:"custo_usd"`
	Erro       string  `json:"erro,omitempty"`
}

type EventoFim struct {
	Tipo      string    `json:"tipo"` // banca_fim
	Quando    time.Time `json:"quando"`
	GastoUSD  float64   `json:"gasto_usd"`
	Momentos  int       `json:"momentos"`
	Pulados   int       `json:"pulados"`
	MotivoFim string    `json:"motivo_fim,omitempty"`
}

// Escritor grava os eventos, uma linha por vez, de várias goroutines.
type Escritor struct {
	mu sync.Mutex
	w  io.Writer
}

func NovoEscritor(w io.Writer) *Escritor { return &Escritor{w: w} }

func (e *Escritor) Gravar(evento any) {
	b, err := json.Marshal(evento)
	if err != nil {
		b = []byte(`{"tipo":"banca_erro","erro":` + strconv.Quote(err.Error()) + `}`)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, _ = fmt.Fprintf(e.w, "%s%s\n", MarcaDeLinha, b)
}

// Encurtar corta um campo de texto para caber na linha.
func Encurtar(s string) string { return encurtarTexto(s, tetoDeCampo) }

// Eventos é tudo que uma banca produziu, já separado por tipo.
type Eventos struct {
	Inicio     *EventoInicio
	Momentos   []EventoMomento
	Candidatos []EventoCandidato
	Juizes     []EventoJuiz
	Fichas     []EventoFicha
	Fim        *EventoFim
}

// LerEventos acha as linhas da banca em qualquer texto (saída do processo ou
// do CloudWatch) e decodifica. Linha ilegível é contada, não fatal: um evento
// cortado pelo caminho não pode derrubar o relatório inteiro.
func LerEventos(r io.Reader) (Eventos, int, error) {
	var ev Eventos
	ilegiveis := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
	for sc.Scan() {
		linha := sc.Text()
		i := strings.Index(linha, MarcaDeLinha)
		if i < 0 {
			continue
		}
		bruto := []byte(linha[i+len(MarcaDeLinha):])
		var cab struct {
			Tipo string `json:"tipo"`
		}
		if json.Unmarshal(bruto, &cab) != nil {
			ilegiveis++
			continue
		}
		var err error
		switch cab.Tipo {
		case "banca_inicio":
			var x EventoInicio
			err = json.Unmarshal(bruto, &x)
			ev.Inicio = &x
		case "banca_momento":
			var x EventoMomento
			err = json.Unmarshal(bruto, &x)
			ev.Momentos = append(ev.Momentos, x)
		case "banca_candidato":
			var x EventoCandidato
			err = json.Unmarshal(bruto, &x)
			ev.Candidatos = append(ev.Candidatos, x)
		case "banca_juiz":
			var x EventoJuiz
			err = json.Unmarshal(bruto, &x)
			ev.Juizes = append(ev.Juizes, x)
		case "banca_ficha":
			var x EventoFicha
			err = json.Unmarshal(bruto, &x)
			ev.Fichas = append(ev.Fichas, x)
		case "banca_fim":
			var x EventoFim
			err = json.Unmarshal(bruto, &x)
			ev.Fim = &x
		}
		if err != nil {
			ilegiveis++
		}
	}
	return ev, ilegiveis, sc.Err()
}
