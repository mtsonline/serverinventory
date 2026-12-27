//go:build !windows

package helper

import "context"

// AsService runs fn. On Windows a service has to talk to the system meanwhile.
func AsService(ctx context.Context, _ Part, fn func(context.Context)) error { fn(ctx); return nil }
