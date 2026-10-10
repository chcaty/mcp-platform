package gateway

// The `_meta` envelope the Gateway injects into a downstream request lives in
// internal/mcpmeta, shared with the node's task route handler: two copies of the
// identity injection had drifted (one edited the caller's map in place, and
// neither dropped the caller's raw token claims). See mcpmeta.DownstreamParams.
