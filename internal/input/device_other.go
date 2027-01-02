//go:build !linux && !windows

package input

import (
	"context"
	"errors"
)

func Open(context.Context) (Device, error) {
	return nil, errors.New("Use the Windows or Linux desktop viewer to share a Mac’s mouse and keyboard.")
}
