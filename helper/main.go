package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/makiuchi-d/gozxing"
	zxingqr "github.com/makiuchi-d/gozxing/qrcode"
)

type cameraInfo struct {
	Target      string `json:"target"`
	Description string `json:"description"`
	Facing      string `json:"facing"`
	Backend     string `json:"backend"`
	Model       string `json:"-"`
}

type helperEvent struct {
	Event   string       `json:"event"`
	Message string       `json:"message,omitempty"`
	Text    string       `json:"text,omitempty"`
	URL     string       `json:"url,omitempty"`
	Camera  *cameraInfo  `json:"camera,omitempty"`
	Count   int          `json:"count,omitempty"`
	Cameras []cameraInfo `json:"cameras,omitempty"`
}

type pwDumpNode struct {
	ID   int `json:"id"`
	Info struct {
		Props map[string]any `json:"props"`
	} `json:"info"`
}

var (
	irPattern     = regexp.MustCompile(`(?i)(?:\bir\b|infrared|integrated\s+i\b)`)
	frontPattern  = regexp.MustCompile(`(?i)(front|user|selfie|face|integrated\s+camera|sc820)`)
	rearPattern   = regexp.MustCompile(`(?i)(rear|back|world|environment|ov02b10|ov50|s5k|camera\s*4k)`)
	qrDecodeHints = map[gozxing.DecodeHintType]any{
		gozxing.DecodeHintType_TRY_HARDER:    true,
		gozxing.DecodeHintType_CHARACTER_SET: "UTF-8",
	}
	eventEncoder = json.NewEncoder(os.Stdout)
)

func emit(ev helperEvent) {
	_ = eventEncoder.Encode(ev)
}

func propString(props map[string]any, key string) string {
	v, ok := props[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case fmt.Stringer:
		return t.String()
	default:
		return fmt.Sprint(t)
	}
}

func facingFromProps(props map[string]any, description, card string) string {
	if loc := strings.ToLower(propString(props, "api.libcamera.location")); loc != "" {
		switch loc {
		case "front":
			return "front"
		case "back", "rear":
			return "rear"
		}
	}
	text := description
	if card != "" {
		text = card
	}
	if frontPattern.MatchString(text) {
		return "front"
	}
	if rearPattern.MatchString(text) {
		return "rear"
	}
	return ""
}

func listPipewireCameras() ([]cameraInfo, error) {
	out, err := exec.Command("pw-dump").Output()
	if err != nil {
		return nil, err
	}
	var nodes []pwDumpNode
	if err := json.Unmarshal(out, &nodes); err != nil {
		return nil, err
	}
	var cameras []cameraInfo
	seen := map[string]bool{}
	for _, node := range nodes {
		props := node.Info.Props
		if propString(props, "media.class") != "Video/Source" {
			continue
		}
		nodeName := propString(props, "node.name")
		if nodeName == "" {
			continue
		}
		description := propString(props, "node.description")
		card := propString(props, "api.v4l2.cap.card")
		v4l2Path := propString(props, "api.v4l2.path")
		libcameraPath := propString(props, "api.libcamera.path")
		if card != "" {
			description = card
		} else if description == "" {
			description = propString(props, "device.product.name")
		}
		if description == "" {
			description = nodeName
		}
		if irPattern.MatchString(description) || irPattern.MatchString(card) {
			continue
		}
		backend := "pipewire"
		target := nodeName
		switch {
		case libcameraPath != "":
			// Use libcamerasrc directly so a board-provided libcamera
			// library/tuning stack can be selected via the environment.
			// PipeWire's running libcamera SPA plugin may have loaded a
			// different (untuned) copy at daemon start.
			backend = "libcamera"
			target = libcameraPath
		case v4l2Path != "":
			backend = "v4l2"
			target = v4l2Path
		}
		if seen[target] {
			continue
		}
		seen[target] = true
		cameras = append(cameras, cameraInfo{
			Target:      target,
			Description: description,
			Facing:      facingFromProps(props, description, card),
			Backend:     backend,
			Model:       propString(props, "device.product.name"),
		})
	}
	return cameras, nil
}

