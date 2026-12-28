// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")

	procSHFileOperation          = shell32.NewProc("SHFileOperationW")
	procSetWindowDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")
	procOpenClipboard            = user32.NewProc("OpenClipboard")
	procCloseClipboard           = user32.NewProc("CloseClipboard")
	procEmptyClipboard           = user32.NewProc("EmptyClipboard")
	procSetClipboardData         = user32.NewProc("SetClipboardData")
	procRegisterClipboardFormat  = user32.NewProc("RegisterClipboardFormatW")
	procGetClipboardSequence     = user32.NewProc("GetClipboardSequenceNumber")
	procGlobalAlloc              = kernel32.NewProc("GlobalAlloc")
	procGlobalFree               = kernel32.NewProc("GlobalFree")
	procGlobalLock               = kernel32.NewProc("GlobalLock")
	procGlobalUnlock             = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory            = kernel32.NewProc("RtlMoveMemory")
)

const (
	errorNotSameDevice     = syscall.Errno(17)
	errorSharingViolation  = syscall.Errno(32)
	errorLockViolation     = syscall.Errno(33)
	errorHandleDiskFull    = syscall.Errno(39)
	errorDiskFull          = syscall.Errno(112)
	errorNoAssociation     = syscall.Errno(1155)
	seErrNoAssoc           = syscall.Errno(31)
	errorUserCancelled     = syscall.Errno(1223)
	errorFilenameTooLong   = syscall.Errno(206)
	errorDirectoryNotEmpty = syscall.Errno(145)
)

func platformError(err error) clearError {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return ""
	}
	switch errno {
	case errorSharingViolation, errorLockViolation:
		return errInUse
	case errorDiskFull, errorHandleDiskFull:
		return errQuotaFull
	case errorFilenameTooLong:
		return "Ce nom est trop long pour Windows."
	}
	return ""
}

func isOtherVolume(err error) bool {
	return errors.Is(err, errorNotSameDevice)
}

// Encryption with the Windows account of the user. Other accounts, other PCs,
// and somebody who removes the disk can't decrypt this.

func blob(data []byte) *windows.DataBlob {
	if len(data) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
}

func takeBlob(b windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data)))
	return append([]byte(nil), unsafe.Slice(b.Data, b.Size)...)
}

