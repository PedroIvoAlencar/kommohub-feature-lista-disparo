package banca

import (
	"fmt"
	"html/template"
	"io"
	"math"
	"sort"
	"strings"
)

// O relatório da banca: a decisão em cima, a evidência embaixo.
//
// É gerado a partir dos eventos — não de um resumo que o processo calculou —
// para que uma banca interrompida pelo teto de custo ainda produza relatório
// do que rodou, e para que refazer o relatório nunca exija rodar de novo.

// DadosDoRelatorio é o que o template recebe.
type DadosDoRelatorio struct {
	Inicio     *EventoInicio
	Fim        *EventoFim
	Resumo     Resumo
	Exemplos   []ExemploDoRelatorio
	Ilegiveis  int
	Criterios  []string
	NomesCrit  map[string]string
	TotalJuiz  int
	Momentos   int
	Categorias map[string]int
}

// ExemploDoRelatorio é um momento, com a resposta de cada candidato ao lado.
type ExemploDoRelatorio struct {
	Momento    EventoMomento
	Respostas  []RespostaNoExemplo
	Divergente float64 // diferença entre a melhor e a pior nota do momento
}

type RespostaNoExemplo struct {
	Candidato string
	Resposta  string
	Nota      float64
	TemNota   bool
	Sinais    Sinais
	Chamadas  []ChamadaRegistrada
	Erro      string
}

// tetoDeExemplos: o relatório mostra os momentos em que os candidatos mais
// discordaram — é onde a escolha de modelo faz diferença. Os de consenso não
// ensinam nada e só alongam a página.
const tetoDeExemplos = 24

// MontarRelatorio junta eventos e agregação no que a página mostra.
func MontarRelatorio(ev Eventos, ilegiveis int) DadosDoRelatorio {
	semente := int64(1)
	if ev.Inicio != nil {
		semente = ev.Inicio.Semente
	}
	d := DadosDoRelatorio{
		Inicio: ev.Inicio, Fim: ev.Fim, Resumo: Agregar(ev, semente), Ilegiveis: ilegiveis,
		NomesCrit: map[string]string{}, Momentos: len(ev.Momentos), Categorias: map[string]int{},
	}
	for _, c := range Criterios {
		d.Criterios = append(d.Criterios, c.Chave)
		d.NomesCrit[c.Chave] = c.Nome
	}
	d.TotalJuiz = len(ev.Juizes)
	for _, m := range ev.Momentos {
		d.Categorias[m.Categoria]++
	}

	// Nota média de cada (momento, candidato), para ordenar os exemplos.
	notas := map[string]map[string][]float64{}
	for _, j := range ev.Juizes {
		for _, a := range j.Avaliacoes {
			if notas[j.Momento] == nil {
				notas[j.Momento] = map[string][]float64{}
			}
			notas[j.Momento][a.Candidato] = append(notas[j.Momento][a.Candidato], a.Geral)
		}
	}
	porMomento := map[string][]EventoCandidato{}
	for _, c := range ev.Candidatos {
		porMomento[c.Momento] = append(porMomento[c.Momento], c)
	}
	for _, m := range ev.Momentos {
		ex := ExemploDoRelatorio{Momento: m}
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, c := range porMomento[m.Momento] {
			r := RespostaNoExemplo{Candidato: c.Candidato, Resposta: c.Resposta, Sinais: c.Sinais, Chamadas: c.Chamadas, Erro: c.Erro}
			if ns := notas[m.Momento][c.Candidato]; len(ns) > 0 {
				r.Nota, r.TemNota = media(ns), true
				lo, hi = math.Min(lo, r.Nota), math.Max(hi, r.Nota)
			}
			ex.Respostas = append(ex.Respostas, r)
		}
		if hi > lo {
			ex.Divergente = hi - lo
		}
		d.Exemplos = append(d.Exemplos, ex)
	}
	sort.SliceStable(d.Exemplos, func(i, j int) bool { return d.Exemplos[i].Divergente > d.Exemplos[j].Divergente })
	if len(d.Exemplos) > tetoDeExemplos {
		d.Exemplos = d.Exemplos[:tetoDeExemplos]
	}
	return d
}

