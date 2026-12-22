package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	braunName      = "org.braun"
	braunPath      = "/org/braun"
	braunInterface = "org.braun.Camera1"
)

func variantString(m map[string]dbus.Variant, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	switch x := v.Value().(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// listBraunCameras lists the calibrated cameras exposed by the Y900 camera
// service. The service owns the raw V4L2/CAMSS pipeline and provides an
// already scaled, colour-calibrated and mirrored preview.
func listBraunCameras() ([]cameraInfo, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	obj := conn.Object(braunName, dbus.ObjectPath(braunPath))
	prop, err := obj.GetProperty(braunInterface + ".Cameras")
	if err != nil {
		return nil, err
	}
	var raw []map[string]dbus.Variant
	if err := prop.Store(&raw); err != nil {
		return nil, err
	}
	var cameras []cameraInfo
	for _, entry := range raw {
		id := variantString(entry, "id")
		if id == "" {
			continue
		}
		name := variantString(entry, "name")
		if name == "" {
			name = id
		}
		facing := strings.ToLower(variantString(entry, "facing"))
		switch facing {
		case "front":
			facing = "front"
		case "back", "rear":
			facing = "rear"
		default:
			facing = ""
		}
		cameras = append(cameras, cameraInfo{
			Target:      id,
			Description: name,
			Facing:      facing,
			Backend:     "braun",
		})
	}
	if len(cameras) == 0 {
		return nil, errors.New("braun reported no cameras")
	}
	return cameras, nil
}

func braunSend(fd int, msg []byte) error {
	for {
		err := unix.Sendmsg(fd, msg, nil, nil, unix.MSG_NOSIGNAL)
		if err == nil {
			return nil
		}
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
			if _, perr := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}, 100); perr == nil {
				continue
			}
		}
		return err
	}
}

type braunPacket struct {
	data []byte
	fds  []int
}

func braunRecv(fd int) (*braunPacket, error) {
	buf := make([]byte, 4096)
	oob := make([]byte, unix.CmsgSpace(4*4))
	for {
		n, oobn, _, _, err := unix.Recvmsg(fd, buf, oob, unix.MSG_CMSG_CLOEXEC)
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 && oobn == 0 {
			return nil, io.EOF
		}
		var fds []int
		if oobn > 0 {
			msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
			if err == nil {
				for i := range msgs {
					if msgs[i].Header.Level != unix.SOL_SOCKET || msgs[i].Header.Type != unix.SCM_RIGHTS {
						continue
					}
					rights, err := unix.ParseUnixRights(&msgs[i])
					if err == nil {
						fds = append(fds, rights...)
					}
				}
			}
		}
		return &braunPacket{data: append([]byte(nil), buf[:n]...), fds: fds}, nil
	}
}

func closeBraunFDs(fds []int, keep int) {
	for i, fd := range fds {
		if i == keep {
			continue
		}
		_ = unix.Close(fd)
	}
}

func braunConnectSession() (int, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return -1, err
	}
	obj := conn.Object(braunName, dbus.ObjectPath(braunPath))
	call := obj.Call(braunInterface+".Connect", 0)
	if call.Err != nil {
		return -1, call.Err
	}
	var fd dbus.UnixFD
	if err := call.Store(&fd); err != nil {
		return -1, err
	}
	if fd < 0 {
		return -1, errors.New("braun returned an invalid session fd")
	}
	return int(fd), nil
}