func protect(data []byte) ([]byte, error) {
	var output windows.DataBlob
	err := windows.CryptProtectData(
		blob(data), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	if err != nil {
		return nil, err
	}
	return takeBlob(output), nil
}

func unprotect(data []byte) ([]byte, error) {
	var output windows.DataBlob
	err := windows.CryptUnprotectData(
		blob(data), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	if err != nil {
		return nil, err
	}
	return takeBlob(output), nil
}

// Files.

func fileDetails(info fs.FileInfo) (hidden bool, created int64) {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false, 0
	}
	hidden = data.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0
	return hidden, data.CreationTime.Nanoseconds() / int64(time.Millisecond)
}

func setModified(path string, modified int64) {
	// This is not important enough for failing.
	t := time.UnixMilli(modified)
	os.Chtimes(path, t, t)
}

type shFileOpStruct struct {
	hwnd     uintptr
	function uint32
	from     *uint16
	to       *uint16
	flags    uint16
	aborted  int32
	mappings uintptr
	progress *uint16
}

// Windows keeps deleted files in the recycle bin.
func moveToTrash(path string) error {
	const (
		foDelete          = 3
		fofSilent         = 0x4
		fofNoConfirmation = 0x10
		fofAllowUndo      = 0x40
		fofNoErrorUI      = 0x400
		fofNoConfirmMkdir = 0x200
		// Ask before deleting what doesn't fit into the recycle bin.
		fofWantNukeWarning = 0x4000
		defaultDeleteFlags = fofSilent | fofNoConfirmation | fofAllowUndo | fofNoErrorUI |
			fofNoConfirmMkdir | fofWantNukeWarning
	)

	// The API ignores missing files and can't handle longer paths.
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	if len(from) > windows.MAX_PATH {
		return clearError("Le chemin de ce fichier est trop long pour la Corbeille. Supprimez-le depuis l'Explorateur Windows.")
	}
	// This is a list that ends with an empty string.
	from = append(from, 0)

	defer useShell()()
	op := shFileOpStruct{function: foDelete, from: &from[0], flags: defaultDeleteFlags}
	result, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(from)

	if _, err := os.Lstat(path); err != nil {
		return nil
	}
	if result == uintptr(errorSharingViolation) {
		return errInUse
	} else if op.aborted != 0 {
		return clearError("Suppression annulée.")
	}
	return clearError("Windows n'a pas pu supprimer ce fichier. Il est peut-être ouvert ou protégé.")
}

func localPlaces() []place {
	places := []place{}

	for _, folder := range []struct {
		id   *windows.KNOWNFOLDERID
		name string
		kind string
	}{
		{windows.FOLDERID_Desktop, "Bureau", "desktop"},
		{windows.FOLDERID_Documents, "Documents", "documents"},
		{windows.FOLDERID_Downloads, "Téléchargements", "downloads"},
		{windows.FOLDERID_Pictures, "Images", "pictures"},
		{windows.FOLDERID_Music, "Musique", "music"},
		{windows.FOLDERID_Videos, "Vidéos", "videos"},
	} {
		path, err := windows.KnownFolderPath(folder.id, 0)
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			continue
		}
		places = append(places, place{
			ID: filepath.ToSlash(path), Name: folder.name, Kind: "folder", Type: folder.kind})
	}

	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return places
	}
	for i := range 26 {
		if drives&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		pointer, _ := windows.UTF16PtrFromString(root)
		kind := windows.GetDriveType(pointer)
		if kind == windows.DRIVE_UNKNOWN || kind == windows.DRIVE_NO_ROOT_DIR {
			continue
		}

		label := ""
		// Asking a network drive that is not available takes a long time.
		if kind != windows.DRIVE_REMOTE {
			var buffer [windows.MAX_PATH + 1]uint16
			err := windows.GetVolumeInformation(
				pointer, &buffer[0], uint32(len(buffer)), nil, nil, nil, nil, 0)
			if err != nil {
				// There is no disk in it.
				continue
			}
			label = windows.UTF16ToString(buffer[:])
		}
		if label == "" {
			switch kind {
			case windows.DRIVE_REMOVABLE:
				label = "Clé USB"
			case windows.DRIVE_REMOTE:
				label = "Réseau"
			default:
				label = "Disque"
			}
		}
		places = append(places, place{
			ID:   filepath.ToSlash(root),
			Name: label + " (" + root[:2] + ")",
			Kind: "drive",
		})
	}
	return places
}

// Other programs.

// Extensions of the shell expect this. Call the returned function afterwards.
func useShell() func() {
	runtime.LockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	return func() {
		if err == nil {
			windows.CoUninitialize()
		}
		runtime.UnlockOSThread()
	}
}

func shellExecute(verb string, file string) error {
	defer useShell()()

	verbPointer, err := windows.UTF16PtrFromString(verb)
	if err != nil {
		return err
	}
	filePointer, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verbPointer, filePointer, nil, nil, windows.SW_SHOWNORMAL)
}

func openFile(path string, chooseApp bool) error {
	if !chooseApp {
		err := shellExecute("open", path)
		if !errors.Is(err, seErrNoAssoc) && !errors.Is(err, errorNoAssociation) {
			if errors.Is(err, errorUserCancelled) {
				return nil
			}
			return err
		}
	}
	// This lets the user choose a program.
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"))
	// The path must not be in quotes, even if it contains spaces.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `rundll32.exe shell32.dll,OpenAs_RunDLL ` + path}
	return startProgram(cmd)
}

