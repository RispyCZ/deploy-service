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
	pending map[string]*string // key present: worker running; value: next image
	wg      sync.WaitGroup
}

func NewQueue(deploy func(config.Service, string)) *Queue {
	return &Queue{deploy: deploy, pending: map[string]*string{}}
}

func (q *Queue) Enqueue(s config.Service, image string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, running := q.pending[s.Name]; running {
		q.pending[s.Name] = &image
		return
	}
	q.pending[s.Name] = nil
	q.wg.Go(func() { q.work(s, image) })
}

func (q *Queue) work(s config.Service, image string) {
	for {
		q.deploy(s, image)

		q.mu.Lock()
		next := q.pending[s.Name]
		if next == nil {
			delete(q.pending, s.Name)
			q.mu.Unlock()
			return
		}
		q.pending[s.Name] = nil
		q.mu.Unlock()
		image = *next
	}
}

// Wait blocks until all queued deploys are done.
func (q *Queue) Wait() { q.wg.Wait() }
