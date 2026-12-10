package deploy

import (
	"context"
	"errors"

	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"

	"github.com/RispyCZ/deploy-service/internal/config"
)

// Client is the Docker client plus the registry login used for pulls.
type Client struct {
	*client.Client
	registryAuth string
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
	return &Client{docker, auth}, nil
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
