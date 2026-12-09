// Package protocolo é o contrato entre o núcleo do KommoHub e os serviços de
// integração (um binário por plataforma: Mercado Livre, …). É o ÚNICO código
// que os dois lados dividem: tipos que viajam no fio, a assinatura e os
// códigos de erro. Os dois lados compilam contra as mesmas structs, então o
// formato não tem como divergir em silêncio — e as fixtures em testdata/ são
// o teste de contrato de cada lado.
//
// Só depende da biblioteca padrão e de uuid, de propósito: um serviço de
// integração não deve arrastar o núcleo para dentro do binário dele.
package protocolo

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cabeçalhos da assinatura, nos dois sentidos.
const (
	CabecalhoTimestamp  = "X-Integracao-Timestamp"
	CabecalhoAssinatura = "X-Integracao-Assinatura"
)

// JanelaDaAssinatura é a idade máxima de uma requisição assinada. Curta o
// bastante para uma requisição capturada não servir amanhã; larga o bastante
// para relógios de containers diferentes discordarem um pouco.
const JanelaDaAssinatura = 5 * time.Minute

// ErrAssinatura é qualquer falha de assinatura: ausente, velha ou errada. O
// motivo vai no texto para o log; quem chamou não precisa distinguir.
var ErrAssinatura = errors.New("assinatura da integração inválida")

// Assinar devolve a assinatura "v1=<hex>" de uma requisição. Ela cobre método,
// caminho, timestamp e corpo: um corpo capturado não pode ser reenviado para
// OUTRA rota (o mesmo JSON que conecta não pode desconectar).
func Assinar(segredo []byte, metodo, caminho string, ts int64, corpo []byte) string {
	mac := hmac.New(sha256.New, segredo)
	_, _ = fmt.Fprintf(mac, "%s\n%s\n%d\n", strings.ToUpper(metodo), CaminhoCanonico(caminho), ts)
	_, _ = mac.Write(corpo)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// Conferir valida os cabeçalhos de uma requisição recebida.
func Conferir(segredo []byte, metodo, caminho, tsCabecalho, assinatura string, corpo []byte, agora time.Time) error {
	if len(segredo) == 0 {
		return fmt.Errorf("%w: este lado está sem segredo configurado", ErrAssinatura)
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(tsCabecalho), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: timestamp ausente ou ilegível", ErrAssinatura)
	}
	idade := agora.Sub(time.Unix(ts, 0))
	if idade > JanelaDaAssinatura || idade < -JanelaDaAssinatura {
		return fmt.Errorf("%w: fora da janela de %s (relógio ou reenvio)", ErrAssinatura, JanelaDaAssinatura)
	}
	esperada := Assinar(segredo, metodo, caminho, ts, corpo)
	if !hmac.Equal([]byte(esperada), []byte(strings.TrimSpace(assinatura))) {
		return fmt.Errorf("%w: não confere", ErrAssinatura)
	}
	return nil
}

// CaminhoCanonico é o caminho que entra na assinatura. O núcleo atende com e
// sem o prefixo /api (o proxy público usa um, a rede interna o outro), e a
// query não entra: o que importa é a rota.
func CaminhoCanonico(caminho string) string {
	if i := strings.IndexByte(caminho, '?'); i >= 0 {
		caminho = caminho[:i]
	}
	if strings.HasPrefix(caminho, "/api/") {
		caminho = caminho[len("/api"):]
	}
	return caminho
}
