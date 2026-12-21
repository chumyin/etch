//go:build !(darwin && !ios) && !windows && !linux

package proxy

import (
	"context"
	"net/url"
)

func resolveSystem(_ context.Context, _ *url.URL) (*url.URL, error) {
	return nil, nil
}
