// Command banca-relatorio transforma a saída da banca de modelos (as linhas
// BANCA do varredura -banca, vindas do terminal ou do CloudWatch) na página
// do relatório. Não fala com banco nem com provedor: refazer o relatório nunca
// exige rodar a banca de novo.
//
// Uso:
//
//	aws logs tail ... | go run ./cmd/banca-relatorio -saida banca.html
//	go run ./cmd/banca-relatorio -entrada banca.log -saida banca.html
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/agenciabs7/kommohub/internal/banca"
)

func main() {
	entrada := flag.String("entrada", "", "arquivo com a saída da banca (vazio = entrada padrão)")
	saida := flag.String("saida", "banca.html", "onde escrever a página")
	flag.Parse()
	if err := rodar(*entrada, *saida); err != nil {
		fmt.Fprintln(os.Stderr, "banca-relatorio:", err)
		os.Exit(1)
	}
}

func rodar(entrada, saida string) error {
	var r io.Reader = os.Stdin
	if entrada != "" {
		f, err := os.Open(entrada) //nolint:gosec // o caminho é o que o operador passou na linha de comando
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	ev, ilegiveis, err := banca.LerEventos(r)
	if err != nil {
		return err
	}
	if len(ev.Candidatos) == 0 {
		return fmt.Errorf("nenhum evento da banca na entrada (%d linha(s) ilegível(is)) — a entrada tem as linhas que começam com BANCA?", ilegiveis)
	}
	dados := banca.MontarRelatorio(ev, ilegiveis)

	f, err := os.Create(saida) //nolint:gosec // idem: destino escolhido pelo operador
	if err != nil {
		return err
	}
	if err := banca.EscreverRelatorio(f, dados); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	fmt.Printf("%d momento(s), %d resposta(s), %d julgamento(s) → %s\n", len(ev.Momentos), len(ev.Candidatos), len(ev.Juizes), saida)
	for _, l := range dados.Resumo.Linhas {
		situacao := "aprovado"
		if !l.Aprovado {
			situacao = "reprovado: " + l.Reprovacao
		}
		fmt.Printf("  %-26s nota %.2f [%.2f–%.2f]  inventou %3.0f%%  US$ %.2f/1000  %s\n",
			l.Candidato, l.Geral, l.GeralMin, l.GeralMax, l.Inventou*100, l.CustoPorMil, situacao)
	}
	if dados.Resumo.Vencedor != "" {
		fmt.Println("vencedor pela regra:", dados.Resumo.Vencedor)
	}
	return nil
}
