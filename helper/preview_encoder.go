package main

import (
	"bufio"
	"fmt"
	"io"
	"mime/multipart"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// previewEncoder feeds raw camera frames into a GStreamer pipeline that
// scales/converts and JPEG-encodes them with the SIMD-optimized GStreamer
// videoconvert/videoscale/jpegenc elements, then publishes the resulting JPEG
// parts to the local MJPEG HTTP hub.
type previewEncoder struct {
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	frameSize   int
	previewPath string
	previewCh   chan struct{}
	errCh       chan error
	closing     atomic.Bool
	closeOnce   sync.Once
}

func startPreviewEncoder(hub *mjpegHub, inFormat string, inW, inH, outW, outH, fps int, previewPath string) (*previewEncoder, error) {
	if fps <= 0 {
		fps = 25
	}
	frameSize := inW * inH * 4
	outCaps := fmt.Sprintf("video/x-raw,format=YV12,width=%d,height=%d,framerate=%d/1", outW, outH, fps)
	args := []string{
		"-q",
		"fdsrc", "fd=0",
		"!", "videoparse",
		fmt.Sprintf("width=%d", inW),
		fmt.Sprintf("height=%d", inH),
		"format=" + strings.ToLower(inFormat),
		fmt.Sprintf("framerate=%d/1", fps),
		"!", "videoconvert",
		"!", "videoscale",
		"!", outCaps,
		"!", "jpegenc", "quality=60",
		"!", "multipartmux", "boundary=frame",
		"!", "fdsink", "fd=1",
	}
	cmd := exec.Command("gst-launch-1.0", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr := &limitedBuffer{max: 4096}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	e := &previewEncoder{
		cmd:         cmd,
		stdin:       stdin,
		frameSize:   frameSize,
		previewPath: previewPath,
		previewCh:   make(chan struct{}, 1),
		errCh:       make(chan error, 1),
	}
	go e.readLoop(stdout, hub, stderr)
	return e, nil
}

func (e *previewEncoder) readLoop(stdout io.Reader, hub *mjpegHub, stderr *limitedBuffer) {
	reader := multipart.NewReader(bufio.NewReaderSize(stdout, 256*1024), "frame")
	var lastPreview time.Time
	previewSent := false
	for {
		part, err := reader.NextPart()
		if err != nil {
			if !e.closing.Load() && err != io.EOF {
				e.reportError(err)
			}
			break
		}
		jpg, readErr := io.ReadAll(part)
		_ = part.Close()
		if readErr != nil {
			if !e.closing.Load() {
				e.reportError(readErr)
			}
			break
		}
		if len(jpg) == 0 {
			continue
		}
		hub.Publish(jpg)
		if e.previewPath != "" && (lastPreview.IsZero() || time.Since(lastPreview) >= 250*time.Millisecond) {
			if writePreviewBytes(e.previewPath, jpg) == nil {
				lastPreview = time.Now()
				if !previewSent {
					previewSent = true
					select {
					case e.previewCh <- struct{}{}:
					default:
					}
				}
			}
		}
	}
	waitErr := e.cmd.Wait()
	if !e.closing.Load() && waitErr != nil {
		message := waitErr.Error()
		if stderr.Len() > 0 {
			message += ": " + stderr.String()
		}
		e.reportError(fmt.Errorf("%s", message))
	}
}

func (e *previewEncoder) reportError(err error) {
	select {
	case e.errCh <- err:
	default:
	}
}

func (e *previewEncoder) WriteFrame(pix []byte) error {
	if len(pix) != e.frameSize {
		return fmt.Errorf("preview frame size %d, want %d", len(pix), e.frameSize)
	}
	for len(pix) > 0 {
		n, err := e.stdin.Write(pix)
		if err != nil {
			e.reportError(err)
			return err
		}
		pix = pix[n:]
	}
	return nil
}

func (e *previewEncoder) PreviewReady() bool {
	select {
	case <-e.previewCh:
		return true
	default:
		return false
	}
}

func (e *previewEncoder) Err() error {
	select {
	case err := <-e.errCh:
		return err
	default:
		return nil
	}
}

func (e *previewEncoder) Close() {
	e.closeOnce.Do(func() {
		e.closing.Store(true)
		_ = e.stdin.Close()
		if e.cmd.Process != nil {
			_ = e.cmd.Process.Kill()
		}
	})
}
