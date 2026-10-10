package mcpmeta

import "context"

type protocolVersionKey struct{}
type taskListenPollKey struct{}

// WithProtocolVersion carries the upstream HTTP revision through the platform's
// task policy port. It is distinct from the downstream negotiated revision.
func WithProtocolVersion(ctx context.Context, version string) context.Context {
	return context.WithValue(ctx, protocolVersionKey{}, version)
}

func ProtocolVersion(ctx context.Context) string {
	version, _ := ctx.Value(protocolVersionKey{}).(string)
	return version
}

// WithTaskListenPoll identifies Gateway-owned observation reads. They use the
// same task policy as client polls but are audited once per subscription.
func WithTaskListenPoll(ctx context.Context) context.Context {
	return context.WithValue(ctx, taskListenPollKey{}, true)
}

func IsTaskListenPoll(ctx context.Context) bool {
	value, _ := ctx.Value(taskListenPollKey{}).(bool)
	return value
}
