//go:build !darwin

package input

import (
	"context"
	"errors"
)

func Capture(context.Context, string, Screen, func(Event) bool) error {
	return errors.New("Mouse and keyboard sharing requires a Mac host.")
}
