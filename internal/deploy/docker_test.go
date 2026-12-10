package deploy

import (
	"testing"

	"github.com/moby/moby/api/pkg/authconfig"

	"github.com/RispyCZ/deploy-service/internal/config"
)

func TestRegistryAuth(t *testing.T) {
	one := &config.Config{Services: []config.Service{{Image: "a.azurecr.io/x"}, {Image: "a.azurecr.io/y"}}}
	two := &config.Config{Services: []config.Service{{Image: "a.azurecr.io/x"}, {Image: "b.azurecr.io/y"}}}

	enc, err := registryAuth(one, "user", "pass")
	if err != nil {
		t.Fatal(err)
	}
	got, err := authconfig.Decode(enc)
	if err != nil || got.Username != "user" || got.Password != "pass" || got.ServerAddress != "a.azurecr.io" {
		t.Errorf("got %+v, %v", got, err)
	}
	if enc, err := registryAuth(two, "", ""); enc != "" || err != nil {
		t.Errorf("anonymous: got %q, %v", enc, err)
	}
	if _, err := registryAuth(two, "user", "pass"); err == nil {
		t.Error("login for two registries: expected an error")
	}
	if _, err := registryAuth(one, "user", ""); err == nil {
		t.Error("missing password: expected an error")
	}
}