func listV4L2Fallback() []cameraInfo {
	var cameras []cameraInfo
	seen := map[string]bool{}
	entries, _ := filepath.Glob("/dev/v4l/by-id/*-video-index0")
	for _, entry := range entries {
		path, err := filepath.EvalSymlinks(entry)
		if err != nil || !strings.HasPrefix(path, "/dev/video") {
			continue
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		name := filepath.Base(path)
		cardBytes, _ := os.ReadFile(filepath.Join("/sys/class/video4linux", name, "name"))
		card := strings.TrimSpace(string(cardBytes))
		description := card
		if description == "" {
			description = filepath.Base(entry)
		}
		if irPattern.MatchString(description) {
			continue
		}
		cameras = append(cameras, cameraInfo{
			Target:      path,
			Description: description,
			Facing:      facingFromProps(nil, description, ""),
			Backend:     "v4l2",
		})
	}
	return cameras
}

func pairFacings(cameras []cameraInfo) {
	for i := range cameras {
		cameras[i].Facing = strings.ToLower(cameras[i].Facing)
	}
	if len(cameras) == 2 {
		a, b := &cameras[0], &cameras[1]
		switch {
		case a.Facing != "" && b.Facing == "":
			if a.Facing == "front" {
				b.Facing = "rear"
			} else {
				b.Facing = "front"
			}
		case a.Facing == "" && b.Facing != "":
			if b.Facing == "rear" {
				a.Facing = "front"
			} else {
				a.Facing = "rear"
			}
		case a.Facing == "" && b.Facing == "":
			a.Facing = "front"
			b.Facing = "rear"
		}
	}
}

func listCameras() []cameraInfo {
	if cameras, err := listBraunCameras(); err == nil && len(cameras) > 0 {
		// Braun exposes driver ids/names; prefer the desktop's human-readable
		// PipeWire/WirePlumber description (e.g. 内置前摄像头) when present.
		if pipewireCameras, err := listPipewireCameras(); err == nil {
			for i := range cameras {
				for _, pc := range pipewireCameras {
					if pc.Model != "" && strings.EqualFold(pc.Model, cameras[i].Target) && pc.Description != "" {
						cameras[i].Description = pc.Description
						break
					}
				}
			}
		}
		return cameras
	}
	cameras, err := listPipewireCameras()
	if err != nil || len(cameras) == 0 {
		cameras = listV4L2Fallback()
	}
	pairFacings(cameras)
	return cameras
}

func chooseCamera(cameras []cameraInfo, prefer string) (cameraInfo, error) {
	if len(cameras) == 0 {
		return cameraInfo{}, errors.New("no camera found")
	}
	prefer = strings.ToLower(strings.TrimSpace(prefer))
	if prefer == "front" || prefer == "rear" {
		for _, camera := range cameras {
			if camera.Facing == prefer {
				return camera, nil
			}
		}
	}
	for _, camera := range cameras {
		if camera.Facing == "front" {
			return camera, nil
		}
	}
	return cameras[0], nil
}

func decodeQR(img image.Image) string {
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return ""
	}
	result, err := zxingqr.NewQRCodeReader().Decode(bitmap, qrDecodeHints)
	if err != nil {
		return ""
	}
	return result.GetText()
}

