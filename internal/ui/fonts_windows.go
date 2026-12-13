//go:build windows

// Carga fuentes nativas de Windows (Segoe UI + Simbolos + Emoji) para evitar cuadros vacios en nombres y mensajes,
// y lee la memoria real del proceso tal como la muestra el Administrador de Tareas.
package ui

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
)

func buildSystemShaper() *text.Shaper {
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	fontsDir := filepath.Join(winDir, "Fonts")

	type fontSpec struct {
		file   string
		weight font.Weight
	}
	specs := []fontSpec{
		{"segoeui.ttf", font.Normal},
		{"seguisb.ttf", font.SemiBold},
		{"segoeuib.ttf", font.Bold},
		{"seguiemj.ttf", font.Normal},
		{"seguisym.ttf", font.Normal},
	}

	var faces []text.FontFace
	for _, sp := range specs {
		data, err := os.ReadFile(filepath.Join(fontsDir, sp.file))
		if err != nil {
			continue
		}
		parsed, err := opentype.ParseCollection(data)
		if err != nil || len(parsed) == 0 {
			continue
		}
		for _, ff := range parsed {
			ff.Font.Typeface = "Segoe UI"
			ff.Font.Weight = sp.weight
			faces = append(faces, ff)
		}
	}

	// Respaldo con la fuente integrada de Go por si falta alguna fuente del sistema
	faces = append(faces, gofont.Collection()...)
	return text.NewShaper(text.WithCollection(faces))
}

var (
	modKernel32              = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess    = modKernel32.NewProc("GetCurrentProcess")
	procK32GetProcessMemInfo = modKernel32.NewProc("K32GetProcessMemoryInfo")
)

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// currentProcessRAMMB devuelve el Working Set real de Windows en MB (igual al Administrador de Tareas).
func currentProcessRAMMB() float64 {
	h, _, _ := procGetCurrentProcess.Call()
	var pmc processMemoryCounters
	pmc.cb = uint32(unsafe.Sizeof(pmc))
	ret, _, _ := procK32GetProcessMemInfo.Call(h, uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb))
	if ret != 0 && pmc.workingSetSize > 0 {
		return float64(pmc.workingSetSize) / (1024 * 1024)
	}
	return 0
}
