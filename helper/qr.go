package main

import (
	"image"
	"sync"
)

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