func writePreviewBytes(path string, jpg []byte) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, jpg, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func gstPipelineArgs(camera cameraInfo, width, height, fps int) []string {
	args := []string{"-q"}
	outCaps := fmt.Sprintf("video/x-raw,format=RGBA,width=%d,height=%d,framerate=%d/1", width, height, fps)
	switch camera.Backend {
	case "v4l2":
		args = append(args,
			"v4l2src", "device="+camera.Target,
			"!", "videoconvert",
			"!", "videoscale",
			"!", "videorate",
			"!", outCaps,
			"!", "fdsink", "fd=3",
		)
	case "libcamera":
		// Keep libcamera at its native full-resolution stream. The simple
		// pipeline implements smaller stream sizes as crops, not scales;
		// request 640x480 from libcamerasrc would show only the center of
		// the sensor. Let videoscale produce the 640x480 preview instead.
		args = append(args,
			"libcamerasrc", "camera-name="+camera.Target,
			"!", "video/x-raw,pixel-aspect-ratio=1/1",
			"!", "videoconvert",
			"!", "videoscale",
			"!", "videorate",
			"!", outCaps,
			"!", "fdsink", "fd=3",
		)
	default:
		args = append(args,
			"pipewiresrc", "target-object="+camera.Target,
			"!", "videoconvert",
			"!", "videoscale",
			"!", "videorate",
			"!", outCaps,
			"!", "fdsink", "fd=3",
		)
	}
	return args
}

const privateLibcameraDir = "/usr/lib/tb522fu-camera"

func prependEnvPath(current, entry string) string {
	if current == "" {
		return entry
	}
	parts := filepath.SplitList(current)
	for _, part := range parts {
		if part == entry {
			return current
		}
	}
	return entry + string(os.PathListSeparator) + current
}

func gstCommandEnv(camera cameraInfo) []string {
	env := os.Environ()
	if camera.Backend != "libcamera" {
		return env
	}
	libDir := filepath.Join(privateLibcameraDir, "lib")
	if _, err := os.Stat(filepath.Join(libDir, "libcamera.so.0.7")); err != nil {
		return env
	}
	set := func(key, value string) {
		prefix := key + "="
		for i, kv := range env {
			if strings.HasPrefix(kv, prefix) {
				env[i] = prefix + value
				return
			}
		}
		env = append(env, prefix+value)
	}
	existing := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "LD_LIBRARY_PATH=") {
			existing = strings.TrimPrefix(kv, "LD_LIBRARY_PATH=")
			break
		}
	}
	set("LD_LIBRARY_PATH", prependEnvPath(existing, libDir))
	set("LIBCAMERA_IPA_MODULE_PATH", filepath.Join(libDir, "libcamera", "ipa"))
	return env
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.max {
		remaining := b.max - b.buf.Len()
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return strings.TrimSpace(b.buf.String())
}

func (b *limitedBuffer) Len() int {
	return len(strings.TrimSpace(b.buf.String()))
}

