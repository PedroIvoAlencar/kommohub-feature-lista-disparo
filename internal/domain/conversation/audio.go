package conversation

import (
	"bytes"
	"encoding/binary"
)

// DuracaoDeAudio lê do próprio arquivo quantos segundos ele dura.
//
// Fecha a lacuna 9: a v1 exibia "0:19" fixo embaixo de toda nota de voz, o que
// é pior do que não exibir nada — quem vê o número acredita nele.
//
// Só o Ogg é lido, e de propósito: o WhatsApp entrega nota de voz em ogg/opus
// em praticamente todo aparelho, e ler a duração dele custa um salto para o fim
// do arquivo. Para os outros formatos devolve 0, e quem chama usa a duração que
// o navegador mediu na gravação — que é mais confiável do que qualquer coisa
// que a gente adivinhe aqui.
func DuracaoDeAudio(dados []byte) int {
	seg := duracaoOgg(dados)
	if seg < 0 || seg > 24*3600 {
		return 0 // arquivo corrompido diz qualquer coisa; melhor não dizer nada
	}
	return seg
}

// duracaoOgg lê a posição de granulação da ÚLTIMA página do fluxo.
//
// No Ogg, cada página carrega quantas amostras já foram decodificadas até ali;
// a da última página é o total. No Opus a taxa é sempre 48 kHz, seja qual for a
// que o microfone gravou — é o que a especificação fixa para a granulação.
//
// A busca vai de trás para frente porque a última página é o que interessa, e
// só nos últimos 64 KB: página de Ogg é de poucos KB, então quem não achou aí
// não tem um fim de arquivo válido para achar.
func duracaoOgg(dados []byte) int {
	const (
		assinatura  = "OggS"
		taxaDoOpus  = 48000
		janelaDoFim = 64 << 10
	)
	if len(dados) < 27 || !bytes.HasPrefix(dados, []byte(assinatura)) {
		return 0
	}

	inicio := 0
	if len(dados) > janelaDoFim {
		inicio = len(dados) - janelaDoFim
	}
	cauda := dados[inicio:]

	ultima := bytes.LastIndex(cauda, []byte(assinatura))
	for ultima >= 0 {
		// O cabeçalho da página tem 27 bytes: "OggS", versão, flags e, no
		// deslocamento 6, a granulação em 8 bytes little-endian.
		if ultima+14 <= len(cauda) {
			granulacao := binary.LittleEndian.Uint64(cauda[ultima+6 : ultima+14])
			if granulacao > 0 && granulacao < 1<<62 {
				return int(granulacao / taxaDoOpus)
			}
		}
		// Granulação zero é página de cabeçalho ou continuação: volta mais uma.
		anterior := bytes.LastIndex(cauda[:ultima], []byte(assinatura))
		if anterior == ultima {
			break
		}
		ultima = anterior
	}
	return 0
}
