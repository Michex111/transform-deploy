//go:build windows

package cli

import "context"

// watchResize does nothing here: the size is read once when the shell opens.
func watchResize(context.Context, func()) {}
