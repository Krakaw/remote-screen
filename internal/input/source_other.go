//go:build !darwin

package input

import (
	"context"
	"errors"
	"image"
)

func Screens() []image.Rectangle { return nil }

func Capture(context.Context, func() image.Rectangle, Screen, func(Event) bool) error {
	return errors.New("Mouse and keyboard sharing requires a Mac host.")
}
