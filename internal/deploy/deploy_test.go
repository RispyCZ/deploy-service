package deploy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/RispyCZ/deploy-service/internal/config"
)

type fakeContainer struct {
	id, name string
	running  bool
	config   *container.Config
	host     *container.HostConfig

	exitAt, restartAt time.Time // simulated crash, if set
}

// fakeDocker keeps containers in memory and, like the real client, fails
// every call whose context has ended.
type fakeDocker struct {
	containers []*fakeContainer
	nextID     int
	pulls      []string
	calls      []string

	pullErr, createErr, startErr error
	onStart                      func(*fakeContainer)
}

func (f *fakeDocker) find(ref string) (*fakeContainer, error) {
	for _, c := range f.containers {
		if c.id == ref || c.name == ref {
			return c, nil
		}
	}
	return nil, fmt.Errorf("%s: %w", ref, errdefs.ErrNotFound)
}

func (f *fakeDocker) call(ctx context.Context, op, ref string) (*fakeContainer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.calls = append(f.calls, op)
	return f.find(ref)
}

func (f *fakeDocker) Pull(ctx context.Context, image string) error {
	f.pulls = append(f.pulls, image)
	return f.pullErr
}

func (f *fakeDocker) ContainerInspect(ctx context.Context, ref string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	if err := ctx.Err(); err != nil {
		return client.ContainerInspectResult{}, err
	}
	c, err := f.find(ref)
	if err != nil {
		return client.ContainerInspectResult{}, err
	}
	reached := func(at time.Time) bool { return !at.IsZero() && !time.Now().Before(at) }
	if reached(c.exitAt) {
		c.running = false
	}
	restarts := 0
	if reached(c.restartAt) {
		restarts = 1
	}
	return client.ContainerInspectResult{Container: container.InspectResponse{
		ID: c.id, Name: "/" + c.name, RestartCount: restarts, Config: c.config,
		State: &container.State{Running: c.running},
	}}, nil
}

func (f *fakeDocker) ContainerCreate(ctx context.Context, o client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	if _, err := f.call(ctx, "create", o.Name); err == nil {
		return client.ContainerCreateResult{}, errors.New("name in use")
	} else if f.createErr != nil {
		return client.ContainerCreateResult{}, f.createErr
	}
	f.nextID++
	c := &fakeContainer{id: fmt.Sprintf("new%d", f.nextID), name: o.Name, config: o.Config, host: o.HostConfig}
	f.containers = append(f.containers, c)
	return client.ContainerCreateResult{ID: c.id}, nil
}

func (f *fakeDocker) ContainerStart(ctx context.Context, ref string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	c, err := f.call(ctx, "start", ref)
	if err != nil {
		return client.ContainerStartResult{}, err
	}
	isNew := strings.HasPrefix(c.id, "new")
	if isNew && f.startErr != nil {
		return client.ContainerStartResult{}, f.startErr
	}
	c.running = true
	if isNew && f.onStart != nil {
		f.onStart(c)
	}
	return client.ContainerStartResult{}, nil
}

func (f *fakeDocker) ContainerStop(ctx context.Context, ref string, _ client.ContainerStopOptions) (client.ContainerStopResult, error) {
	c, err := f.call(ctx, "stop", ref)
	if err == nil {
		c.running = false
	}
	return client.ContainerStopResult{}, err
}

func (f *fakeDocker) ContainerRename(ctx context.Context, ref string, o client.ContainerRenameOptions) (client.ContainerRenameResult, error) {
	c, err := f.call(ctx, "rename", ref)
	if err != nil {
		return client.ContainerRenameResult{}, err
	}
	if _, err := f.find(o.NewName); err == nil {
		return client.ContainerRenameResult{}, errors.New("name in use")
	}
	c.name = o.NewName
	return client.ContainerRenameResult{}, nil
}

func (f *fakeDocker) ContainerRemove(ctx context.Context, ref string, _ client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	c, err := f.call(ctx, "remove", ref)
	if err != nil {
		return client.ContainerRemoveResult{}, err
	}
	for i := range f.containers {
		if f.containers[i] == c {
			f.containers = append(f.containers[:i], f.containers[i+1:]...)
			break
		}
	}
	return client.ContainerRemoveResult{}, nil
}

// state renders containers as "name=id:running" for compact assertions.
func (f *fakeDocker) state() string {
	var out []string
	for _, c := range f.containers {
		out = append(out, fmt.Sprintf("%s=%s:%t", c.name, c.id, c.running))
	}
	return strings.Join(out, " ")
}

func owned(id, name, service string, running bool) *fakeContainer {
	return &fakeContainer{id: id, name: name, running: running,
		config: &container.Config{Labels: map[string]string{labelService: service}}}
}

