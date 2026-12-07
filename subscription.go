package rex

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// SubscribeOptions selects which events a Subscription receives.
type SubscribeOptions struct {
	// SessionID limits events to one session, including its terminal events.
	// Empty means every event on the server.
	SessionID string
	// Buffer is the channel's capacity. 0 means 64.
	Buffer int
}

// Subscription streams events from `rex events`.
//
// Events are never dropped by the SDK: when the reader falls behind, reading
// from rex pauses until it catches up. If rex disconnects, for example
// because the server restarted, the subscription reconnects and delivers a
// StreamRestartedEvent first. Rex doesn't replay events, so events between
// the disconnect and the reconnect are lost; refresh any state you keep.
type Subscription struct {
	events chan Event
	cancel context.CancelFunc
	done   chan struct{}

	mu  sync.Mutex
	err error
}

// StreamRestartedEvent is delivered after a Subscription reconnects. Events
// may have been missed while it was disconnected.
type StreamRestartedEvent struct {
	EventInfo
	Err error // why the previous stream ended
}

// Subscribe starts streaming events. The channel closes when ctx is
// cancelled or Close is called.
func (c *Client) Subscribe(ctx context.Context, o SubscribeOptions) (*Subscription, error) {
	if o.Buffer <= 0 {
		o.Buffer = 64
	}
	args := []string{"events", "--json"}
	if o.SessionID != "" {
		args = append(args, "-s", o.SessionID)
	} else {
		args = append(args, "--all")
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Subscription{events: make(chan Event, o.Buffer), cancel: cancel, done: make(chan struct{})}
	first, err := c.startStream(ctx, args)
	if err != nil {
		cancel()
		return nil, err
	}
	go s.loop(ctx, c, args, first)
	return s, nil
}

// Events returns the channel of events.
func (s *Subscription) Events() <-chan Event { return s.events }

// Close stops the subscription and waits for it to end.
func (s *Subscription) Close() error {
	s.cancel()
	<-s.done
	return nil
}

// Err returns why the subscription ended, once Events is closed.
func (s *Subscription) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

type stream struct {
	r    io.Reader
	wait func() error
}

func (c *Client) startStream(ctx context.Context, args []string) (*stream, error) {
	cmd := c.command(ctx, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("rex: starting rex events: %w", err)
	}
	return &stream{r: out, wait: func() error {
		if err := cmd.Wait(); err != nil {
			return newError(err, stderr.String())
		}
		return errors.New("rex: event stream ended")
	}}, nil
}

func (s *Subscription) loop(ctx context.Context, c *Client, args []string, st *stream) {
	defer close(s.done)
	defer close(s.events)
	backoff := time.Second
	for {
		started := time.Now()
		err := s.read(ctx, st)
		if ctx.Err() != nil {
			s.setErr(ctx.Err())
			return
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		for {
			select {
			case <-ctx.Done():
				s.setErr(ctx.Err())
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			var serr error
			if st, serr = c.startStream(ctx, args); serr == nil {
				break
			}
		}
		ev := StreamRestartedEvent{EventInfo: EventInfo{Name: "rexsdk.stream_restarted"}, Err: err}
		if !s.send(ctx, ev) {
			return
		}
	}
}

func (s *Subscription) read(ctx context.Context, st *stream) error {
	br := bufio.NewReader(st.r)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 1 {
			if ev, perr := ParseEvent(line); perr == nil && !s.send(ctx, ev) {
				break
			}
		}
		if err != nil {
			break
		}
	}
	return st.wait()
}

func (s *Subscription) send(ctx context.Context, ev Event) bool {
	select {
	case s.events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Subscription) setErr(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

// limitedBuffer keeps the last 4 KiB written to it, for error messages.
type limitedBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > 4096 {
		b.buf = b.buf[len(b.buf)-4096:]
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
