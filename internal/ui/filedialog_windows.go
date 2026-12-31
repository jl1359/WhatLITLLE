//go:build windows

// Dialogo nativo de seleccion y apertura de archivos en Windows (Go puro, sin CGO).
package ui

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	modComdlg32        = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFile    = modComdlg32.NewProc("GetOpenFileNameW")
	modShell32         = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW  = modShell32.NewProc("ShellExecuteW")
)

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

const (
	ofnPathMustExist = 0x00000800
	ofnFileMustExist = 0x00001000
	ofnNoChangeDir   = 0x00000008
)

// PickFileNative abre el selector de archivos nativo de Windows y devuelve la ruta elegida.
func PickFileNative(title string) (string, error) {
	buf := make([]uint16, 4096)
	titlePtr, _ := syscall.UTF16PtrFromString(title)

	// Filtro con doble cero al final segun la API de Windows
	filterStr := "Todos los archivos (*.*)\x00*.*\x00Imagenes (*.jpg;*.png;*.webp)\x00*.jpg;*.jpeg;*.png;*.webp;*.gif\x00Audio (*.ogg;*.mp3;*.m4a;*.wav)\x00*.ogg;*.mp3;*.m4a;*.wav\x00\x00"
	filterUTF16 := make([]uint16, len(filterStr))
	for i := 0; i < len(filterStr); i++ {
		filterUTF16[i] = uint16(filterStr[i])
	}

	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		lpstrFilter: &filterUTF16[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  titlePtr,
		flags:       ofnPathMustExist | ofnFileMustExist | ofnNoChangeDir,
	}

	ret, _, _ := procGetOpenFile.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return "", nil // Usuario cancelo
	}
	return syscall.UTF16ToString(buf), nil
}

// OpenWithDefaultApp abre una foto, audio o documento con el programa predeterminado de Windows.
func OpenWithDefaultApp(path string) error {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	verbPtr, _ := syscall.UTF16PtrFromString("open")
	pathPtr, _ := syscall.UTF16PtrFromString(path)
	_, _, _ = procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(pathPtr)),
		0,
		0,
		1, // SW_SHOWNORMAL
	)
	return nil
}
