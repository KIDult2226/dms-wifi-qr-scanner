package main

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
)

// mjpegHub serves the latest camera frames as a local multipart MJPEG HTTP
// stream. QtMultimedia's MediaPlayer/VideoOutput can render this smoothly
// without the file-reloading flicker of an Image element.
type mjpegHub struct {
	mu    sync.Mutex
	subs  map[chan []byte]struct{}
	count atomic.Int64
	srv   *http.Server
	url   string
}

func startMJPEGHub() (*mjpegHub, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	h := &mjpegHub{
		url:  "http://" + ln.Addr().String() + "/stream",
		subs: make(map[chan []byte]struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/stream", h.serve)
	h.srv = &http.Server{Handler: mux}
	go func() {
		_ = h.srv.Serve(ln)
	}()
	return h, nil
}

func (h *mjpegHub) HasClients() bool {
	return h.count.Load() > 0
}

func (h *mjpegHub) Publish(jpg []byte) {
	if h.count.Load() == 0 {
		return
	}
	h.mu.Lock()
	for ch := range h.subs {
		select {
		case ch <- jpg:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- jpg:
			default:
			}
		}
	}
	h.mu.Unlock()
}

func (h *mjpegHub) serve(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch := make(chan []byte, 1)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.count.Add(1)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
		h.count.Add(-1)
	}()

	for {
		select {
		case <-r.Context().Done():
			return
		case jpg := <-ch:
			if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpg)); err != nil {
				return
			}
			if _, err := w.Write(jpg); err != nil {
				return
			}
			if _, err := w.Write([]byte("\r\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *mjpegHub) Close() {
	_ = h.srv.Close()
}

func encodeJPEGFrame(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type qrPixelFrame struct {
	pix           []byte
	width, height int
}

type qrWorker struct {
	in       chan qrPixelFrame
	out      chan string
	done     chan struct{}
	stopOnce sync.Once
}

func newQRWorker() *qrWorker {
	w := &qrWorker{
		in:   make(chan qrPixelFrame, 1),
		out:  make(chan string, 1),
		done: make(chan struct{}),
	}
	go w.run()
	return w
}

func (w *qrWorker) Submit(pix []byte, width, height int) {
	if width <= 0 || height <= 0 || len(pix) != width*height*4 {
		return
	}
	clone := make([]byte, len(pix))
	copy(clone, pix)
	frame := qrPixelFrame{pix: clone, width: width, height: height}
	select {
	case w.in <- frame:
	default:
		select {
		case <-w.in:
		default:
		}
		select {
		case w.in <- frame:
		default:
		}
	}
}

func (w *qrWorker) Result() (string, bool) {
	select {
	case text := <-w.out:
		return text, true
	default:
		return "", false
	}
}

func (w *qrWorker) Close() {
	w.stopOnce.Do(func() { close(w.done) })
}

func (w *qrWorker) run() {
	for {
		select {
		case <-w.done:
			return
		case frame := <-w.in:
			img := &image.NRGBA{
				Pix:    frame.pix,
				Stride: frame.width * 4,
				Rect:   image.Rect(0, 0, frame.width, frame.height),
			}
			text := decodeQR(img)
			if text == "" {
				continue
			}
			select {
			case w.out <- text:
			default:
				select {
				case <-w.out:
				default:
				}
				select {
				case w.out <- text:
				default:
				}
			}
		}
	}
}
