package app

import (
	"context"
	"sync"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
)

const topicQueueCapacity = 32

type topicJob func(context.Context)

// dispatcher preserves message ordering inside each topic while allowing different topics to run concurrently.
type dispatcher struct {
	mu     sync.Mutex
	queues map[model.TopicKey]chan topicJob
}

func newDispatcher() *dispatcher {
	return &dispatcher{queues: make(map[model.TopicKey]chan topicJob)}
}

func (d *dispatcher) enqueue(ctx context.Context, key model.TopicKey, job topicJob) bool {
	d.mu.Lock()
	queue := d.queues[key]
	if queue == nil {
		queue = make(chan topicJob, topicQueueCapacity)
		d.queues[key] = queue
		go d.run(ctx, key, queue)
	}
	d.mu.Unlock()

	select {
	case <-ctx.Done():
		return false
	case queue <- job:
		return true
	}
}

func (d *dispatcher) run(ctx context.Context, key model.TopicKey, queue <-chan topicJob) {
	defer func() {
		d.mu.Lock()
		delete(d.queues, key)
		d.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-queue:
			job(ctx)
		}
	}
}
