package conversation

import (
	"encoding/binary"
	"testing"
)

// paginaOgg monta o cabeçalho de uma página de Ogg com a granulação pedida. O
// corpo não importa para a leitura da duração; o cabeçalho, sim.
func paginaOgg(granulacao uint64) []byte {
	p := make([]byte, 27)
	copy(p, "OggS")
	binary.LittleEndian.PutUint64(p[6:14], granulacao)
	return p
}

// TestDuracaoDeAudioLeDoArquivo: a duração sai do arquivo, não de um chute.
// É a lacuna 9 — a v1 escrevia "0:19" embaixo de todo áudio, inclusive os de
// dois segundos e os de dois minutos.
func TestDuracaoDeAudioLeDoArquivo(t *testing.T) {
	// 48.000 amostras por segundo é o que o Opus fixa: 7 segundos de fala.
	arquivo := append(paginaOgg(0), paginaOgg(0)...) // cabeçalhos do Opus
	arquivo = append(arquivo, paginaOgg(7*48000)...)

	if got := DuracaoDeAudio(arquivo); got != 7 {
		t.Errorf("duração = %ds, queria 7s", got)
	}
}

// TestDuracaoDeAudioNaoInventa: sem um Ogg legível, devolver 0 é a resposta
// honesta — quem chama usa a duração que o navegador mediu, e a tela que recebe
// 0 esconde o número em vez de exibir um errado.
func TestDuracaoDeAudioNaoInventa(t *testing.T) {
	casos := map[string][]byte{
		"vazio":          nil,
		"curto demais":   []byte("OggS"),
		"não é ogg":      []byte("RIFF....WAVEfmt qualquer coisa aqui dentro do arquivo"),
		"só cabeçalhos":  append(paginaOgg(0), paginaOgg(0)...),
		"granulação bur": paginaOgg(1 << 62),
	}
	for nome, dados := range casos {
		if got := DuracaoDeAudio(dados); got != 0 {
			t.Errorf("%s: duração = %ds, queria 0", nome, got)
		}
	}
}
