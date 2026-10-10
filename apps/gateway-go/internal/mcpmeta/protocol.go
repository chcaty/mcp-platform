package mcpmeta

import "context"

type protocolVersionKey struct{}

// WithProtocolVersion carries the upstream HTTP revision through the platform's
// task policy port. It is distinct from the downstream negotiated revision.
func WithProtocolVersion(ctx context.Context, version string) context.Context {
	return context.WithValue(ctx, protocolVersionKey{}, version)
}

func ProtocolVersion(ctx context.Context) string {
	version, _ := ctx.Value(protocolVersionKey{}).(string)
	return version
}
