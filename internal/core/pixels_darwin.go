package core

/*
#include <sys/mman.h>
#include <fcntl.h>
#include <stdlib.h>
#include <unistd.h>
static int createPixels(char *name, int bytes) {
 int fd=shm_open(name,O_RDWR|O_CREAT|O_EXCL,0600);
 if (fd<0) return -1;
 if (ftruncate(fd,bytes)) { close(fd);shm_unlink(name);return -1; }
 return fd;
}
*/
import "C"
import (
	"syscall"
	"unsafe"
)

func newPixels(size int) *pixelRegion {
	name := "/sd" + nonce(12)
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	fd := int(C.createPixels(n, C.int(size)))
	if fd < 0 {
		return nil
	}
	defer syscall.Close(fd)
	b, err := syscall.Mmap(fd, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		C.shm_unlink(n)
		return nil
	}
	return &pixelRegion{name, b, func() {
		n := C.CString(name)
		C.shm_unlink(n)
		C.free(unsafe.Pointer(n))
		syscall.Munmap(b)
	}}
}
