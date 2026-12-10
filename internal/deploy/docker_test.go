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

func TestCheckConfig(t *testing.T) {
	cfg := func(images ...string) *config.Config {
		c := &config.Config{}
		for _, image := range images {
			c.Services = append(c.Services, config.Service{Image: image})
		}
		return c
	}
	tests := []struct {
		name, user string
		reloaded   *config.Config
		wantErr    bool
	}{
		{"same registry", "user", cfg("a.azurecr.io/x", "a.azurecr.io/new"), false},
		{"one service moved", "user", cfg("a.azurecr.io/x", "b.azurecr.io/y"), true},
		{"all services moved", "user", cfg("b.azurecr.io/x"), true},
		{"no login", "", cfg("b.azurecr.io/x"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewClient(cfg("a.azurecr.io/x"), tt.user, tt.user)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := c.CheckConfig(tt.reloaded); (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %t", err, tt.wantErr)
			}
		})
	}
}
