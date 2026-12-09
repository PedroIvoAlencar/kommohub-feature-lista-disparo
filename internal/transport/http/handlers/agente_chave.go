package handlers

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// A chave da OpenAI que o agente usa, e de onde ela vem.
//
// O produto sempre disse que existe uma chave da PLATAFORMA para a conta que
// não tem a sua: o painel exibe a origem "global", o contrato tem
// CredentialSource com esse valor, e a documentação do credencial.Servico fala
// dela. Só que ela nunca foi ligada — OPENAI_API_KEY era declarada na config e
// não era lida em lugar nenhum.
//
// O efeito disso foi um cliente inteiro mudo por dias: conta criada pelo
// assistente (que só pede nome e cor) não tem chave própria, o turno abortava
// em ErrSemChave, e esse erro era o único que o log NÃO registrava. Ninguém
// tinha como descobrir — nem o cliente na tela, nem nós no CloudWatch.

// chaveOpenAI devolve a chave que esta conta usa: a dela, e na falta a da
// plataforma. Sem nenhuma das duas, agent.ErrSemChave.
//
// Devolve também de onde ela veio, porque quem chama precisa dizer isso: o
// consumo na chave da agência é o que ela cobra de volta do cliente, e uma
// conta gastando sem ninguém saber de quem é a conta é o pior dos dois mundos.
func (s *Servidor) chaveOpenAI(ctx context.Context, contaID uuid.UUID) (chave string, daPlataforma bool, err error) {
	if s.credenciais == nil {
		if s.chaveDaPlataforma != "" {
			return s.chaveDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChave
	}
	chave, err = s.credenciais.OpenAI(ctx, contaID)
	switch {
	case err == nil && chave != "":
		return chave, false, nil
	case errors.Is(err, credencial.ErrNaoConfigurada) || (err == nil && chave == ""):
		if s.chaveDaPlataforma != "" {
			return s.chaveDaPlataforma, true, nil
		}
		return "", false, agent.ErrSemChave
	default:
		// Falha de decifra é outra coisa: a chave EXISTE e não abriu. Cair na
		// da plataforma esconderia um problema de cifra atrás de uma conta que
		// "funciona" — e a cobrança iria para a agência sem ninguém notar.
		return "", false, err
	}
}