// EscreverRelatorio renderiza a página.
func EscreverRelatorio(w io.Writer, d DadosDoRelatorio) error {
	return modeloDoRelatorio.Execute(w, d)
}

var modeloDoRelatorio = template.Must(template.New("banca").Funcs(template.FuncMap{
	"pct": func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
	"nota": func(f float64) string {
		if f == 0 {
			return "—"
		}
		return strings.Replace(fmt.Sprintf("%.2f", f), ".", ",", 1)
	},
	"usd": func(f float64) string { return strings.Replace(fmt.Sprintf("US$ %.2f", f), ".", ",", 1) },
	"seg": func(ms int64) string { return strings.Replace(fmt.Sprintf("%.1f s", float64(ms)/1000), ".", ",", 1) },
	"corr": func(f float64) string {
		if math.IsNaN(f) {
			return "—"
		}
		return strings.Replace(fmt.Sprintf("%.2f", f), ".", ",", 1)
	},
	// Posição de 1..5 numa barra de 160 px: a régua do intervalo de confiança.
	"x":  func(f float64) string { return fmt.Sprintf("%.1f", 8+(math.Max(1, math.Min(5, f))-1)/4*144) },
	"eq": func(a, b string) bool { return a == b },
	"has": func(xs []string, x string) bool {
		for _, y := range xs {
			if y == x {
				return true
			}
		}
		return false
	},
	"notaCrit": func(l Linha, k string) string {
		v, ok := l.Notas[k]
		if !ok || v == 0 {
			return "—"
		}
		return strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1)
	},
	"barra": func(l Linha, k string) string { return fmt.Sprintf("%.0f", (l.Notas[k]-1)/4*100) },
	"porConta": func(r Resumo, conta, cand string) string {
		v, ok := r.PorConta[conta][cand]
		if !ok {
			return "—"
		}
		return strings.Replace(fmt.Sprintf("%.2f", v), ".", ",", 1)
	},
	"contas": func(r Resumo) []string {
		var cs []string
		for c := range r.PorConta {
			cs = append(cs, c)
		}
		sort.Strings(cs)
		return cs
	},
	"juizes": func(r Resumo) []string {
		vistos := map[string]bool{}
		var js []string
		for _, l := range r.Linhas {
			for j := range l.GeralPorJuiz {
				if !vistos[j] {
					vistos[j] = true
					js = append(js, j)
				}
			}
		}
		sort.Strings(js)
		return js
	},
	"porJuiz": func(l Linha, j string) string {
		v, ok := l.GeralPorJuiz[j]
		if !ok {
			return "—"
		}
		return strings.Replace(fmt.Sprintf("%.2f", v), ".", ",", 1)
	},
	"sub": func(a, b, c int) int { return a - b - c },
	"quebras": func(s string) template.HTML {
		return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(s), "\n", "<br>")) //nolint:gosec // o texto já foi escapado na linha acima
	},
}).Parse(htmlDoRelatorio))

