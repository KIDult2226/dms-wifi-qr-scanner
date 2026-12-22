package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	shmMagic      uint32 = 0x57515246 // "WQRF"
	shmVersion    uint32 = 1
	shmHeaderSize        = 4096
	shmSlots             = 3

	shmOffMagic     = 0
	shmOffVersion   = 4
	shmOffWidth     = 8
	shmOffHeight    = 12
	shmOffFormat    = 16
	shmOffSlots     = 20
	shmOffSlotBytes = 24
	shmOffSeq       = 28
	shmOffLock      = 32

	shmFormatBGRA = 1
	shmFormatRGBA = 2
)

// sharedFrames publishes the latest camera frame into a small shared-memory
// ring consumed by the GPU preview item in the DMS process.
type sharedFrames struct {
	data      []byte
	width     int
	height    int
	format    int
	slotBytes int
	seq       uint32
	path      string
	lockPtr   *uint32
	seqPtr    *uint32
}

func sharedFrameDir() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir
		}
	}
	if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
		return "/dev/shm"
	}
	return os.TempDir()
}

func newSharedFrames(width, height, format int) (*sharedFrames, error) {
	if width <= 0 || height <= 0 {
		return nil, errors.New("invalid shared frame size")
	}
	if format != shmFormatBGRA && format != shmFormatRGBA {
		return nil, errors.New("invalid shared frame format")
	}
	slotBytes := width * height * 4
	total := shmHeaderSize + shmSlots*slotBytes

	dir := sharedFrameDir()
	prefix := fmt.Sprintf("dms-wifi-qr-%d-", os.Getuid())
	if stale, err := filepath.Glob(filepath.Join(dir, prefix+"*.shm")); err == nil {
		for _, old := range stale {
			_ = os.Remove(old)
		}
	}
	path := filepath.Join(dir, fmt.Sprintf("dms-wifi-qr-%d-%d.shm", os.Getuid(), os.Getpid()))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	fd := int(file.Fd())
	if err := unix.Ftruncate(fd, int64(total)); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	data, err := unix.Mmap(fd, 0, total, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	_ = file.Close()

	f := &sharedFrames{
		data:      data,
		width:     width,
		height:    height,
		format:    format,
		slotBytes: slotBytes,
		path:      path,
	}
	f.lockPtr = (*uint32)(unsafe.Pointer(&data[shmOffLock]))
	f.seqPtr = (*uint32)(unsafe.Pointer(&data[shmOffSeq]))
	binary.LittleEndian.PutUint32(data[shmOffMagic:], shmMagic)
	binary.LittleEndian.PutUint32(data[shmOffVersion:], shmVersion)
	binary.LittleEndian.PutUint32(data[shmOffWidth:], uint32(width))
	binary.LittleEndian.PutUint32(data[shmOffHeight:], uint32(height))
	binary.LittleEndian.PutUint32(data[shmOffFormat:], uint32(format))
	binary.LittleEndian.PutUint32(data[shmOffSlots:], shmSlots)
	binary.LittleEndian.PutUint32(data[shmOffSlotBytes:], uint32(slotBytes))
	atomic.StoreUint32(f.seqPtr, 0)
	atomic.StoreUint32(f.lockPtr, 0)
	return f, nil
}

func (f *sharedFrames) Path() string {
	if f == nil {
		return ""
	}
	return f.path
}

func (f *sharedFrames) Publish(frame []byte) {
	if f == nil || len(frame) < f.slotBytes {
		return
	}
	for !atomic.CompareAndSwapUint32(f.lockPtr, 0, 1) {
		runtime.Gosched()
	}
	slot := int(f.seq % shmSlots)
	dst := f.data[shmHeaderSize+slot*f.slotBytes : shmHeaderSize+(slot+1)*f.slotBytes]
	copy(dst, frame[:f.slotBytes])
	f.seq++
	atomic.StoreUint32(f.seqPtr, f.seq)
	atomic.StoreUint32(f.lockPtr, 0)
}

func (f *sharedFrames) Close() {
	if f == nil {
		return
	}
	if f.data != nil {
		_ = unix.Munmap(f.data)
		f.data = nil
	}
	if f.path != "" {
		_ = os.Remove(f.path)
		f.path = ""
	}
}

func gpuPreviewSourceURL() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	pluginDir := filepath.Dir(filepath.Dir(exe))
	path := filepath.Join(pluginDir, "gpu-"+runtime.GOARCH, "GpuPreview.qml")
	if st, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("GPU preview module missing: %w", err)
	} else if st.IsDir() {
		return "", errors.New("GPU preview module is a directory")
	}
	u := &url.URL{Scheme: "file", Path: path}
	return u.String(), nil
}