func runScan(prefer, previewPath string, width, height, fps int) error {
	cameras := listCameras()
	camera, err := chooseCamera(cameras, prefer)
	if err != nil {
		emit(helperEvent{Event: "error", Message: err.Error()})
		return err
	}
	if camera.Backend == "braun" {
		return runBraunScan(camera, len(cameras), previewPath, width, height)
	}
	if width <= 0 || height <= 0 || fps <= 0 {
		return errors.New("invalid capture size or frame rate")
	}
	if previewPath != "" {
		_ = os.Remove(previewPath)
		_ = os.Remove(previewPath + ".tmp")
		defer func() {
			_ = os.Remove(previewPath + ".tmp")
			_ = os.Remove(previewPath)
		}()
	}
	hub, err := startMJPEGHub()
	if err != nil {
		emit(helperEvent{Event: "error", Message: err.Error()})
		return err
	}
	defer hub.Close()
	var encoder *previewEncoder
	defer func() {
		if encoder != nil {
			encoder.Close()
		}
	}()
	qr := newQRWorker()
	defer qr.Close()

	readPipe, writePipe, err := os.Pipe()
	if err != nil {
		emit(helperEvent{Event: "error", Message: err.Error()})
		return err
	}
	defer readPipe.Close()

	cmd := exec.Command("gst-launch-1.0", gstPipelineArgs(camera, width, height, fps)...)
	cmd.Env = gstCommandEnv(camera)
	cmd.ExtraFiles = []*os.File{writePipe}
	stderr := &limitedBuffer{max: 4096}
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		writePipe.Close()
		emit(helperEvent{Event: "error", Message: "failed to start gst-launch-1.0: " + err.Error()})
		return err
	}
	writePipe.Close()

	var stopped atomic.Bool
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		stopped.Store(true)
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	emit(helperEvent{Event: "ready", Camera: &camera, Count: len(cameras)})
	emit(helperEvent{Event: "stream", URL: hub.url})

	frameSize := width * height * 4
	frame := make([]byte, frameSize)
	reader := bufio.NewReaderSize(readPipe, frameSize)
	lastText := ""
	var lastTextAt time.Time
	var lastQRSubmit time.Time

	for {
		if _, err := io.ReadFull(reader, frame); err != nil {
			if stopped.Load() {
				_ = cmd.Wait()
				return nil
			}
			_ = cmd.Wait()
			message := "camera stream ended"
			if stderr.Len() > 0 {
				message += ": " + stderr.String()
			}
			emit(helperEvent{Event: "error", Message: message})
			return fmt.Errorf("%s", message)
		}
		now := time.Now()
		if hub.HasClients() || previewPath != "" {
			if encoder == nil {
				encoder, err = startPreviewEncoder(hub, "RGBA", width, height, width, height, fps, previewPath)
				if err != nil {
					message := "preview encoder: " + err.Error()
					emit(helperEvent{Event: "error", Message: message})
					return fmt.Errorf("%s", message)
				}
			}
			if err := encoder.WriteFrame(frame); err != nil {
				message := "preview encoder: " + err.Error()
				emit(helperEvent{Event: "error", Message: message})
				return fmt.Errorf("%s", message)
			}
		}
		if lastQRSubmit.IsZero() || now.Sub(lastQRSubmit) >= 250*time.Millisecond {
			qr.Submit(frame, width, height)
			lastQRSubmit = now
		}
		if encoder != nil {
			if encoder.PreviewReady() {
				emit(helperEvent{Event: "preview"})
			}
			if err := encoder.Err(); err != nil {
				message := "preview encoder: " + err.Error()
				emit(helperEvent{Event: "error", Message: message})
				return fmt.Errorf("%s", message)
			}
		}
		for {
			text, ok := qr.Result()
			if !ok {
				break
			}
			if text == "" {
				continue
			}
			if text != lastText {
				emit(helperEvent{Event: "qr", Text: text})
				lastText = text
			}
			lastTextAt = time.Now()
		}
		if lastText != "" && time.Since(lastTextAt) > 2*time.Second {
			lastText = ""
		}
		if stopped.Load() {
			_ = cmd.Wait()
			return nil
		}
	}
}

func runDecode(path string) error {
	file, err := os.Open(path)
	if err != nil {
		emit(helperEvent{Event: "error", Message: err.Error()})
		return err
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		emit(helperEvent{Event: "error", Message: err.Error()})
		return err
	}
	emit(helperEvent{Event: "decode", Text: decodeQR(img)})
	return nil
}

func main() {
	var (
		listFlag    = flag.Bool("list", false, "list available cameras as JSON")
		scanFlag    = flag.Bool("scan", false, "capture frames and scan for a Wi-Fi QR code")
		decodeFlag  = flag.String("decode", "", "decode a QR code from an image file and exit")
		preferFlag  = flag.String("prefer", "auto", "camera preference: auto, front, or rear")
		previewFlag = flag.String("preview", "", "path for the latest JPEG preview frame")
		widthFlag   = flag.Int("width", 640, "capture width")
		heightFlag  = flag.Int("height", 480, "capture height")
		fpsFlag     = flag.Int("fps", 25, "capture frame rate")
	)
	flag.Parse()

	if *decodeFlag != "" {
		if err := runDecode(*decodeFlag); err != nil {
			os.Exit(1)
		}
		return
	}
	if *listFlag {
		cameras := listCameras()
		emit(helperEvent{Event: "cameras", Cameras: cameras, Count: len(cameras)})
		return
	}
	if *scanFlag {
		if err := runScan(*preferFlag, *previewFlag, *widthFlag, *heightFlag, *fpsFlag); err != nil {
			os.Exit(1)
		}
		return
	}
	flag.Usage()
	os.Exit(2)
}