func showFile(path string) error {
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"))
	// Names can't contain quotes.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return startProgram(cmd)
}

func startProgram(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func openURL(url string) error {
	// Everything else would be a file or a program.
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://127.0.0.1:") {
		return errName
	}
	return shellExecute("open", url)
}

// The clipboard.

var clipboardMutex sync.Mutex

func withClipboard(block func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Another program may be using it.
	for try := 0; ; try++ {
		if ok, _, err := procOpenClipboard.Call(0); ok != 0 {
			break
		} else if try == 20 {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer procCloseClipboard.Call()
	return block()
}

func setClipboardData(format uintptr, data []byte) error {
	const gmemMoveable = 2

	handle, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if handle == 0 {
		return err
	}
	pointer, _, err := procGlobalLock.Call(handle)
	if pointer == 0 {
		procGlobalFree.Call(handle)
		return err
	}
	procRtlMoveMemory.Call(pointer, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	procGlobalUnlock.Call(handle)

	if ok, _, err := procSetClipboardData.Call(format, handle); ok == 0 {
		procGlobalFree.Call(handle)
		return err
	}
	return nil
}

// Copy a password without leaving it in the clipboard history. It is removed
// after a minute.
func copySecret(text string) error {
	const cfUnicodeText = 13

	clipboardMutex.Lock()
	defer clipboardMutex.Unlock()

	var data []byte
	for _, unit := range append(utf16.Encode([]rune(text)), 0) {
		data = append(data, byte(unit), byte(unit>>8))
	}

	err := withClipboard(func() error {
		procEmptyClipboard.Call()
		// These are documented by Microsoft for password managers.
		for _, name := range []string{
			"ExcludeClipboardContentFromMonitorProcessing",
			"CanIncludeInClipboardHistory",
			"CanUploadToCloudClipboard",
		} {
			pointer, _ := windows.UTF16PtrFromString(name)
			if format, _, _ := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(pointer))); format != 0 {
				setClipboardData(format, make([]byte, 4))
			}
		}
		return setClipboardData(cfUnicodeText, data)
	})
	if err != nil {
		return err
	}

	sequence, _, _ := procGetClipboardSequence.Call()
	time.AfterFunc(time.Minute, func() {
		clearSecret(sequence)
	})
	return nil
}

// Only if nothing else has been copied since.
func clearSecret(sequence uintptr) {
	clipboardMutex.Lock()
	defer clipboardMutex.Unlock()

	if current, _, _ := procGetClipboardSequence.Call(); current == sequence {
		withClipboard(func() error {
			procEmptyClipboard.Call()
			return nil
		})
	}
}

// Hide all windows of this app from screenshots and screen sharing.
func setScreenProtection(protect bool) {
	const (
		wdaNone               = 0
		wdaMonitor            = 1
		wdaExcludeFromCapture = 0x11
	)

	own := windows.GetCurrentProcessId()
	callback := windows.NewCallback(func(window windows.HWND, _ uintptr) uintptr {
		var process uint32
		windows.GetWindowThreadProcessId(window, &process)
		if process == own && windows.IsWindowVisible(window) {
			if !protect {
				procSetWindowDisplayAffinity.Call(uintptr(window), wdaNone)
			} else if ok, _, _ := procSetWindowDisplayAffinity.Call(uintptr(window), wdaExcludeFromCapture); ok == 0 {
				// Older versions of Windows 10 show a black window instead.
				procSetWindowDisplayAffinity.Call(uintptr(window), wdaMonitor)
			}
		}
		return 1
	})
	windows.EnumWindows(callback, nil)
}

func showMessage(text string) {
	textPointer, _ := windows.UTF16PtrFromString(text)
	titlePointer, _ := windows.UTF16PtrFromString("MesDrives")
	windows.MessageBox(0, textPointer, titlePointer, windows.MB_OK|windows.MB_ICONERROR)
}
