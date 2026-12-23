package main

import (
	"strings"
	"testing"
)

func TestPipewirePropsSelectFrontRearAndSkipIR(t *testing.T) {
	cameras := []cameraInfo{
		{Target: "a", Description: "Integrated Camera: Integrated C"},
		{Target: "ir", Description: "Integrated Camera: Integrated I"},
		{Target: "b", Description: "Camera 4k: Camera 4k"},
	}
	for _, camera := range cameras {
		if camera.Target == "ir" {
			if !irPattern.MatchString(camera.Description) {
				t.Fatalf("IR camera was not filtered: %q", camera.Description)
			}
		}
	}
	if got := facingFromProps(map[string]any{"api.libcamera.location": "front"}, "内置前摄像头", ""); got != "front" {
		t.Fatalf("libcamera front location gave %q", got)
	}
	if got := facingFromProps(map[string]any{"api.libcamera.location": "back"}, "后置副摄 · OV02B10", ""); got != "rear" {
		t.Fatalf("libcamera back location gave %q", got)
	}
	if got := facingFromProps(nil, "Integrated Camera (V4L2)", "Integrated Camera: Integrated C"); got != "front" {
		t.Fatalf("integrated camera gave %q", got)
	}
	if got := facingFromProps(nil, "Integrated Camera (V4L2)", "Camera 4k: Camera 4k"); got != "rear" {
		t.Fatalf("4k camera gave %q", got)
	}
}

func TestChooseCameraPreferenceAndFallback(t *testing.T) {
	cameras := []cameraInfo{{Target: "front", Facing: "front"}, {Target: "rear", Facing: "rear"}}
	if got, _ := chooseCamera(cameras, "rear"); got.Target != "rear" {
		t.Fatalf("rear preference gave %q", got.Target)
	}
	if got, _ := chooseCamera(cameras, "front"); got.Target != "front" {
		t.Fatalf("front preference gave %q", got.Target)
	}
	if got, _ := chooseCamera(cameras, "auto"); got.Target != "front" {
		t.Fatalf("auto preference gave %q", got.Target)
	}
	if got, _ := chooseCamera(cameras, "missing"); got.Target != "front" {
		t.Fatalf("unknown preference gave %q", got.Target)
	}
	if _, err := chooseCamera(nil, "auto"); err == nil {
		t.Fatal("empty camera list must fail")
	}
}

func TestChooseCameraPrefersRearMainOverRearSub(t *testing.T) {
	cameras := []cameraInfo{
		{Target: "ov02b10", Facing: "rear", Role: "auxiliary"},
		{Target: "ov13b10", Facing: "rear", Role: "main"},
		{Target: "sc820acs", Facing: "front"},
	}
	if got, _ := chooseCamera(cameras, "rear"); got.Target != "ov13b10" {
		t.Fatalf("rear preference picked %q, want rear main", got.Target)
	}
	noRole := []cameraInfo{{Target: "rear-a", Facing: "rear"}, {Target: "rear-b", Facing: "rear"}}
	if got, _ := chooseCamera(noRole, "rear"); got.Target != "rear-a" {
		t.Fatalf("rear fallback changed order: %q", got.Target)
	}
}

func TestBackendPipelineArgs(t *testing.T) {
	const cameraPath = "/base/soc@0/cci@ac7b000/i2c-bus@1/camera-sensor@36"

	libcamera := strings.Join(gstPipelineArgs(cameraInfo{Target: cameraPath, Backend: "libcamera"}, 640, 480, 4), " ")
	for _, want := range []string{
		"libcamerasrc camera-name=" + cameraPath,
		"video/x-raw,pixel-aspect-ratio=1/1",
		"videoscale",
		"format=RGBA,width=640,height=480,framerate=4/1",
		"fdsink fd=3",
	} {
		if !strings.Contains(libcamera, want) {
			t.Fatalf("libcamera pipeline missing %q: %s", want, libcamera)
		}
	}
	if strings.Contains(libcamera, "pipewiresrc") {
		t.Fatalf("libcamera pipeline must not use PipeWire: %s", libcamera)
	}
	if strings.Contains(libcamera, "video/x-raw,width=640,height=480,pixel-aspect-ratio=1/1") {
		t.Fatalf("libcamera pipeline must not request a cropped stream size: %s", libcamera)
	}

	v4l2 := strings.Join(gstPipelineArgs(cameraInfo{Target: "/dev/video0", Backend: "v4l2"}, 640, 480, 4), " ")
	if !strings.Contains(v4l2, "v4l2src device=/dev/video0") || !strings.Contains(v4l2, "videoscale") {
		t.Fatalf("unexpected v4l2 pipeline: %s", v4l2)
	}
}

func TestPrependEnvPath(t *testing.T) {
	if got := prependEnvPath("", "/a"); got != "/a" {
		t.Fatalf("empty path gave %q", got)
	}
	if got := prependEnvPath("/b:/c", "/a"); got != "/a:/b:/c" {
		t.Fatalf("prepend gave %q", got)
	}
	if got := prependEnvPath("/a:/b", "/a"); got != "/a:/b" {
		t.Fatalf("duplicate changed %q", got)
	}
}
