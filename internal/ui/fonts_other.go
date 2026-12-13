//go:build !windows && cgo

package ui

import (
	"runtime"

	"gioui.org/font/gofont"
	"gioui.org/text"
)

func buildSystemShaper() *text.Shaper {
	return text.NewShaper(text.WithCollection(gofont.Collection()))
}

func currentProcessRAMMB() float64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return float64(ms.Sys) / (1024 * 1024)
}
