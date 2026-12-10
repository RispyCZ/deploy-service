// Package deploy replaces running containers with newly pushed images.
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/RispyCZ/deploy-service/internal/config"
)

const (
	labelService = "deploy-service.service" // marks containers we may replace
	labelHash    = "deploy-service.hash"    // image and settings it was created from

	previousSuffix  = "-previous"
	rollbackTimeout = 2 * time.Minute
)

// Docker is the part of the Docker API that deploys need.
type Docker interface {
	Pull(ctx context.Context, image string) error
	ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	ContainerCreate(context.Context, client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	ContainerStart(context.Context, string, client.ContainerStartOptions) (client.ContainerStartResult, error)
	ContainerStop(context.Context, string, client.ContainerStopOptions) (client.ContainerStopResult, error)
	ContainerRename(context.Context, string, client.ContainerRenameOptions) (client.ContainerRenameResult, error)
	ContainerRemove(context.Context, string, client.ContainerRemoveOptions) (client.ContainerRemoveResult, error)
}

type Deployer struct {
	Docker Docker
	Watch  time.Duration // how long a new container must stay up
}

// Deploy replaces the service's container with one running image. If the new
// container does not stay up, the old one is put back. An empty image keeps the
// one the current container uses, to apply changed settings without a push.
func (d *Deployer) Deploy(ctx context.Context, s config.Service, image string) error {
	if image == "" {
		// Read it before recover, which may remove the current container in
		// favour of the previous one.
		current, err := d.inspectOwned(ctx, s, s.Name)
		if err != nil {
			return err
		}
		if current != nil {
			if image, err = currentImage(s, current); err != nil {
				return err
			}
		}
	}
	if err := d.recover(ctx, s); err != nil {
		return fmt.Errorf("recover interrupted deploy: %w", err)
	}
	old, err := d.inspectOwned(ctx, s, s.Name)
	if err != nil {
		return err
	}
	if image == "" { // recover may have restored a container
		if image, err = currentImage(s, old); err != nil {
			return err
		}
	}
	opts, err := containerOptions(s, image)
	if err != nil {
		return err
	}
	if old != nil && old.State.Running && old.Config.Labels[labelHash] == opts.Config.Labels[labelHash] {
		slog.Info("already up to date", "service", s.Name, "image", image)
		return nil
	}
	if err := d.Docker.Pull(ctx, image); err != nil {
		return fmt.Errorf("pull: %w", err)
	}

	if old != nil {
		rename := client.ContainerRenameOptions{NewName: s.Name + previousSuffix}
		if _, err := d.Docker.ContainerRename(ctx, old.ID, rename); err != nil {
			return fmt.Errorf("set old container aside: %w", err)
		}
	}
	if err := d.replace(ctx, old, opts); err != nil {
		// ctx may be what failed, so the rollback gets its own deadline.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if rerr := d.rollback(rctx, s, old); rerr != nil {
			return errors.Join(err, fmt.Errorf("rollback: %w", rerr))
		}
		return fmt.Errorf("%w (rolled back)", err)
	}
	if old != nil {
		if err := d.remove(ctx, old.ID); err != nil {
			// The new container is fine; the next deploy retries the cleanup.
			slog.Warn("could not remove old container", "service", s.Name, "error", err)
		}
	}
	return nil
}

// currentImage returns the image old runs, unless the config has since moved
// the service to another repository.
func currentImage(s config.Service, old *container.InspectResponse) (string, error) {
	if old == nil {
		return "", errors.New("no container to take the image from; the service needs a first push")
	}
	ref, err := reference.ParseNormalizedNamed(old.Config.Image)
	if err != nil {
		return "", fmt.Errorf("image of the current container %q: %w", old.Config.Image, err)
	}
	host, repo, _, err := s.ImageParts()
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(reference.Domain(ref), host) || reference.Path(ref) != repo {
		return "", fmt.Errorf("current image %q is not from the configured repository; wait for a push", old.Config.Image)
	}
	return old.Config.Image, nil
}

