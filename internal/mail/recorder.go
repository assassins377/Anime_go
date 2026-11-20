package mail

import (
	"context"
	"sync"
)

// Recorder — отправитель в памяти для тестов (реальный SMTP не вызывается).
type Recorder struct {
	mu   sync.Mutex
	Msgs []Message
	Err  error
}

// Send запоминает письмо или возвращает Err.
func (r *Recorder) Send(_ context.Context, m Message) error {
	if r.Err != nil {
		return r.Err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Msgs = append(r.Msgs, m)
	return nil
}

// Messages возвращает копию записанных писем.
func (r *Recorder) Messages() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Message, len(r.Msgs))
	copy(out, r.Msgs)
	return out
}