var web = config.Service{Name: "web", Image: "reg.azurecr.io/app:latest",
	Ports: []string{"127.0.0.1:8080:80"}, Environment: []string{"A=1"}}

const (
	testDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	webImage   = "reg.azurecr.io/app@" + testDigest
)

func TestDeploy(t *testing.T) {
	boom := errors.New("boom")
	old := func() []*fakeContainer { return []*fakeContainer{owned("old", "web", "web", true)} }
	tests := []struct {
		name    string
		docker  fakeDocker
		wantErr bool
		want    string
	}{
		{"first deploy", fakeDocker{}, false, "web=new1:true"},
		{"replaces old", fakeDocker{containers: old()}, false, "web=new1:true"},
		{"pull fails", fakeDocker{containers: old(), pullErr: boom}, true, "web=old:true"},
		{"create fails", fakeDocker{containers: old(), createErr: boom}, true, "web=old:true"},
		{"start fails", fakeDocker{containers: old(), startErr: boom}, true, "web=old:true"},
		{"exits during watch", fakeDocker{containers: old(), onStart: func(c *fakeContainer) {
			c.exitAt = time.Now().Add(3 * time.Second)
		}}, true, "web=old:true"},
		{"crash loops", fakeDocker{containers: old(), onStart: func(c *fakeContainer) {
			c.restartAt = time.Now().Add(3 * time.Second)
		}}, true, "web=old:true"},
		{"first deploy fails", fakeDocker{startErr: boom}, true, ""},
		{"stopped old stays stopped on rollback",
			fakeDocker{containers: []*fakeContainer{owned("old", "web", "web", false)}, startErr: boom}, true, "web=old:false"},
		{"foreign container",
			fakeDocker{containers: []*fakeContainer{owned("theirs", "web", "", true)}}, true, "web=theirs:true"},
		{"recovers when killed before the new one ran",
			fakeDocker{containers: []*fakeContainer{owned("old", "web-previous", "web", false), owned("half", "web", "web", false)}, pullErr: boom},
			true, "web=old:true"},
		{"recovers when killed after the new one ran",
			fakeDocker{containers: []*fakeContainer{owned("old", "web-previous", "web", false), owned("cur", "web", "web", true)}},
			false, "web=new1:true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := tt.docker
				err := (&Deployer{Docker: &d, Watch: 10 * time.Second}).Deploy(t.Context(), web, webImage)
				if (err != nil) != tt.wantErr {
					t.Errorf("err = %v, wantErr %t", err, tt.wantErr)
				}
				if got := d.state(); got != tt.want {
					t.Errorf("containers %q, want %q", got, tt.want)
				}
			})
		})
	}
}

func TestDeployRollsBackAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		d := &fakeDocker{containers: []*fakeContainer{owned("old", "web", "web", true)}}
		if err := (&Deployer{Docker: d, Watch: 10 * time.Second}).Deploy(ctx, web, webImage); err == nil {
			t.Error("expected an error")
		}
		if got := d.state(); got != "web=old:true" {
			t.Errorf("containers %q", got)
		}
	})
}

func TestDeploySkipsUnchanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &fakeDocker{}
		dep := &Deployer{Docker: d, Watch: time.Second}
		deploy := func(s config.Service) {
			t.Helper()
			if err := dep.Deploy(t.Context(), s, webImage); err != nil {
				t.Fatal(err)
			}
		}
		deploy(web)
		deploy(web)
		if got := d.state(); got != "web=new1:true" {
			t.Errorf("unchanged deploy replaced the container: %q", got)
		}
		changed := web
		changed.Environment = []string{"A=2"}
		deploy(changed)
		if got := d.state(); got != "web=new2:true" {
			t.Errorf("config change was not deployed: %q", got)
		}
		d.containers[0].running = false
		deploy(changed)
		if got := d.state(); got != "web=new3:true" {
			t.Errorf("stopped container was not redeployed: %q", got)
		}
	})
}

func TestDeployContainerSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &fakeDocker{}
		if err := (&Deployer{Docker: d, Watch: time.Second}).Deploy(t.Context(), web, webImage); err != nil {
			t.Fatal(err)
		}
		c := d.containers[0]
		if len(d.pulls) != 1 || d.pulls[0] != webImage || c.config.Image != webImage {
			t.Errorf("pulled %v, image %q", d.pulls, c.config.Image)
		}
		if len(c.config.Env) != 1 || c.config.Env[0] != "A=1" {
			t.Errorf("env %v", c.config.Env)
		}
		b := c.host.PortBindings[network.MustParsePort("80/tcp")]
		if len(b) != 1 || b[0].HostPort != "8080" || b[0].HostIP.String() != "127.0.0.1" {
			t.Errorf("bindings %v", c.host.PortBindings)
		}
		if !c.host.RestartPolicy.IsUnlessStopped() {
			t.Errorf("restart policy %v", c.host.RestartPolicy)
		}
	})
}

