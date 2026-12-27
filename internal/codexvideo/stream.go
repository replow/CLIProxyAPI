package codexvideo

import "context"

// Stream observes one caller's hosted video request. The inference loop
// owns all callbacks. Observe's byte slice is valid only during the call.
type Stream interface {
	Ready()
	Read(map[string]any)
	Observe([]byte)
}

type streamKey struct{}

func WithStream(ctx context.Context, sink Stream) context.Context {
	return context.WithValue(ctx, streamKey{}, sink)
}

func StreamFrom(ctx context.Context) Stream {
	s, _ := ctx.Value(streamKey{}).(Stream)
	return s
}
