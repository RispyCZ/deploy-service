package deploy

import (
	"context"
	"errors"
	"fmt"

	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"

	"github.com/RispyCZ/deploy-service/internal/config"
)

// Client is the Docker client plus the registry login used for pulls.
type Client struct {
	*client.Client
	registryAuth string
	registry     string // the only one the login is for; empty without a login
}

// NewClient connects to the Docker host from the environment. Leave username
// and password empty for registries that need no login.
func NewClient(cfg *config.Config, username, password string) (*Client, error) {
	auth, err := registryAuth(cfg, username, password)
	if err != nil {
		return nil, err
	}
	docker, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	c := &Client{Client: docker, registryAuth: auth}
	if auth != "" {
		c.registry, _, _, _ = cfg.Services[0].ImageParts() // all the same, checked by registryAuth
	}
	return c, nil
}

// CheckConfig rejects a reloaded config that would send the registry login to
// a registry it was not given for.
func (c *Client) CheckConfig(cfg *config.Config) error {
	if c.registry == "" {
		return nil
	}
	for _, s := range cfg.Services {
		host, _, _, err := s.ImageParts()
		if err != nil {
			return err
		}
		if host != c.registry {
			return fmt.Errorf("service %q uses registry %s, but the registry login is for %s; restart deploy-service to change registry", s.Name, host, c.registry)
		}
	}
	return nil
}

func (c *Client) Pull(ctx context.Context, image string) error {
	resp, err := c.ImagePull(ctx, image, client.ImagePullOptions{RegistryAuth: c.registryAuth})
	if err != nil {
		return err
	}
	defer resp.Close()
	return resp.Wait(ctx)
}

// registryAuth encodes the login for Docker. There is only one login, so it
// refuses to run if that would send it to more than one registry.
func registryAuth(cfg *config.Config, username, password string) (string, error) {
	if username == "" && password == "" {
		return "", nil
	}
	if username == "" || password == "" {
		return "", errors.New("set both REGISTRY_USERNAME and REGISTRY_PASSWORD, or neither")
	}
	var server string
	for _, s := range cfg.Services {
		host, _, _, err := s.ImageParts()
		if err != nil {
			return "", err
		}
		if server != "" && host != server {
			return "", errors.New("a registry login is set, but the services use more than one registry")
		}
		server = host
	}
	return authconfig.Encode(registry.AuthConfig{Username: username, Password: password, ServerAddress: server})
}