// replace creates the new container before stopping the old one, to keep the
// gap between them short.
func (d *Deployer) replace(ctx context.Context, old *container.InspectResponse, opts client.ContainerCreateOptions) error {
	created, err := d.Docker.ContainerCreate(ctx, opts)
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	if old != nil {
		if _, err := d.Docker.ContainerStop(ctx, old.ID, client.ContainerStopOptions{}); err != nil {
			return fmt.Errorf("stop old container: %w", err)
		}
	}
	if _, err := d.Docker.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	return d.watch(ctx, created.ID)
}

// watch fails if the container exits or restarts within d.Watch.
func (d *Deployer) watch(ctx context.Context, id string) error {
	done := time.After(d.Watch)
	for {
		last := false
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			last = true
		case <-time.After(500 * time.Millisecond):
		}
		res, err := d.Docker.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil {
			return fmt.Errorf("watch: %w", err)
		}
		c := res.Container
		if c.RestartCount > 0 && c.State.Running && !c.State.Restarting {
			// Already up again, so the exit code of the crash is gone.
			return errors.New("new container crashed and was restarted")
		}
		if !c.State.Running || c.State.Restarting {
			return fmt.Errorf("new container exited with code %d", c.State.ExitCode)
		}
		if last {
			return nil
		}
	}
}

// rollback removes whatever replace left under the service name and puts old
// back, running only if it was running before.
func (d *Deployer) rollback(ctx context.Context, s config.Service, old *container.InspectResponse) error {
	failed, err := d.inspectOwned(ctx, s, s.Name)
	if err != nil {
		return err
	}
	if failed != nil {
		if err := d.remove(ctx, failed.ID); err != nil {
			return err
		}
	}
	if old == nil {
		return nil
	}
	if _, err := d.Docker.ContainerRename(ctx, old.ID, client.ContainerRenameOptions{NewName: s.Name}); err != nil {
		return err
	}
	if !old.State.Running {
		return nil
	}
	_, err = d.Docker.ContainerStart(ctx, old.ID, client.ContainerStartOptions{})
	return err
}

// recover cleans up after a deploy that was killed half way, which leaves the
// old container under its "-previous" name.
func (d *Deployer) recover(ctx context.Context, s config.Service) error {
	previous, err := d.inspectOwned(ctx, s, s.Name+previousSuffix)
	if err != nil || previous == nil {
		return err
	}
	current, err := d.inspectOwned(ctx, s, s.Name)
	if err != nil {
		return err
	}
	if current != nil && current.State.Running {
		return d.remove(ctx, previous.ID)
	}
	slog.Warn("restoring container from an interrupted deploy", "service", s.Name)
	previous.State.Running = true // it was being replaced, so it should run
	return d.rollback(ctx, s, previous)
}

// inspectOwned returns nil if there is no such container, and an error if it
// exists but was not created by us for this service.
func (d *Deployer) inspectOwned(ctx context.Context, s config.Service, name string) (*container.InspectResponse, error) {
	res, err := d.Docker.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", name, err)
	}
	if res.Container.Config.Labels[labelService] != s.Name {
		return nil, fmt.Errorf("container %q was not created by deploy-service; remove or rename it first", name)
	}
	return &res.Container, nil
}

func (d *Deployer) remove(ctx context.Context, id string) error {
	_, err := d.Docker.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	return err
}

func containerOptions(s config.Service, image string) (client.ContainerCreateOptions, error) {
	exposed, bindings, err := s.PortBindings()
	if err != nil {
		return client.ContainerCreateOptions{}, err
	}
	settings, err := json.Marshal([]any{image, s.Ports, s.Environment})
	if err != nil {
		return client.ContainerCreateOptions{}, err
	}
	return client.ContainerCreateOptions{
		Name: s.Name,
		Config: &container.Config{
			Image:        image,
			Env:          s.Environment,
			ExposedPorts: exposed,
			Labels: map[string]string{
				labelService: s.Name,
				labelHash:    fmt.Sprintf("%x", sha256.Sum256(settings)),
			},
		},
		HostConfig: &container.HostConfig{
			PortBindings:  bindings,
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		},
	}, nil
}