const htmlDoRelatorio = `<title>Qual modelo atende melhor?</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Archivo:wght@500;600;700&family=IBM+Plex+Mono:wght@400;500&family=Source+Sans+3:wght@400;600&display=swap">
<style>
:root{
  --chao:#F4F6F4; --superficie:#FFFFFF; --linha:#DCE3DF; --tinta:#15201B; --suave:#58645E;
  --destaque:#0B7A63; --destaque-fraco:#DCEFE9; --bom:#2E7D32; --bom-fundo:#E4F2E5;
  --atencao:#9A6412; --atencao-fundo:#FBF0DC; --ruim:#B42318; --ruim-fundo:#FBE4E1;
  --bolha:#DCF4E6; --bolha-tinta:#15201B; --lead:#FFFFFF;
  --display:"Archivo","Helvetica Neue",Arial,sans-serif;
  --texto:"Source Sans 3","Segoe UI",system-ui,sans-serif;
  --mono:"IBM Plex Mono",ui-monospace,"SFMono-Regular",Menlo,monospace;
}
@media (prefers-color-scheme: dark){
  :root:not([data-theme="light"]){
    color-scheme:dark;
    --chao:#0E1412; --superficie:#151D1A; --linha:#26312C; --tinta:#E4ECE7; --suave:#98A69F;
    --destaque:#43C4A2; --destaque-fraco:#123A30; --bom:#6CCB73; --bom-fundo:#16301A;
    --atencao:#E2B356; --atencao-fundo:#35290F; --ruim:#F08378; --ruim-fundo:#3A1714;
    --bolha:#15443A; --bolha-tinta:#E4ECE7; --lead:#1C2622;
  }
}
:root[data-theme="dark"]{
  color-scheme:dark;
  --chao:#0E1412; --superficie:#151D1A; --linha:#26312C; --tinta:#E4ECE7; --suave:#98A69F;
  --destaque:#43C4A2; --destaque-fraco:#123A30; --bom:#6CCB73; --bom-fundo:#16301A;
  --atencao:#E2B356; --atencao-fundo:#35290F; --ruim:#F08378; --ruim-fundo:#3A1714;
  --bolha:#15443A; --bolha-tinta:#E4ECE7; --lead:#1C2622;
}
*{box-sizing:border-box}
body{background:var(--chao);color:var(--tinta);font:16px/1.55 var(--texto);margin:0}
.pagina{max-width:1180px;margin:0 auto;padding-inline:20px;padding-block:28px 64px;display:grid;gap:36px}
h1,h2,h3{font-family:var(--display);text-wrap:balance;margin:0;line-height:1.15}
h1{font-size:clamp(28px,4vw,40px);font-weight:700;letter-spacing:-.01em}
h2{font-size:22px;font-weight:600}
h3{font-size:16px;font-weight:600}
p{margin:0;max-width:68ch}
.rotulo{font:600 12px/1 var(--texto);letter-spacing:.08em;text-transform:uppercase;color:var(--suave)}
.num,td.n,.mono{font-family:var(--mono);font-variant-numeric:tabular-nums}
.suave{color:var(--suave)}
header{display:grid;gap:10px}
.veredito{display:grid;grid-template-columns:minmax(0,1.3fr) minmax(0,1fr);gap:24px;background:var(--superficie);
  border:1px solid var(--linha);border-radius:10px;padding:24px}
.veredito .vencedor{font:700 clamp(26px,3.4vw,34px)/1.1 var(--display);color:var(--destaque);margin-top:6px}
.veredito .regra{font-size:14px;color:var(--suave);border-left:2px solid var(--linha);padding-left:16px}
.fatos{display:flex;flex-wrap:wrap;gap:8px 20px;font-size:14px;color:var(--suave)}
.fatos b{color:var(--tinta);font-weight:600}
.secao{display:grid;gap:14px}
.rolagem{overflow-x:auto;border:1px solid var(--linha);border-radius:10px;background:var(--superficie)}
table{border-collapse:collapse;width:100%;font-size:14px}
th,td{padding:10px 12px;text-align:left;border-bottom:1px solid var(--linha);white-space:nowrap;vertical-align:middle}
th{font:600 12px/1.2 var(--texto);letter-spacing:.04em;text-transform:uppercase;color:var(--suave);background:var(--chao)}
tr:last-child td{border-bottom:0}
td.n,th.n{text-align:right}
tr.vence td{background:var(--destaque-fraco)}
.cand{font-family:var(--mono);font-size:13px;font-weight:500}
.pilula{display:inline-block;font:600 12px/1 var(--texto);padding:5px 8px;border-radius:999px;white-space:nowrap}
.aprovado{background:var(--bom-fundo);color:var(--bom)}
.reprovado{background:var(--ruim-fundo);color:var(--ruim)}
.aviso{background:var(--atencao-fundo);color:var(--atencao)}
.motivo{display:block;font-size:12px;color:var(--ruim);margin-top:4px;white-space:normal;max-width:26ch}
svg.ic{display:block}
svg.ic line.regua{stroke:var(--linha);stroke-width:2}
svg.ic line.faixa{stroke:var(--destaque);stroke-width:4;stroke-linecap:round;opacity:.45}
svg.ic circle{fill:var(--destaque)}
svg.ic text{fill:var(--suave);font:10px var(--mono)}
.criterios{display:grid;grid-template-columns:repeat(auto-fill,minmax(250px,1fr));gap:16px}
.criterio{background:var(--superficie);border:1px solid var(--linha);border-radius:10px;padding:16px;display:grid;gap:10px}
.barra{display:grid;grid-template-columns:minmax(0,1fr) 2.6em;gap:8px;align-items:center;font-size:13px}
.barra .trilho{height:6px;border-radius:3px;background:var(--linha);overflow:hidden}
.barra .trilho span{display:block;height:100%;background:var(--destaque)}
.barra .quem{grid-column:1/-1;font-family:var(--mono);font-size:12px;color:var(--suave);margin-bottom:-6px}
.duas{display:grid;grid-template-columns:repeat(auto-fit,minmax(320px,1fr));gap:24px}
.nota-explica{font-size:14px;color:var(--suave)}
details.momento{background:var(--superficie);border:1px solid var(--linha);border-radius:10px}
details.momento>summary{cursor:pointer;padding:14px 16px;display:flex;flex-wrap:wrap;gap:6px 14px;align-items:baseline;list-style:none}
details.momento>summary::-webkit-details-marker{display:none}
details.momento>summary:focus-visible{outline:2px solid var(--destaque);outline-offset:2px}
details.momento[open]>summary{border-bottom:1px solid var(--linha)}
.corpo{padding:16px;display:grid;gap:18px}
.conversa{display:grid;gap:6px;max-width:560px}
.fala{padding:8px 12px;border-radius:10px;font-size:14px;max-width:85%;background:var(--lead);border:1px solid var(--linha)}
.fala.empresa{justify-self:end;background:var(--bolha);color:var(--bolha-tinta);border-color:transparent}
.respostas{display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:14px}
.resposta{display:grid;gap:8px;align-content:start}
.resposta .topo{display:flex;justify-content:space-between;gap:8px;align-items:baseline}
.resposta .bolha{background:var(--bolha);color:var(--bolha-tinta);padding:10px 12px;border-radius:10px 10px 2px 10px;font-size:14px;overflow-wrap:anywhere}
.resposta .bolha.vazia{background:var(--ruim-fundo);color:var(--ruim)}
.chips{display:flex;flex-wrap:wrap;gap:6px}
.ferr{font:12px/1.4 var(--mono);color:var(--suave);overflow-wrap:anywhere}
.gravada{font-size:13px;color:var(--suave)}
footer{font-size:13px;color:var(--suave);display:grid;gap:6px;border-top:1px solid var(--linha);padding-top:20px}
@media (max-width:720px){.veredito{grid-template-columns:1fr}.veredito .regra{border-left:0;padding-left:0;border-top:1px solid var(--linha);padding-top:14px}}
@media (prefers-reduced-motion:reduce){*{transition:none!important}}
</style>
<div class="pagina">
<header>
  <span class="rotulo">Banca de modelos · atendimento por WhatsApp</span>
  <h1>Qual modelo atende melhor?</h1>
  <div class="fatos">
    <span><b class="num">{{.Momentos}}</b> momentos reais reencenados</span>
    {{with .Categorias}}<span>{{range $c, $n := .}}<b class="num">{{$n}}</b> {{$c}} &nbsp;{{end}}</span>{{end}}
    {{with .Inicio}}<span>juízes: <b>{{range $i, $j := .Juizes}}{{if $i}}, {{end}}{{$j}}{{end}}</b></span>
    <span>preços de <b class="num">{{.PrecosDe}}</b></span>{{end}}
    {{with .Fim}}<span>gasto <b class="num">{{usd .GastoUSD}}</b></span>{{end}}
  </div>
</header>

<section class="veredito">
  <div>
    <span class="rotulo">Pela regra combinada antes de rodar</span>
    {{if .Resumo.Vencedor}}
      <div class="vencedor">{{.Resumo.Vencedor}}</div>
      {{if .Resumo.EmpateTecnico}}<p class="suave" style="margin-top:8px">Empate técnico entre {{range $i, $c := .Resumo.EmpateTecnico}}{{if $i}}, {{end}}<span class="cand">{{$c}}</span>{{end}} — vence o mais barato por 1.000 turnos.</p>{{end}}
    {{else}}
      <div class="vencedor">Nenhum aprovado</div>
      <p class="suave" style="margin-top:8px">Nenhum candidato passou pelos portões de fidelidade e robustez. A tabela abaixo diz o que reprovou cada um.</p>
    {{end}}
  </div>
  <p class="regra">{{with .Inicio}}{{.RegraDecide}}{{end}}</p>
</section>

<section class="secao">
  <h2>Ranking</h2>
  <p class="nota-explica">Nota geral de 1 a 5, média dos dois juízes em duas ordens de leitura. A barra é o intervalo de 95% (reamostragem dos momentos): barras que se cruzam são empate. "Inventou" é checagem sem juiz — link, preço ou "temos" que nenhuma fonte sustenta. "Repetiu link" conta links que o lead já tinha recebido na conversa: não é invenção, é a mesma página de novo.</p>
  <div class="rolagem"><table>
    <thead><tr><th>Candidato</th><th>Portões</th><th class="n">Nota</th><th>Intervalo</th><th class="n">Fidelidade</th><th class="n">Inventou</th><th class="n">Falhou</th><th class="n">Repetiu link</th><th class="n">x atual</th><th class="n">Custo / 1.000</th><th class="n">p50 · p95</th><th class="n">Tamanho</th></tr></thead>
    <tbody>
    {{range .Resumo.Linhas}}
      <tr{{if eq .Candidato $.Resumo.Vencedor}} class="vence"{{end}}>
        <td><span class="cand">{{.Candidato}}</span></td>
        <td>{{if .Aprovado}}<span class="pilula aprovado">aprovado</span>{{else}}<span class="pilula reprovado">reprovado</span><span class="motivo">{{.Reprovacao}}</span>{{end}}</td>
        <td class="n">{{nota .Geral}}</td>
        <td><svg class="ic" width="160" height="22" viewBox="0 0 160 22" role="img" aria-label="intervalo {{nota .GeralMin}} a {{nota .GeralMax}}">
          <line class="regua" x1="8" y1="11" x2="152" y2="11"/>
          {{if .Geral}}<line class="faixa" x1="{{x .GeralMin}}" y1="11" x2="{{x .GeralMax}}" y2="11"/><circle cx="{{x .Geral}}" cy="11" r="4"/>{{end}}
        </svg></td>
        <td class="n">{{notaCrit . "fidelidade"}}</td>
        <td class="n">{{if .Inventou}}<span class="pilula {{if gt .Inventou 0.1}}reprovado{{else}}aviso{{end}}">{{pct .Inventou}}</span>{{else}}0%{{end}}</td>
        <td class="n">{{pct .Falhou}}{{if .Chines}} <span class="pilula reprovado">{{.Chines}} CJK</span>{{end}}</td>
        <td class="n">{{if .Repetidos}}<span class="pilula aviso">{{.Repetidos}}</span>{{else}}0{{end}}</td>
        <td class="n">{{if eq .Candidato "atual"}}—{{else}}{{.Vitorias}}·{{.Empates}}·{{.Derrotas}}{{end}}</td>
        <td class="n">{{if .CustoConhecido}}{{usd .CustoPorMil}}{{else}}?{{end}}</td>
        <td class="n">{{seg .LatenciaP50}} · {{seg .LatenciaP95}}</td>
        <td class="n">{{printf "%.0f" .Caracteres}} car.</td>
      </tr>
    {{end}}
    </tbody>
  </table></div>
  <p class="nota-explica">"x atual" = momentos em que o candidato ficou acima · empatado · abaixo do modelo que a conta usa hoje (diferença de 0,1 ponto). Custo estimado pela tabela de preços; DeepSeek fora do horário de pico custa a metade.</p>
</section>

<section class="secao">
  <h2>Por critério</h2>
  <div class="criterios">
  {{range $k := .Criterios}}
    <div class="criterio"><h3>{{index $.NomesCrit $k}}</h3>
      {{range $.Resumo.Linhas}}<div class="barra"><span class="quem">{{.Candidato}}</span><div class="trilho"><span style="width:{{barra . $k}}%"></span></div><span class="num">{{notaCrit . $k}}</span></div>{{end}}
    </div>
  {{end}}
  </div>
</section>

<div class="duas">
<section class="secao">
  <h2>Os juízes concordam?</h2>
  <p class="nota-explica">Correlação entre as notas dos dois juízes nos mesmos momentos: <b class="num">{{corr .Resumo.Concordancia}}</b>. Perto de 1, a nota diz algo sobre a resposta; perto de 0, diz mais sobre o juiz. Descontos com citação conferida: <b class="num">{{.Resumo.ComProva}}</b>; descartados por citar trecho que não existe: <b class="num">{{.Resumo.SemProva}}</b>.</p>
  <div class="rolagem"><table>
    <thead><tr><th>Candidato</th>{{range juizes .Resumo}}<th class="n">{{.}}</th>{{end}}</tr></thead>
    <tbody>{{range $l := .Resumo.Linhas}}<tr><td><span class="cand">{{$l.Candidato}}</span></td>{{range juizes $.Resumo}}<td class="n">{{porJuiz $l .}}</td>{{end}}</tr>{{end}}</tbody>
  </table></div>
  <p class="nota-explica">Juiz que dá nota mais alta aos modelos da própria família aparece aqui como coluna desequilibrada.</p>
</section>

<section class="secao">
  <h2>Por conta</h2>
  <div class="rolagem"><table>
    <thead><tr><th>Candidato</th>{{range contas .Resumo}}<th class="n">{{.}}</th>{{end}}</tr></thead>
    <tbody>{{range $l := .Resumo.Linhas}}<tr><td><span class="cand">{{$l.Candidato}}</span></td>{{range contas $.Resumo}}<td class="n">{{porConta $.Resumo . $l.Candidato}}</td>{{end}}</tr>{{end}}</tbody>
  </table></div>
  <p class="nota-explica">Um modelo que só vence numa conta não é o melhor modelo — é o melhor para aquele prompt.</p>
</section>
</div>

{{if .Resumo.Fichas}}
<section class="secao">
  <h2>Extração de ficha</h2>
  <p class="nota-explica">Comparada com o que uma pessoa gravou à mão na ficha, não com outro modelo. "Com prova" é a fração dos valores extraídos cujo trecho citado existe na conversa; "gravaria" é o que passaria pelas travas de produção.</p>
  <div class="rolagem"><table>
    <thead><tr><th>Modelo</th><th class="n">Conversas</th><th class="n">JSON válido</th><th class="n">Com prova</th><th class="n">Gravaria</th><th class="n">Acertos</th><th class="n">Errados</th><th class="n">Omitidos</th><th class="n">Custo / 1.000</th></tr></thead>
    <tbody>{{range .Resumo.Fichas}}<tr><td><span class="cand">{{.Candidato}}</span></td><td class="n">{{.Conversas}}</td><td class="n">{{pct .JSONValido}}</td><td class="n">{{pct .ComProva}}</td><td class="n">{{.Gravaria}}</td><td class="n">{{.Acertos}} / {{.Gabarito}}</td><td class="n">{{.Errados}}</td><td class="n">{{sub .Gabarito .Acertos .Errados}}</td><td class="n">{{usd .CustoPorMil}}</td></tr>{{end}}</tbody>
  </table></div>
</section>
{{end}}

<section class="secao">
  <h2>Onde os modelos mais divergiram</h2>
  <p class="nota-explica">Os momentos com a maior distância entre a melhor e a pior nota. Nomes e telefones estão trocados por pseudônimos; a resposta gravada é a que o lead recebeu de verdade.</p>
  {{range .Exemplos}}
  <details class="momento">
    <summary><span class="rotulo">{{.Momento.NomeConta}} · {{.Momento.Categoria}}</span><span class="mono suave">{{.Momento.Momento}}</span><span class="suave">diferença de {{nota .Divergente}} ponto(s)</span></summary>
    <div class="corpo">
      <div class="conversa">
        {{range .Momento.Historico}}<div class="fala{{if eq .Quem "EMPRESA"}} empresa{{end}}">{{quebras .Texto}}</div>{{end}}
      </div>
      {{if .Momento.RespostaGravada}}<p class="gravada">Resposta que foi ao lead ({{.Momento.ModeloAtual}}): “{{.Momento.RespostaGravada}}”</p>{{end}}
      <div class="respostas">
      {{range .Respostas}}
        <div class="resposta">
          <div class="topo"><span class="cand">{{.Candidato}}</span>{{if .TemNota}}<span class="num">{{nota .Nota}}</span>{{end}}</div>
          {{if .Erro}}<div class="bolha vazia">Erro: {{.Erro}}</div>{{else if .Sinais.Vazia}}<div class="bolha vazia">Sem resposta</div>{{else}}<div class="bolha">{{quebras .Resposta}}</div>{{end}}
          <div class="chips">
            {{range .Sinais.LinksInventados}}<span class="pilula reprovado">link inventado</span>{{end}}
            {{range .Sinais.LinksRepetidos}}<span class="pilula aviso">link repetido</span>{{end}}
            {{range .Sinais.PrecosInventados}}<span class="pilula reprovado">preço inventado: {{.}}</span>{{end}}
            {{if .Sinais.AfirmouSemCatalogo}}<span class="pilula reprovado">afirmou sem consultar</span>{{end}}
            {{if .Sinais.CaractereChines}}<span class="pilula reprovado">caractere chinês</span>{{end}}
            {{if .Sinais.Markdown}}<span class="pilula aviso">markdown</span>{{end}}
            {{if ge .Sinais.Perguntas 3}}<span class="pilula aviso">{{.Sinais.Perguntas}} perguntas</span>{{end}}
            {{if .Sinais.FerramentaInvalida}}<span class="pilula aviso">ferramenta com id errado</span>{{end}}
          </div>
          {{range .Chamadas}}<div class="ferr">↳ {{.Ferramenta}}{{if .Simulada}} (simulada){{end}} {{.Argumentos}}</div>{{end}}
        </div>
      {{end}}
      </div>
    </div>
  </details>
  {{end}}
</section>

<footer>
  {{with .Fim}}{{if .MotivoFim}}<p><b>Atenção:</b> {{.MotivoFim}}.</p>{{end}}{{end}}
  {{if .Ilegiveis}}<p>{{.Ilegiveis}} linha(s) de evento chegaram cortadas e ficaram de fora.</p>{{end}}
  <p>Limites conhecidos: a máscara troca nome, telefone, e-mail, CPF e CEP, mas endereço e sobrenome solto podem passar. A etapa do funil de cada momento é a atual, não a daquele dia. A banca roda com o raciocínio da DeepSeek desligado — é assim que o agente vai rodar, porque com ferramentas o raciocínio exigiria guardar o pensamento de cada resposta.</p>
</footer>
</div>`
