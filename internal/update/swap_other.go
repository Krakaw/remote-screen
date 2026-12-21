//go:build !darwin

package update

import "errors"

func swapBundle(current, next string) error { return errors.New("unsupported app bundle") }
