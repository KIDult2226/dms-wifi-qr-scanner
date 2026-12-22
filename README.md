# Wi-Fi QR Scanner - DMS plugin

A DMS daemon plugin that scans Wi-Fi QR codes from the front or rear camera and connects through DMS's existing network service.

The scanner is invoked from the existing **Network** panel QR button, not from a separate widget or Control Center tile. The plugin registers the `wifi-qr-scanner` capability; DMS calls `PluginService.invokeCapability("wifi-qr-scanner", "showScanner")` from the Network panel button and opens the plugin's modal. If no such plugin is installed or enabled, DMS falls back to its built-in scanner.

For automation or keybindings the daemon also exposes:

```bash
dms ipc call wifiQRScanner show
dms ipc call wifiQRScanner hide
dms ipc call wifiQRScanner status
```

## Backends

The bundled `wifi-qr-camera` helper picks the best available camera path:

- **Y900 / TB522FU (Braun service)** — uses the calibrated `org.braun` camera service over D-Bus (`Connect` -> `SOCK_SEQPACKET` shared-memory preview slots). This is the same camera/ISP path as the Y900 Camera app and DroidLoom: raw CAMSS is processed with the per-device calibration (`/etc/braun/sc820acs.toml`, `ov02b10.toml`), AE/AWB/CCM/tone mapping and front-camera mirroring. Braun previews are BGRA slots (816x612 front / 800x600 rear); the helper scales them to 640x480 for a smooth MJPEG stream and decodes QR codes asynchronously with pure-Go `gozxing`.
- **V4L2 / UVC cameras** — enumerates capture devices through `pw-dump` (or `/dev/v4l/by-id`) and captures with `gst-launch-1.0 v4l2src`, filtering out IR/metadata nodes.
- **libcamera fallback** — uses GStreamer `libcamerasrc` with the native full-resolution stream and `videoscale` (smaller libcamera stream sizes are crops, not scaled images). If `/usr/lib/tb522fu-camera/lib` exists, the helper prepends it to `LD_LIBRARY_PATH` and sets `LIBCAMERA_IPA_MODULE_PATH` for the child process.

Preview frames are served by the helper as a local `multipart/x-mixed-replace` MJPEG HTTP stream on `127.0.0.1` and rendered by Qt Multimedia `MediaPlayer` + `VideoOutput` in the modal. This keeps the preview smooth (~25-30 fps) instead of reloading JPEG files in a QML `Image`, which flickered and updated at only 2-3 fps.

### GPU and CPU usage

On Y900 the heavy camera image processing is already on the Adreno 830 GPU: Braun's Vulkan compute shader (`preview.wgsl`) does Bayer debayer, AWB/CCM, tone mapping, mirroring and preview scaling from the imported camera DMA-BUF into the shared-memory BGRA preview slots. The plugin helper then only transports frames into a local MJPEG stream for `QtMultimedia`.

The preview transport is encoded by a GStreamer child (`fdsrc ! videoparse ! videoconvert ! videoscale ! jpegenc ! multipartmux`), which uses the SIMD-optimized GStreamer/libjpeg-turbo path. On the Y900 this is about 7.6% helper + 15.6% GStreamer encoder CPU on one core at 640x480/30fps, with DMS `MediaPlayer` decode around 2.8%. There is no usable GPU or VAAPI hardware MJPEG encoder on this platform: the Iris hardware encoder only consumes NV12 and produces H.264/H.265, and a GStreamer OpenGL upload/scale/download path benchmarked slower than the SIMD CPU path (0.398 s vs 0.202 s for 96 frames). A pure QML plugin cannot ingest raw BGRA frames into a Qt Quick texture without a compiled C++ QML item; that would be the next step only if a native texture bridge is preferred over single-directory distribution.

## Requirements

- DMS with plugin capability hook (`KIDult2226/DankMaterialShell` main branch); upstream DMS without the hook still uses its built-in scanner, while the plugin modal remains reachable through `dms ipc call wifiQRScanner show`.
- `qt6-multimedia` for the live preview.
- `gst-launch-1.0` and `pw-dump` for the libcamera/V4L2 static fallbacks.
- On Y900: the `braun` camera service (`org.braun`, local user in the `video` group).
- Prebuilt helper binaries ship for `x86_64` and `aarch64`; `bin/wifi-qr-camera` selects them by `uname -m`.

## Install

```bash
git clone https://github.com/KIDult2226/dms-wifi-qr-scanner.git \
  ~/.config/dms/plugins/wifiQRScanner
dms ipc call plugins reload wifiQRScanner   # or restart DMS
dms ipc call plugins enable wifiQRScanner
```

Then click the QR scanner icon in **Control Center -> Network**. No widget or Control Center tile has to be added.

## Usage

- Point the camera at a Wi-Fi QR code such as `WIFI:T:WPA;S:MyNetwork;P:secret;H:false;;`.
- The camera-switch button in the scanner modal header cycles front/rear; the persistent preference is in **Settings -> Plugins -> Wi-Fi QR Scanner -> Scanner camera** (`auto`, `front`, `rear`).
- On a valid Wi-Fi payload the helper stops the camera and the plugin calls `NetworkService.connectToWifi()`. Invalid or unsupported QR codes are reported inline without leaving the scanner.
- On Y900, a heavily backlit scene can look dark in the Braun preview because Braun preserves window highlights; the preview remains calibrated and stable.

## Distribution

The plugin is a single directory (QML + JS + translations + Go helper source and prebuilt helper binaries). It can be cloned/copied into `~/.config/dms/plugins/wifiQRScanner`, packaged as a zip/release, or submitted to the DMS plugin registry at https://plugins.duxlabs.dev/.

## Build the helper

```bash
cd helper
./build.sh        # writes bin/wifi-qr-camera-linux-{amd64,arm64}
```

## License

MIT
