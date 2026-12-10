package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T, check func(*Config) error) (store *Store, write func(string)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	write = func(yaml string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`services: [{name: web, image: reg.azurecr.io/app, environment: [A=old]}]`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(path, cfg, check), write
}

const changedConfig = `services: [{name: web, image: reg.azurecr.io/app, environment: [A=new]}]`

func TestStoreReload(t *testing.T) {
	store, write := newStore(t, func(*Config) error { return nil })
	write(changedConfig)
	cfg, err := store.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if cfg != store.Current() {
		t.Error("Reload did not return the active config")
	}
	s, ok := store.Current().Service("web")
	if !ok || s.Environment[0] != "A=new" {
		t.Errorf("service %+v, found %t", s, ok)
	}
	if _, ok := store.Current().Service("nope"); ok {
		t.Error("found a service that does not exist")
	}
}

func TestStoreReloadKeepsOldConfig(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name, yaml string
		check      error
	}{
		{"invalid YAML", "services: [", nil},
		{"check fails", changedConfig, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, write := newStore(t, func(*Config) error { return tt.check })
			old := store.Current()
			write(tt.yaml)
			if _, err := store.Reload(); err == nil {
				t.Error("expected an error")
			}
			if store.Current() != old {
				t.Error("the old config was replaced")
			}
		})
	}
}
