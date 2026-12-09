package handlers

import (
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
)

func TestValidarPapel(t *testing.T) {
	for _, p := range []gen.Role{gen.RoleAdmin, gen.RoleOperator, gen.RoleViewer} {
		if err := validarPapel(p); err != nil {
			t.Errorf("papel %q devia ser válido: %v", p, err)
		}
	}
	if validarPapel(gen.Role("root")) == nil {
		t.Error("papel inválido devia ser recusado")
	}
	if validarPapel(gen.Role("")) == nil {
		t.Error("papel vazio devia ser recusado")
	}
}
