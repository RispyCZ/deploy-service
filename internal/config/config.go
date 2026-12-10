// Package config loads config.yaml and matches image pushes to services.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"

	"github.com/distribution/reference"
	"github.com/docker/go-connections/nat"
	"github.com/moby/moby/api/types/network"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Services []Service `yaml:"services"`
}

type Service struct {
	Name        string   `yaml:"name"`
	Image       string   `yaml:"image"`
	Ports       []string `yaml:"ports"`
	Environment []string `yaml:"environment"`
}

// Same rule Docker applies to container names.
var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$|^[a-zA-Z0-9]$`)

// Load reads and validates the config, so mistakes surface at startup
// rather than on the first push.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var cfg Config
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(cfg.Services) == 0 {
		return nil, fmt.Errorf("%s defines no services", path)
	}
	seen := map[string]bool{}
	for i, s := range cfg.Services {
		if err := s.validate(); err != nil {
			return nil, fmt.Errorf("service %d (%q): %w", i+1, s.Name, err)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("duplicate service name %q", s.Name)
		}
		seen[s.Name] = true
	}
	return &cfg, nil
}

func (s Service) validate() error {
	if !validName.MatchString(s.Name) {
		return errors.New("name is missing or is not a valid container name")
	}
	if _, _, _, err := s.ImageParts(); err != nil {
		return err
	}
	if _, _, err := s.PortBindings(); err != nil {
		return err
	}
	for _, e := range s.Environment {
		if key, _, ok := strings.Cut(e, "="); !ok || key == "" {
			return fmt.Errorf("environment entry %q must look like KEY=value", key)
		}
	}
	return nil
}

// ImageParts splits the configured image; tag is empty if none was given.
func (s Service) ImageParts() (host, repo, tag string, err error) {
	ref, err := reference.ParseNormalizedNamed(s.Image)
	if err != nil {
		return "", "", "", fmt.Errorf("image %q: %w", s.Image, err)
	}
	if _, ok := ref.(reference.Digested); ok {
		return "", "", "", fmt.Errorf("image %q must not contain a digest", s.Image)
	}
	host, repo = reference.Domain(ref), reference.Path(ref)
	if host == "docker.io" {
		return "", "", "", fmt.Errorf("image %q must include the registry host, e.g. myregistry.azurecr.io/app", s.Image)
	}
	if t, ok := ref.(reference.Tagged); ok {
		tag = t.Tag()
	}
	return host, repo, tag, nil
}

// PortBindings converts the configured ports to the form Docker expects.
func (s Service) PortBindings() (network.PortSet, network.PortMap, error) {
	_, parsed, err := nat.ParsePortSpecs(s.Ports)
	if err != nil {
		return nil, nil, fmt.Errorf("ports: %w", err)
	}
	exposed, bindings := network.PortSet{}, network.PortMap{}
	for p, hostBindings := range parsed {
		port, err := network.ParsePort(string(p))
		if err != nil {
			return nil, nil, fmt.Errorf("ports: %w", err)
		}
		exposed[port] = struct{}{}
		for _, b := range hostBindings {
			var ip netip.Addr
			if b.HostIP != "" {
				if ip, err = netip.ParseAddr(b.HostIP); err != nil {
					return nil, nil, fmt.Errorf("ports: %w", err)
				}
			}
			bindings[port] = append(bindings[port], network.PortBinding{HostIP: ip, HostPort: b.HostPort})
		}
	}
	return exposed, bindings, nil
}

// Service returns the service with the given name.
func (c *Config) Service(name string) (Service, bool) {
	for _, s := range c.Services {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}

// Match returns the services a pushed tag should be deployed to.
func (c *Config) Match(host, repo, tag string) []Service {
	// Cosign stores signatures as "sha256-<digest>.sig" tags next to the image.
	if tag == "" || strings.HasPrefix(tag, "sha256-") {
		return nil
	}
	var matched []Service
	for _, s := range c.Services {
		h, r, t, err := s.ImageParts()
		if err == nil && strings.EqualFold(h, host) && r == repo && (t == "" || t == tag) {
			matched = append(matched, s)
		}
	}
	return matched
}
