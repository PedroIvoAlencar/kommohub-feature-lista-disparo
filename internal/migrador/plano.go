package migrador

import (
	"sort"
	"time"
)

// Registro é uma linha de migracoes_aplicadas: o que rodou neste banco.
type Registro struct {
	Versao      int
	Nome        string
	Checksum    string
	AplicadaEm  time.Time
	DuracaoMs   int
	AplicadaPor string
}

// Situacao de uma migration num banco.
type Situacao string

const (
	Aplicada Situacao = "aplicada"
	Pendente Situacao = "pendente"
	// Alterada: o arquivo mudou depois de rodar neste banco. O migrador para
	// tudo — ver Migracao.Checksum.
	Alterada Situacao = "alterada"
)

// ItemDoPlano é uma migration do binário e o que ela é neste banco.
type ItemDoPlano struct {
	Migracao
	Situacao Situacao
	Registro *Registro
}

// Plano é o estado de um banco diante das migrations do binário.
type Plano struct {
	Itens []ItemDoPlano
	// Desconhecidas estão no banco e não no binário: o banco já passou por
	// um migrador MAIS NOVO. Não é erro — subir código mais antigo sobre um
	// schema aditivo funciona —, mas quem lê o status precisa saber.
	Desconhecidas []Registro
}

// Montar cruza as migrations do binário com os registros do banco. É função
// pura: a decisão inteira do que roda cabe numa tabela de teste.
func Montar(migracoes []Migracao, aplicadas map[int]Registro) Plano {
	var p Plano
	conhecidas := map[int]bool{}
	for _, m := range migracoes {
		conhecidas[m.Versao] = true
		item := ItemDoPlano{Migracao: m, Situacao: Pendente}
		if r, ok := aplicadas[m.Versao]; ok {
			reg := r
			item.Registro = &reg
			item.Situacao = Aplicada
			if r.Checksum != m.Checksum {
				item.Situacao = Alterada
			}
		}
		p.Itens = append(p.Itens, item)
	}
	for v, r := range aplicadas {
		if !conhecidas[v] {
			p.Desconhecidas = append(p.Desconhecidas, r)
		}
	}
	sort.Slice(p.Desconhecidas, func(i, j int) bool { return p.Desconhecidas[i].Versao < p.Desconhecidas[j].Versao })
	return p
}

// Pendentes são as que vão rodar, em ordem.
func (p Plano) Pendentes() []Migracao {
	var out []Migracao
	for _, it := range p.Itens {
		if it.Situacao == Pendente {
			out = append(out, it.Migracao)
		}
	}
	return out
}

// Alteradas são as que impedem o migrador de seguir.
func (p Plano) Alteradas() []ItemDoPlano {
	var out []ItemDoPlano
	for _, it := range p.Itens {
		if it.Situacao == Alterada {
			out = append(out, it)
		}
	}
	return out
}
