package scan

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type stat struct {
	dev, ino, links uint64
	size            int64
	dataless        bool
}

const cluster = 4096

// special files use less space than their length: sparse, compressed, or
// stored in the cloud only.
const special = windows.FILE_ATTRIBUTE_SPARSE_FILE | windows.FILE_ATTRIBUTE_COMPRESSED | windows.FILE_ATTRIBUTE_OFFLINE |
	windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

var getCompressedFileSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

// statOf has no hard link data: reading it means opening every file.
func statOf(path string, fi os.FileInfo) stat {
	if fi.IsDir() || !fi.Mode().IsRegular() {
		return stat{links: 1}
	}
	size := (fi.Size() + cluster - 1) / cluster * cluster
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && d.FileAttributes&special != 0 {
		if n, ok := compressedSize(path); ok {
			size = n
		}
	}
	return stat{links: 1, size: size}
}

func compressedSize(path string) (int64, bool) {
	p, err := windows.UTF16PtrFromString(`\\?\` + path)
	if err != nil {
		return 0, false
	}
	var high uint32
	low, _, callErr := getCompressedFileSize.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 0xFFFFFFFF && callErr != windows.ERROR_SUCCESS {
		return 0, false
	}
	return int64(high)<<32 | int64(uint32(low)), true
}

// joined has nothing to do: other disks appear as links, which are not followed.
func joined(string, map[uint64]bool, map[string]bool) {}
