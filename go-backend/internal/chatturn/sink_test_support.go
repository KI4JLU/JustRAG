package chatturn

import (
	"context"
	"sync"
)

// SinkForTest returns a sink without a runner behind it for the tests of other
// packages: promotions succeed, a commit calls its writer without a
// transaction, and shown is the answer text that the taken frames add up to.
func SinkForTest(ctx context.Context) (sink *Sink, shown func() string) {
	sink = newSink(ctx)
	var mu sync.Mutex
	text := ""
	take := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range sink.take(false) {
			if e.text.Replace {
				text = ""
			}
			text += e.text.Text
		}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-sink.wake:
				take()
			case reply := <-sink.promote:
				reply <- nil
			case req := <-sink.commit:
				reply := commitResult{ctx: ctx}
				if req.answer != nil {
					reply.err = req.answer(ctx, nil, "answer")
				}
				req.reply <- reply
			}
		}
	}()
	return sink, func() string {
		take()
		mu.Lock()
		defer mu.Unlock()
		return text
	}
}
