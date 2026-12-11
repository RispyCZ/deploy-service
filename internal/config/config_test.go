package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestSampleConfigLoads(t *testing.T) {
	cfg, err := Load("../../config/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Services) != 2 {
		t.Fatalf("got %d services, want 2", len(cfg.Services))
	}
}

func TestMatch(t *testing.T) {
	cfg, err := load(t, `
services:
  - {name: latest, image: "reg.azurecr.io/team/app:latest"}
  - {name: twin, image: "reg.azurecr.io/team/app:latest"}
  - {name: any, image: "reg.azurecr.io/team/app"}
`)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, host, repo, tag, want string }{
		{"exact tag", "reg.azurecr.io", "team/app", "latest", "latest,twin,any"},
		{"host is case-insensitive", "REG.azurecr.io", "team/app", "latest", "latest,twin,any"},
		{"other tag", "reg.azurecr.io", "team/app", "v1.2.3", "any"},
		{"other host", "evil.azurecr.io", "team/app", "latest", ""},
		{"other repository", "reg.azurecr.io", "app", "latest", ""},
		{"untagged push", "reg.azurecr.io", "team/app", "", ""},
		{"cosign signature", "reg.azurecr.io", "team/app", "sha256-" + strings.Repeat("a", 64) + ".sig", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var names []string
			for _, s := range cfg.Match(tt.host, tt.repo, tt.tag) {
				names = append(names, s.Name)
			}
			if got := strings.Join(names, ","); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadConfigRejects(t *testing.T) {
	tests := map[string]string{
		"no services":         `services: []`,
		"unknown field":       `services: [{name: a, image: "r.io/a", port: ["1:1"]}]`,
		"missing name":        `services: [{image: "r.io/a"}]`,
		"invalid name":        `services: [{name: "a b", image: "r.io/a"}]`,
		"duplicate name":      `services: [{name: a, image: "r.io/a"}, {name: a, image: "r.io/b"}]`,
		"missing image":       `services: [{name: a}]`,
		"image without host":  `services: [{name: a, image: "app:latest"}]`,
		"image with digest":   `services: [{name: a, image: "r.io/a@sha256:` + strings.Repeat("a", 64) + `"}]`,
		"bad port":            `services: [{name: a, image: "r.io/a", ports: ["x:80"]}]`,
		"environment without": `services: [{name: a, image: "r.io/a", environment: ["FOO"]}]`,
	}
	for name, yaml := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := load(t, yaml); err == nil {
				t.Error("expected an error")
			}
		})
	}
}
