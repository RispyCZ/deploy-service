package deploy

import (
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