func runBraunScan(camera cameraInfo, cameraCount int, previewPath string, fps int) error {
	if previewPath != "" {
		_ = os.Remove(previewPath)
		_ = os.Remove(previewPath + ".tmp")
		defer func() {
			_ = os.Remove(previewPath + ".tmp")
			_ = os.Remove(previewPath)
		}()
	}
	if fps <= 0 {
		fps = 4
	}
	sock, err := braunConnectSession()
	if err != nil {
		emit(helperEvent{Event: "error", Message: "braun: " + err.Error()})
		return err
	}
	defer unix.Close(sock)
	if err := unix.SetNonblock(sock, true); err != nil {
		emit(helperEvent{Event: "error", Message: "braun session: " + err.Error()})
		return err
	}
	if err := braunSend(sock, append([]byte{1}, []byte(camera.Target)...)); err != nil {
		emit(helperEvent{Event: "error", Message: "braun open: " + err.Error()})
		return err
	}

	var stopped atomic.Bool
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		stopped.Store(true)
	}()

	var (
		mapped      []byte
		slotBytes   int
		slotCount   int
		opened      bool
		readySent   bool
		previewSent bool
		lastProcess time.Time
		lastText    string
		lastTextAt  time.Time
		outFrame    []byte
	)
	defer func() {
		if mapped != nil {
			_ = unix.Munmap(mapped)
		}
	}()
	frameInterval := time.Second / time.Duration(fps)

	pollFds := []unix.PollFd{{Fd: int32(sock), Events: unix.POLLIN}}
	for !stopped.Load() {
		n, err := unix.Poll(pollFds, 100)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			emit(helperEvent{Event: "error", Message: "braun poll: " + err.Error()})
			return err
		}
		if n == 0 {
			continue
		}
		if pollFds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 && pollFds[0].Revents&unix.POLLIN == 0 {
			if stopped.Load() {
				return nil
			}
			emit(helperEvent{Event: "error", Message: "braun session closed"})
			return errors.New("braun session closed")
		}
		for {
			pkt, err := braunRecv(sock)
			if err != nil {
				if stopped.Load() {
					return nil
				}
				emit(helperEvent{Event: "error", Message: "braun receive: " + err.Error()})
				return err
			}
			if pkt == nil {
				break
			}
			data := pkt.data
			if len(data) == 0 {
				closeBraunFDs(pkt.fds, -1)
				continue
			}
			switch data[0] {
			case 1: // Opened
				if len(data) < 18 {
					closeBraunFDs(pkt.fds, -1)
					emit(helperEvent{Event: "error", Message: "braun: malformed Opened reply"})
					return errors.New("malformed Opened reply")
				}
				width := binary.LittleEndian.Uint32(data[1:5])
				height := binary.LittleEndian.Uint32(data[5:9])
				slotCount = int(binary.LittleEndian.Uint32(data[10:14]))
				slotBytes = int(binary.LittleEndian.Uint32(data[14:18]))
				if width == 0 || height == 0 || slotCount <= 0 || slotBytes <= 0 {
					closeBraunFDs(pkt.fds, -1)
					emit(helperEvent{Event: "error", Message: "braun: invalid preview geometry"})
					return errors.New("invalid preview geometry")
				}
				if len(pkt.fds) == 0 {
					emit(helperEvent{Event: "error", Message: "braun: missing frame memory"})
					return errors.New("missing frame memory")
				}
				mapped, err = unix.Mmap(pkt.fds[0], 0, slotCount*slotBytes, unix.PROT_READ, unix.MAP_SHARED)
				closeBraunFDs(pkt.fds, 0)
				_ = unix.Close(pkt.fds[0])
				if err != nil {
					emit(helperEvent{Event: "error", Message: "braun mmap: " + err.Error()})
					return err
				}
				opened = true
				if !readySent {
					readySent = true
					emit(helperEvent{Event: "ready", Camera: &camera, Count: cameraCount})
				}
			case 2: // Frame
				closeBraunFDs(pkt.fds, -1)
				if !opened || len(data) < 21 || len(mapped) == 0 {
					continue
				}
				slot := binary.LittleEndian.Uint32(data[1:5])
				width := int(binary.LittleEndian.Uint32(data[5:9]))
				height := int(binary.LittleEndian.Uint32(data[9:13]))
				frameLen := width * height * 4
				offset := int(slot) * slotBytes
				if width <= 0 || height <= 0 || frameLen > slotBytes || offset < 0 || offset+frameLen > len(mapped) {
					rel := make([]byte, 5)
					rel[0] = 6
					binary.LittleEndian.PutUint32(rel[1:], slot)
					_ = braunSend(sock, rel)
					continue
				}
				now := time.Now()
				shouldProcess := lastProcess.IsZero() || now.Sub(lastProcess) >= frameInterval
				if !shouldProcess {
					rel := make([]byte, 5)
					rel[0] = 6
					binary.LittleEndian.PutUint32(rel[1:], slot)
					_ = braunSend(sock, rel)
					continue
				}
				lastProcess = now
				src := mapped[offset : offset+frameLen]
				if cap(outFrame) < frameLen {
					outFrame = make([]byte, frameLen)
				} else {
					outFrame = outFrame[:frameLen]
				}
				// braun previews are packed BGRA; image.NRGBA needs RGBA.
				for i := 0; i+3 < frameLen; i += 4 {
					outFrame[i] = src[i+2]
					outFrame[i+1] = src[i+1]
					outFrame[i+2] = src[i]
					outFrame[i+3] = 255
				}
				rel := make([]byte, 5)
				rel[0] = 6
				binary.LittleEndian.PutUint32(rel[1:], slot)
				_ = braunSend(sock, rel)

				img := &image.NRGBA{
					Pix:    outFrame,
					Stride: width * 4,
					Rect:   image.Rect(0, 0, width, height),
				}
				if previewPath != "" {
					if err := writePreview(previewPath, img, 70); err == nil && !previewSent {
						previewSent = true
						emit(helperEvent{Event: "preview"})
					}
				}
				text := decodeQR(img)
				if text != "" {
					if text != lastText {
						emit(helperEvent{Event: "qr", Text: text})
						lastText = text
					}
					lastTextAt = now
				} else if lastText != "" && now.Sub(lastTextAt) > 2*time.Second {
					lastText = ""
				}
			case 5: // Failed
				closeBraunFDs(pkt.fds, -1)
				if len(data) >= 5 {
					shot := binary.LittleEndian.Uint32(data[1:5])
					message := strings.TrimSpace(string(data[5:]))
					if shot == 0 {
						if message == "" {
							message = "braun camera closed"
						}
						emit(helperEvent{Event: "error", Message: "braun: " + message})
						return errors.New(message)
					}
				}
			default:
				closeBraunFDs(pkt.fds, -1)
			}
		}
	}
	_ = braunSend(sock, []byte{2}) // Close
	return nil
}
