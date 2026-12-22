package api

import "context"

func context2(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}
