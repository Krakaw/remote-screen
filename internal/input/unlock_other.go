//go:build !windows

package input

import "errors"

func Unlock([]string) error { return errors.New("The unlock service is only for Windows.") }
