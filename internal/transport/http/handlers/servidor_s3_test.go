package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

// bucketDeTeste é o nome do bucket que a suíte dá ao adapter de produção.
const bucketDeTeste = "kommohub-midia-teste"

// objetoS3 é o que o S3 falso guarda de cada PUT.
type objetoS3 struct {
	Dados      []byte
	Tipo       string
	Disposicao string
}

// s3Falso fala o pedaço do protocolo do S3 que o adapter usa — PUT, GET e
// DELETE de objeto, com o bucket no caminho — por baixo do armazenamento.S3 de
// PRODUÇÃO (apontado via armazenamento.ComEndpoint). O teste afirma sobre o
// que ficou no bucket, e quem recebe a URL assinada (o uazapi falso, a Meta
// falsa) a baixa aqui de verdade.
//
// O GET exige a assinatura na URL: objeto do bucket só sai por link assinado,
// e um link cru que escapasse do adapter seria recusado aqui como é na AWS.
type s3Falso struct {
	URL string

	mu       sync.Mutex
	objetos  map[string]objetoS3
	apagados []string
}

func servidorS3(t *testing.T) *s3Falso {
	t.Helper()
	f := &s3Falso{objetos: map[string]objetoS3{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chave, ok := strings.CutPrefix(r.URL.Path, "/"+bucketDeTeste+"/")
		if !ok || chave == "" {
			t.Errorf("o S3 falso recebeu um caminho fora do bucket: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			dados, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.objetos[chave] = objetoS3{Dados: dados, Tipo: r.Header.Get("Content-Type"), Disposicao: r.Header.Get("Content-Disposition")}
			w.Header().Set("ETag", `"etag-de-teste"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			if r.URL.Query().Get("X-Amz-Signature") == "" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
				return
			}
			o, ok := f.objetos[chave]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
				return
			}
			w.Header().Set("Content-Type", o.Tipo)
			if o.Disposicao != "" {
				w.Header().Set("Content-Disposition", o.Disposicao)
			}
			_, _ = w.Write(o.Dados)
		case http.MethodDelete:
			delete(f.objetos, chave)
			f.apagados = append(f.apagados, chave)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("o S3 falso recebeu um método que não conhece: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// Objeto devolve o que está guardado sob a chave.
func (f *s3Falso) Objeto(chave string) (objetoS3, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objetos[chave]
	return o, ok
}

// Chaves lista o que está no bucket, em ordem.
func (f *s3Falso) Chaves() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.objetos))
	for k := range f.objetos {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Guardar põe um objeto no bucket direto — o cenário de "este arquivo já
// estava lá".
func (f *s3Falso) Guardar(chave string, o objetoS3) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objetos[chave] = o
}
