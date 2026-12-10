package deploy

import (
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/RispyCZ/deploy-service/internal/config"
)

func TestQueueRunsOneAtATimeAndKeepsNewest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var got []string // unguarded on purpose: -race flags overlapping deploys
	q := NewQueue(func(_ config.Service, image string) {
		got = append(got, image)
		if image == "1" {
			close(started)
			<-release
		}
	})
	svc := config.Service{Name: "a"}
	q.Enqueue(svc, "1")
	<-started
	q.Enqueue(svc, "2")
	q.Enqueue(svc, "3")
	close(release)
	q.Wait()
	if want := []string{"1", "3"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestQueueServicesAreIndependent(t *testing.T) {
	var both sync.WaitGroup
	both.Add(2)
	q := NewQueue(func(config.Service, string) {
		both.Done()
		both.Wait() // deadlocks unless both services deploy at once
	})
	q.Enqueue(config.Service{Name: "a"}, "1")
	q.Enqueue(config.Service{Name: "b"}, "1")
	q.Wait()
}

// second runs a deploy of image "1", makes the given calls while it is
// running, and returns what is deployed next.
func second(t *testing.T, calls func(q *Queue)) (got []job) {
	t.Helper()
	started, release := make(chan struct{}), make(chan struct{})
	q := NewQueue(func(s config.Service, image string) {
		if image == "1" {
			close(started)
			<-release
			return
		}
		got = append(got, job{s, image})
	})
	q.Enqueue(config.Service{Name: "a", Environment: []string{"A=old"}}, "1")
	<-started
	calls(q)
	close(release)
	q.Wait()
	return got
}

func TestQueueWaiting(t *testing.T) {
	old := config.Service{Name: "a", Environment: []string{"A=old"}}
	changed := config.Service{Name: "a", Environment: []string{"A=new"}}
	tests := []struct {
		name  string
		calls func(q *Queue)
		want  job
	}{
		{"uses newest settings", func(q *Queue) { q.Enqueue(changed, "2") }, job{changed, "2"}},
		{"redeploy alone", func(q *Queue) { q.Enqueue(changed, "") }, job{changed, ""}},
		{"redeploy keeps waiting push", func(q *Queue) { q.Enqueue(old, "2"); q.Enqueue(changed, "") }, job{changed, "2"}},
		{"push replaces waiting redeploy", func(q *Queue) { q.Enqueue(old, ""); q.Enqueue(changed, "2") }, job{changed, "2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := second(t, tt.calls)
			if !reflect.DeepEqual(got, []job{tt.want}) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