// deployed returns a deployer whose web service already runs webImage.
func deployed(t *testing.T) (*Deployer, *fakeDocker) {
	t.Helper()
	docker := &fakeDocker{}
	d := &Deployer{Docker: docker, Watch: time.Second}
	if err := d.Deploy(t.Context(), web, webImage); err != nil {
		t.Fatal(err)
	}
	docker.calls, docker.pulls = nil, nil
	return d, docker
}

func TestRedeployKeepsImageAndAppliesEnvironment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, docker := deployed(t)
		changed := web
		changed.Environment = []string{"A=2"}
		if err := d.Deploy(t.Context(), changed, ""); err != nil {
			t.Fatal(err)
		}
		if got := docker.state(); got != "web=new2:true" {
			t.Fatalf("containers %q", got)
		}
		c := docker.containers[0].config
		if c.Image != webImage || len(c.Env) != 1 || c.Env[0] != "A=2" {
			t.Errorf("image %q, env %v", c.Image, c.Env)
		}
	})
}

func TestRedeployUnchangedDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, docker := deployed(t)
		if err := d.Deploy(t.Context(), web, ""); err != nil {
			t.Fatal(err)
		}
		if len(docker.calls) != 0 || len(docker.pulls) != 0 {
			t.Errorf("calls %v, pulls %v", docker.calls, docker.pulls)
		}
	})
}

func TestRedeployStartsStoppedContainer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, docker := deployed(t)
		docker.containers[0].running = false
		if err := d.Deploy(t.Context(), web, ""); err != nil {
			t.Fatal(err)
		}
		if got := docker.state(); got != "web=new2:true" {
			t.Errorf("containers %q", got)
		}
		if got := docker.containers[0].config.Image; got != webImage {
			t.Errorf("image %q", got)
		}
	})
}

func TestRedeployWithoutContainer(t *testing.T) {
	docker := &fakeDocker{}
	err := (&Deployer{Docker: docker}).Deploy(t.Context(), web, "")
	if err == nil || !strings.Contains(err.Error(), "needs a first push") {
		t.Errorf("err = %v", err)
	}
	if len(docker.pulls) != 0 {
		t.Errorf("pulled %v", docker.pulls)
	}
}

func TestRedeployOtherRepository(t *testing.T) {
	for _, image := range []string{"reg.azurecr.io/other:latest", "other.azurecr.io/app:latest"} {
		t.Run(image, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, docker := deployed(t)
				moved := web
				moved.Image = image
				err := d.Deploy(t.Context(), moved, "")
				if err == nil || !strings.Contains(err.Error(), "wait for a push") {
					t.Errorf("err = %v", err)
				}
				if got := docker.state(); got != "web=new1:true" {
					t.Errorf("containers %q", got)
				}
			})
		})
	}
}

// A "-previous" container next to a stopped one can mean an interrupted deploy
// or a failed cleanup. Either way the redeploy must not go back to its image.
func TestRedeployWithLeftoverPrevious(t *testing.T) {
	previousImage := "reg.azurecr.io/app@sha256:" + strings.Repeat("b", 64)
	container := func(id, name, image string) *fakeContainer {
		c := owned(id, name, "web", false)
		c.config.Image = image
		return c
	}
	tests := []struct {
		name       string
		containers []*fakeContainer
		startErr   error
		want       string
		wantImage  string
	}{
		{"current stopped", []*fakeContainer{container("old", "web-previous", previousImage), container("cur", "web", webImage)},
			nil, "web=new1:true", webImage},
		{"current stopped and does not start", []*fakeContainer{container("old", "web-previous", previousImage), container("cur", "web", webImage)},
			errors.New("boom"), "web=old:true", previousImage},
		{"current missing", []*fakeContainer{container("old", "web-previous", previousImage)},
			nil, "web=new1:true", previousImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				docker := &fakeDocker{containers: tt.containers, startErr: tt.startErr}
				err := (&Deployer{Docker: docker, Watch: time.Second}).Deploy(t.Context(), web, "")
				if (err != nil) != (tt.startErr != nil) {
					t.Errorf("err = %v", err)
				}
				if got := docker.state(); got != tt.want {
					t.Fatalf("containers %q, want %q", got, tt.want)
				}
				if got := docker.containers[0].config.Image; got != tt.wantImage {
					t.Errorf("image %q, want %q", got, tt.wantImage)
				}
			})
		})
	}
}
