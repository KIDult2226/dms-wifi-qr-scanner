# Wi-Fi QR Scanner - DMS plugin

A self-contained Dux Modular Shell (DMS) widget plugin for scanning Wi-Fi QR codes with the front or rear camera and connecting through DMS's existing network service.

The plugin does not require rebuilding DMS. The bundled `wifi-qr-camera` helper picks the best backend available:

- **Y900 / TB522FU (Braun service)** — uses the calibrated `org.braun` camera service over D-Bus (`Connect` -> `SOCK_SEQPACKET` shared-memory preview slots). This is the same camera/ISP path used by the Y900 Camera app and DroidLoom: the raw CAMSS stream is processed by Braun with the per-device calibration (`/etc/braun/sc820acs.toml`, `ov02b10.toml`), AE/AWB/CCM/tone mapping and front-camera mirroring. Preview frames arrive already scaled to 816x612 (front) or 800x600 (rear) as BGRA.
- **PipeWire / libcamera systems** — falls back to `libcamerasrc` (requesting the native full-resolution stream and scaling with GStreamer; requesting 640x480 directly from the simple pipeline crops the sensor). When `/usr/lib/tb522fu-camera/lib` exists (Y900's private tuned libcamera), the helper adds it to `LD_LIBRARY_PATH` and sets `LIBCAMERA_IPA_MODULE_PATH` for the child process.
- **V4L2 / UVC cameras** — enumerates capture devices through `pw-dump` (or `/dev/v4l/by-id`) and captures with `gst-launch-1.0 v4l2src`, filtering out IR/metadata nodes.

QR decoding uses pure-Go `gozxing` inside the helper; preview frames are written as JPEG for the QML `Image` preview. No core DMS rebuild is required; the plugin calls `NetworkService.connectToWifi()` from DMS's `qs.Services`.

## Requirements

- DMS >= 2.2.0 (plugin API with widget popout + `ccDetailContent`)
- `gst-launch-1.0` (GStreamer) for libcamera/V4L2 backends; `gst-plugin-libcamera` for libcamera cameras
- `pw-dump` (PipeWire) for device discovery
- On Y900: `braun` camera service (`org.braun`, active local user / `video` group). The plugin binary ships prebuilt for `x86_64` and `aarch64`; `bin/wifi-qr-camera` selects them by `uname -m`.

## Install

```bash
git clone https://github.com/KIDult2226/dms-wifi-qr-scanner.git \
  ~/.config/dms/plugins/wifiQRScanner
dms ipc call plugins reload wifiQRScanner   # or restart DMS
dms ipc call plugins enable wifiQRScanner
```

Then add the **Wi-Fi QR Scanner** widget to Control Center (CC edit mode) or a bar/dock. Tapping the Control Center tile opens the scanner detail; a bar pill opens the scanner in a popout.

## Usage

- Point the camera at a Wi-Fi QR code such as `WIFI:T:WPA;S:MyNetwork;P:secret;H:false;;`.
- The button below the preview switches between front and rear cameras; the same preference is in **Settings -> Plugins -> Wi-Fi QR Scanner -> Scanner camera** (`auto`, `front`, `rear`).
- On successful parse the helper stops the camera and calls DMS `NetworkService.connectToWifi()`. Invalid or unsupported QR codes are reported inline without leaving the scanner.
- The Y900 Braun backend shows a dark preview against a bright backlit window because Braun preserves highlights; normal scenes and a QR code held in front of the tablet expose normally.

## Distribution

The plugin is a single directory (QML + JS + translations + Go helper source and prebuilt helper binaries). It can be:

- Cloned/copied directly into `~/.config/dms/plugins/wifiQRScanner`
- Packaged as a zip/release artifact and extracted there
- Submitted to the DMS plugin registry at https://plugins.duxlabs.dev/

## Build the helper

```bash
cd helper
./build.sh        # writes bin/wifi-qr-camera-linux-{amd64,arm64}
```

## License

MIT
