package http

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// corpoLento entrega o corpo em pedaços, com pausa entre eles — a conexão de
// quem sobe arquivo pelo celular.
type corpoLento struct {
	pedacos int
	pausa   time.Duration
}

func (c *corpoLento) Read(p []byte) (int, error) {
	if c.pedacos == 0 {
		return 0, io.EOF
	}
	time.Sleep(c.pausa)
	c.pedacos--
	return copy(p, "0123456789"), nil
}

// TestPrazoDeUploadEstendeSoOMultipart: com o servidor lendo por no máximo
// 200 ms, o upload multipart que leva mais que isso chega inteiro; o mesmo
// corpo lento sem ser multipart continua cortado — o prazo longo não vale
// para qualquer requisição.
func TestPrazoDeUploadEstendeSoOMultipart(t *testing.T) {
	lidos := make(chan int, 4)
	srv := httptest.NewUnstartedServer(PrazoDeUpload(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			lidos <- -1
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		lidos <- len(b)
		w.WriteHeader(http.StatusOK)
	})))
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()

	enviar := func(tipo string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL, &corpoLento{pedacos: 6, pausa: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", tipo)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		select {
		case n := <-lidos:
			return n
		case <-time.After(3 * time.Second):
			t.Fatal("o handler não terminou")
			return 0
		}
	}

	if n := enviar("Multipart/Form-Data; boundary=x"); n != 60 {
		t.Errorf("upload multipart lento leu %d bytes; queria os 60", n)
	}
	if n := enviar("application/json"); n != -1 {
		t.Errorf("corpo lento que não é upload leu %d bytes; queria o corte do prazo do servidor", n)
	}
}

// TestPrazoDeUploadTemTeto: o prazo longo vem com teto — passar de 64 MB é
// erro de leitura, não memória ocupada.
func TestPrazoDeUploadTemTeto(t *testing.T) {
	var erro error
	h := PrazoDeUpload(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, erro = io.Copy(io.Discard, r.Body)
	}))
	req := httptest.NewRequest(http.MethodPost, "/", io.LimitReader(zeros{}, corpoMaximoUpload+1))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	h.ServeHTTP(httptest.NewRecorder(), req)
	var maximo *http.MaxBytesError
	if !errors.As(erro, &maximo) {
		t.Errorf("corpo acima do teto leu sem erro: %v", erro)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
