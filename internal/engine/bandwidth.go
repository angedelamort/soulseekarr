package engine

import (
	"context"
	"io"
	"math"
	"sync"
	"time"
)

// Bandwidth shares a payload rate limit across all writers in one direction.
// A zero limit passes writes through without pacing.
type Bandwidth struct {
	mu      sync.Mutex
	rate    float64
	tokens  float64
	updated time.Time
	changed chan struct{}
}

func (b *Bandwidth) SetKiBPerSecond(kib int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rate := float64(kib) * 1024
	if rate == b.rate {
		return
	}
	if b.changed != nil {
		close(b.changed)
	}
	b.rate, b.tokens, b.updated = rate, 0, time.Now()
	b.changed = make(chan struct{})
}

func (b *Bandwidth) take(ctx context.Context, size int) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		b.mu.Lock()
		if b.rate == 0 {
			b.mu.Unlock()
			return size, nil
		}
		now := time.Now()
		burst := min(b.rate/4, 1<<20)
		n := min(size, int(burst), 32<<10)
		b.tokens = min(burst, b.tokens+now.Sub(b.updated).Seconds()*b.rate)
		b.updated = now
		if b.tokens >= float64(n) {
			b.tokens -= float64(n)
			b.mu.Unlock()
			return n, nil
		}
		wait := time.Duration(math.Ceil((float64(n) - b.tokens) / b.rate * float64(time.Second)))
		changed := b.changed
		b.mu.Unlock()
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-changed:
		case <-t.C:
		}
		t.Stop()
	}
}

func (b *Bandwidth) Writer(ctx context.Context, dst io.Writer) io.Writer {
	return bandwidthWriter{ctx: ctx, dst: dst, bandwidth: b}
}

type bandwidthWriter struct {
	ctx       context.Context
	dst       io.Writer
	bandwidth *Bandwidth
}

// ReadFrom bounds each upstream read so a low limit keeps draining the peer
// socket between small writes instead of waiting on a whole copy buffer.
func (w bandwidthWriter) ReadFrom(src io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{w}, bandwidthReader{src, w.bandwidth})
}

type bandwidthReader struct {
	io.Reader
	bandwidth *Bandwidth
}

func (r bandwidthReader) Read(p []byte) (int, error) {
	r.bandwidth.mu.Lock()
	rate := r.bandwidth.rate
	r.bandwidth.mu.Unlock()
	if rate > 0 {
		p = p[:min(len(p), int(rate/4))]
	}
	return r.Reader.Read(p)
}

func (w bandwidthWriter) Write(p []byte) (int, error) {
	var written int
	for written < len(p) {
		chunk, err := w.bandwidth.take(w.ctx, len(p)-written)
		if err != nil {
			return written, err
		}
		n, err := w.dst.Write(p[written : written+chunk])
		written += n
		if err != nil {
			return written, err
		}
		if n != chunk {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
}
