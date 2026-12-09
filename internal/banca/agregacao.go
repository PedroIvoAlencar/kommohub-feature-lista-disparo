package banca

import (
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// ---------------------------------------------------------------- preço

// PrecosDe é a data da tabela abaixo. Preço de LLM muda a cada trimestre; o
// relatório mostra a data para ninguém tomar custo velho por atual.
const PrecosDe = "2026-09-22"

// preco é US$ por milhão de tokens. Na DeepSeek é o preço de PICO — fora do
// pico é a metade (ver foraDePicoDeepSeek).
type preco struct{ Entrada, Cache, Saida float64 }

var precos = map[string]preco{
	"gpt-4o-mini":     {0.15, 0.075, 0.60},
	"gpt-4o":          {2.50, 1.25, 10},
	"gpt-4.1":         {2.00, 0.50, 8},
	"gpt-4.1-mini":    {0.40, 0.10, 1.60},
	"gpt-4.1-nano":    {0.10, 0.025, 0.40},
	"gpt-5":           {1.25, 0.125, 10},
	"gpt-5-mini":      {0.25, 0.025, 2},
	"gpt-5-nano":      {0.05, 0.005, 0.40},
	"gpt-5.1":         {1.25, 0.125, 10},
	"gpt-5.2":         {1.75, 0.175, 14},
	"gpt-5.4":         {2.50, 0.25, 15},
	"gpt-5.4-mini":    {0.75, 0.075, 4.50},
	"gpt-5.4-nano":    {0.20, 0.02, 1.25},
	"gpt-5.5":         {5, 0.50, 30},
	"gpt-5.6-sol":     {4, 0.40, 20},
	"gpt-5.6-terra":   {2, 0.20, 12},
	"gpt-5.6-luna":    {0.20, 0.02, 1.20},
	"o3":              {2, 0.50, 8},
	"o4-mini":         {1.10, 0.275, 4.40},
	"deepseek-flash":  {0.30, 0.006, 1.20},
	"deepseek-v4-pro": {1.32, 0.044, 3.96},
}

// Custo estima o custo de uma chamada. conhecido=false quando o modelo não
// está na tabela — o relatório mostra "?" em vez de zero, que pareceria de
// graça.
func Custo(modelo string, uso agent.Uso, quando time.Time) (usd float64, conhecido bool) {
	p, ok := precos[modelo]
	if !ok {
		return 0, false
	}
	semCache := uso.TokensEntrada - uso.TokensCache
	if semCache < 0 {
		semCache = 0
	}
	usd = (float64(semCache)*p.Entrada + float64(uso.TokensCache)*p.Cache + float64(uso.TokensSaida)*p.Saida) / 1e6
	if agent.ProvedorDoModelo(modelo) == agent.ProvedorDeepSeek && foraDePicoDeepSeek(quando) {
		usd /= 2
	}
	return usd, true
}

// foraDePicoDeepSeek: o pico é 01h–04h e 06h–10h UTC de segunda a sexta.
// Traduzido para Brasília, 22h–01h e 03h–07h — o horário comercial brasileiro
// cai quase todo no preço de fora de pico.
func foraDePicoDeepSeek(t time.Time) bool {
	u := t.UTC()
	if u.Weekday() == time.Saturday || u.Weekday() == time.Sunday {
		return true
	}
	h := u.Hour()
	return (h < 1 || h >= 4) && (h < 6 || h >= 10)
}

// ---------------------------------------------------------------- decisão

// RegraDeDecisao é escrita ANTES de a banca rodar — e vai no relatório como
// está. Decidir a regra depois de ver o resultado é escolher o vencedor e
// procurar o critério que o favorece.
const RegraDeDecisao = "1) Portão de fidelidade: o candidato não pode inventar (link, preço ou \"temos\" sem catálogo) " +
	"em mais momentos que o modelo atual, e a nota média de fidelidade dos juízes não pode ficar mais de 0,2 abaixo da do atual. " +
	"2) Portão de robustez: no máximo 5% de respostas vazias ou com erro, e nenhum caractere chinês. " +
	"3) Entre os aprovados vence a maior nota geral média; se o intervalo de confiança dele cruza o do segundo, é empate técnico " +
	"e vence o mais barato por 1.000 turnos."

// ---------------------------------------------------------------- agregação

// Linha é o resultado de um candidato na banca inteira.
type Linha struct {
	Candidato      string             `json:"candidato"`
	Momentos       int                `json:"momentos"`
	Notas          map[string]float64 `json:"notas"`
	Geral          float64            `json:"geral"`
	GeralMin       float64            `json:"geral_min"` // intervalo de 95% (bootstrap)
	GeralMax       float64            `json:"geral_max"`
	GeralPorJuiz   map[string]float64 `json:"geral_por_juiz"`
	Inventou       float64            `json:"inventou"` // fração dos momentos
	Links          int                `json:"links_inventados"`
	Repetidos      int                `json:"links_repetidos"`
	Precos         int                `json:"precos_inventados"`
	SemCatalogo    int                `json:"afirmou_sem_catalogo"`
	Falhou         float64            `json:"falhou"` // vazia ou erro
	Chines         int                `json:"caractere_chines"`
	Markdown       float64            `json:"markdown"`
	Interrogatorio float64            `json:"interrogatorio"` // 3+ perguntas
	FerrInvalida   int                `json:"ferramenta_invalida"`
	Caracteres     float64            `json:"caracteres"`
	LatenciaP50    int64              `json:"latencia_p50_ms"`
	LatenciaP95    int64              `json:"latencia_p95_ms"`
	CustoPorMil    float64            `json:"custo_por_mil_usd"`
	CustoConhecido bool               `json:"custo_conhecido"`
	Vitorias       int                `json:"vitorias"` // contra o atual, por momento
	Empates        int                `json:"empates"`
	Derrotas       int                `json:"derrotas"`
	Aprovado       bool               `json:"aprovado"`
	Reprovacao     string             `json:"reprovacao,omitempty"`
}

// Resumo é o que o relatório mostra no topo.
type Resumo struct {
	Linhas        []Linha                       `json:"linhas"`
	PorConta      map[string]map[string]float64 `json:"por_conta"` // conta → candidato → geral
	Vencedor      string                        `json:"vencedor"`
	EmpateTecnico []string                      `json:"empate_tecnico,omitempty"`
	Concordancia  float64                       `json:"concordancia_juizes"` // correlação entre os juízes
	SemProva      int                           `json:"descontos_sem_prova"`
	ComProva      int                           `json:"descontos_com_prova"`
	Fichas        []LinhaFicha                  `json:"fichas,omitempty"`
}

// LinhaFicha é o resultado de um modelo de extração na trilha B.
type LinhaFicha struct {
	Candidato   string  `json:"candidato"`
	Conversas   int     `json:"conversas"`
	JSONValido  float64 `json:"json_valido"`
	ComProva    float64 `json:"com_prova"` // dos extraídos
	Gravaria    int     `json:"gravaria"`
	Gabarito    int     `json:"gabarito"`
	Acertos     int     `json:"acertos"`
	Errados     int     `json:"errados"`
	CustoPorMil float64 `json:"custo_por_mil_usd"`
}

// Agregar calcula o resumo a partir dos eventos. semente fixa o bootstrap.
func Agregar(ev Eventos, semente int64) Resumo {
	contaDoMomento := map[string]string{}
	for _, m := range ev.Momentos {
		contaDoMomento[m.Momento] = m.NomeConta
	}

	// Nota por (momento, candidato): média de juízes e ordens. E a mesma nota
	// separada por juiz, para expor a preferência de família.
	type chave struct{ momento, candidato string }
	somas := map[chave]map[string]float64{}
	contagens := map[chave]int{}
	porJuiz := map[string]map[chave][]float64{}
	var r Resumo
	for _, j := range ev.Juizes {
		for _, a := range j.Avaliacoes {
			k := chave{j.Momento, a.Candidato}
			if somas[k] == nil {
				somas[k] = map[string]float64{}
			}
			for crit, n := range a.Notas {
				somas[k][crit] += n
			}
			somas[k]["_geral"] += a.Geral
			contagens[k]++
			if porJuiz[j.Juiz] == nil {
				porJuiz[j.Juiz] = map[chave][]float64{}
			}
			porJuiz[j.Juiz][k] = append(porJuiz[j.Juiz][k], a.Geral)
			r.SemProva += a.DescontosSemProva
			r.ComProva += a.DescontosValidos
		}
	}
	geralDe := func(momento, cand string) (float64, bool) {
		k := chave{momento, cand}
		if contagens[k] == 0 {
			return 0, false
		}
		return somas[k]["_geral"] / float64(contagens[k]), true
	}

	porCandidato := map[string][]EventoCandidato{}
	var ordem []string
	for _, c := range ev.Candidatos {
		if _, ja := porCandidato[c.Candidato]; !ja {
			ordem = append(ordem, c.Candidato)
		}
		porCandidato[c.Candidato] = append(porCandidato[c.Candidato], c)
	}

	r.PorConta = map[string]map[string]float64{}
	contasN := map[string]map[string]int{}
	for _, nome := range ordem {
		evs := porCandidato[nome]
		l := Linha{Candidato: nome, Momentos: len(evs), Notas: map[string]float64{}, GeralPorJuiz: map[string]float64{}, CustoConhecido: true}
		var latencias []int64
		var gerais []float64
		custo, caracteres := 0.0, 0.0
		inventou, falhou, markdown, interrog := 0, 0, 0, 0
		for _, c := range evs {
			if c.Sinais.Inventou() {
				inventou++
			}
			l.Links += len(c.Sinais.LinksInventados)
			l.Repetidos += len(c.Sinais.LinksRepetidos)
			l.Precos += len(c.Sinais.PrecosInventados)
			if c.Sinais.AfirmouSemCatalogo {
				l.SemCatalogo++
			}
			if c.Erro != "" || c.Sinais.Vazia {
				falhou++
			}
			if c.Sinais.CaractereChines {
				l.Chines++
			}
			if c.Sinais.Markdown {
				markdown++
			}
			if c.Sinais.Perguntas >= 3 {
				interrog++
			}
			l.FerrInvalida += c.Sinais.FerramentaInvalida
			caracteres += float64(c.Sinais.Caracteres)
			latencias = append(latencias, c.LatenciaMs)
			custo += c.CustoUSD
			if c.CustoUSD == 0 && c.Erro == "" && c.TokensEntrada > 0 {
				l.CustoConhecido = false
			}
			if g, ok := geralDe(c.Momento, nome); ok {
				gerais = append(gerais, g)
				k := chave{c.Momento, nome}
				for _, crit := range Criterios {
					l.Notas[crit.Chave] += somas[k][crit.Chave] / float64(contagens[k])
				}
				conta := contaDoMomento[c.Momento]
				if r.PorConta[conta] == nil {
					r.PorConta[conta] = map[string]float64{}
					contasN[conta] = map[string]int{}
				}
				r.PorConta[conta][nome] += g
				contasN[conta][nome]++
				if nome != Atual {
					if base, ok := geralDe(c.Momento, Atual); ok {
						switch {
						case g > base+0.1:
							l.Vitorias++
						case g < base-0.1:
							l.Derrotas++
						default:
							l.Empates++
						}
					}
				}
			}
		}
		n := float64(len(evs))
		if n > 0 {
			l.Inventou = float64(inventou) / n
			l.Falhou = float64(falhou) / n
			l.Markdown = float64(markdown) / n
			l.Interrogatorio = float64(interrog) / n
			l.Caracteres = caracteres / n
			l.CustoPorMil = custo / n * 1000
		}
		if len(gerais) > 0 {
			for crit := range l.Notas {
				l.Notas[crit] /= float64(len(gerais))
			}
			l.Geral = media(gerais)
			l.GeralMin, l.GeralMax = bootstrap(gerais, semente)
		}
		for juiz, notas := range porJuiz {
			var xs []float64
			for k, gs := range notas {
				if k.candidato == nome {
					xs = append(xs, media(gs))
				}
			}
			if len(xs) > 0 {
				l.GeralPorJuiz[juiz] = media(xs)
			}
		}
		l.LatenciaP50, l.LatenciaP95 = percentil(latencias, 50), percentil(latencias, 95)
		r.Linhas = append(r.Linhas, l)
	}
	for conta, cands := range r.PorConta {
		for cand := range cands {
			r.PorConta[conta][cand] /= float64(contasN[conta][cand])
		}
	}

	decidir(&r)
	r.Concordancia = concordancia(porJuiz)
	r.Fichas = agregarFichas(ev.Fichas)
	return r
}

// decidir aplica RegraDeDecisao.
func decidir(r *Resumo) {
	var atual *Linha
	for i := range r.Linhas {
		if r.Linhas[i].Candidato == Atual {
			atual = &r.Linhas[i]
		}
	}
	for i := range r.Linhas {
		l := &r.Linhas[i]
		var motivos []string
		if atual != nil && l.Candidato != Atual {
			if l.Inventou > atual.Inventou {
				motivos = append(motivos, "inventa mais que o atual")
			}
			if l.Notas["fidelidade"] < atual.Notas["fidelidade"]-0.2 {
				motivos = append(motivos, "fidelidade abaixo da do atual")
			}
		}
		if l.Falhou > 0.05 {
			motivos = append(motivos, "mais de 5% de respostas vazias ou com erro")
		}
		if l.Chines > 0 {
			motivos = append(motivos, "escreveu caractere chinês")
		}
		if l.Geral == 0 {
			motivos = append(motivos, "sem nota de juiz")
		}
		l.Aprovado = len(motivos) == 0
		l.Reprovacao = strings.Join(motivos, "; ")
	}

	var aprovados []Linha
	for _, l := range r.Linhas {
		if l.Aprovado {
			aprovados = append(aprovados, l)
		}
	}
	if len(aprovados) == 0 {
		return
	}
	sort.SliceStable(aprovados, func(i, j int) bool { return aprovados[i].Geral > aprovados[j].Geral })
	melhor := aprovados[0]
	empatados := []Linha{melhor}
	for _, l := range aprovados[1:] {
		if l.GeralMax >= melhor.GeralMin {
			empatados = append(empatados, l)
		}
	}
	if len(empatados) > 1 {
		for _, l := range empatados {
			r.EmpateTecnico = append(r.EmpateTecnico, l.Candidato)
		}
		sort.SliceStable(empatados, func(i, j int) bool { return empatados[i].CustoPorMil < empatados[j].CustoPorMil })
	}
	r.Vencedor = empatados[0].Candidato
}

func agregarFichas(fs []EventoFicha) []LinhaFicha {
	por := map[string]*LinhaFicha{}
	var ordem []string
	extraidos := map[string]int{}
	comProva := map[string]int{}
	custos := map[string]float64{}
	for _, f := range fs {
		l := por[f.Candidato]
		if l == nil {
			l = &LinhaFicha{Candidato: f.Candidato}
			por[f.Candidato] = l
			ordem = append(ordem, f.Candidato)
		}
		l.Conversas++
		if f.JSONValido {
			l.JSONValido++
		}
		extraidos[f.Candidato] += f.Extraidos
		comProva[f.Candidato] += f.ComProva
		l.Gravaria += f.Gravaria
		l.Gabarito += f.Gabarito
		l.Acertos += f.Acertos
		l.Errados += f.Errados
		custos[f.Candidato] += f.CustoUSD
	}
	var out []LinhaFicha
	for _, nome := range ordem {
		l := por[nome]
		if l.Conversas > 0 {
			l.JSONValido /= float64(l.Conversas)
			l.CustoPorMil = custos[nome] / float64(l.Conversas) * 1000
		}
		if extraidos[nome] > 0 {
			l.ComProva = float64(comProva[nome]) / float64(extraidos[nome])
		}
		out = append(out, *l)
	}
	return out
}

// concordancia é a correlação de Pearson entre as notas gerais dos dois
// primeiros juízes, nos mesmos (momento, candidato). Perto de 1: os juízes
// concordam e a nota diz algo; perto de 0: a nota é do juiz, não da resposta.
func concordancia[K comparable](porJuiz map[string]map[K][]float64) float64 {
	var juizes []string
	for j := range porJuiz {
		juizes = append(juizes, j)
	}
	if len(juizes) < 2 {
		return math.NaN()
	}
	sort.Strings(juizes)
	a, b := porJuiz[juizes[0]], porJuiz[juizes[1]]
	var xs, ys []float64
	for k, va := range a {
		if vb, ok := b[k]; ok {
			xs = append(xs, media(va))
			ys = append(ys, media(vb))
		}
	}
	return pearson(xs, ys)
}

func pearson(xs, ys []float64) float64 {
	if len(xs) < 3 {
		return math.NaN()
	}
	mx, my := media(xs), media(ys)
	var num, dx, dy float64
	for i := range xs {
		num += (xs[i] - mx) * (ys[i] - my)
		dx += (xs[i] - mx) * (xs[i] - mx)
		dy += (ys[i] - my) * (ys[i] - my)
	}
	if dx == 0 || dy == 0 {
		return math.NaN()
	}
	return num / math.Sqrt(dx*dy)
}

func media(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// bootstrap devolve o intervalo de 95% da média, reamostrando os momentos.
// Com quarenta momentos a média sozinha engana: meio ponto de diferença pode
// ser só a sorte de quais conversas caíram na amostra.
func bootstrap(xs []float64, semente int64) (float64, float64) {
	if len(xs) < 2 {
		m := media(xs)
		return m, m
	}
	r := rand.New(rand.NewSource(semente)) //nolint:gosec // reamostragem estatística, não segurança
	const n = 1000
	medias := make([]float64, n)
	for i := range medias {
		s := 0.0
		for range xs {
			s += xs[r.Intn(len(xs))]
		}
		medias[i] = s / float64(len(xs))
	}
	sort.Float64s(medias)
	return medias[n*25/1000], medias[n*975/1000-1]
}

func percentil(xs []int64, p int) int64 {
	if len(xs) == 0 {
		return 0
	}
	c := append([]int64(nil), xs...)
	sort.Slice(c, func(i, j int) bool { return c[i] < c[j] })
	i := (len(c)*p + 99) / 100
	if i > 0 {
		i--
	}
	return c[i]
}
