package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// fusoPadraoDoPainel é o da coluna ai_agents.timezone: vale para a conta que
// ainda não tem agente — o operador está no mesmo país de qualquer forma.
const fusoPadraoDoPainel = "America/Sao_Paulo"

// fusoDoPainel é o relógio em que as datas dos filtros do painel são lidas:
// o do agente da conta, senão o padrão.
func (s *Servidor) fusoDoPainel(ctx context.Context, contaID uuid.UUID) *time.Location {
	if a, err := s.q().BuscarAgenteV1(ctx, contaID); err == nil && a.Timezone != "" {
		if loc, err := time.LoadLocation(a.Timezone); err == nil {
			return loc
		}
	}
	if loc, err := time.LoadLocation(fusoPadraoDoPainel); err == nil {
		return loc
	}
	return time.UTC
}

// diaNoFuso devolve o começo e o fim de um dia do CALENDÁRIO no fuso dado.
//
// A data do filtro ("de 23/09 até 23/09") é o dia de quem olha o painel, e o
// contrato a entrega como meia-noite em UTC. Lida assim, "até 23/09" acabava
// às 20:59:59 de Brasília: das 21h à meia-noite, toda conversa nova sumia da
// lista — a mensagem gravada, a IA respondendo, e o painel parado na última
// das 20h59. O começo tinha o mesmo desvio, trazendo as três horas finais da
// véspera.
//
// O fim é o instante anterior ao começo do dia seguinte: o banco guarda
// microssegundos, e um "23:59:59" deixaria de fora o último segundo do dia.
func diaNoFuso(data time.Time, loc *time.Location) (comeco, fim time.Time) {
	comeco = time.Date(data.Year(), data.Month(), data.Day(), 0, 0, 0, 0, loc)
	return comeco, comeco.AddDate(0, 0, 1).Add(-time.Microsecond)
}
