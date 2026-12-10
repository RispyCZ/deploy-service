package deploy

import (
	"sync"

	"github.com/RispyCZ/deploy-service/internal/config"
)

// Queue runs one deploy at a time per service. While one is running only the
// newest waiting image is kept, since older ones would be replaced at once.
type Queue struct {
	deploy func(config.Service, string)

	mu      sync.Mutex
	pending map[string]*job // key present: worker running; value: next deploy
	wg      sync.WaitGroup
}

type job struct {
	service config.Service
	image   string // empty: keep the current image
}

func NewQueue(deploy func(config.Service, string)) *Queue {
	return &Queue{deploy: deploy, pending: map[string]*job{}}
}

// Enqueue deploys image, or the service's current image if it is empty. An
// empty image does not replace one that is already waiting.
func (q *Queue) Enqueue(s config.Service, image string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	waiting, running := q.pending[s.Name]
	if running {
		if image == "" && waiting != nil {
			image = waiting.image
		}
		q.pending[s.Name] = &job{s, image}
		return
	}
	q.pending[s.Name] = nil
	q.wg.Go(func() { q.work(job{s, image}) })
}

func (q *Queue) work(j job) {
	for {
		q.deploy(j.service, j.image)

		q.mu.Lock()
		next := q.pending[j.service.Name]
		if next == nil {
			delete(q.pending, j.service.Name)
			q.mu.Unlock()
			return
		}
		q.pending[j.service.Name] = nil
		q.mu.Unlock()
		j = *next
	}
}

// Wait blocks until all queued deploys are done.
func (q *Queue) Wait() { q.wg.Wait() }
