> [!IMPORTANT]
> **Y900 / 8E (SM8750) fork modifications** — maintained by [KIDult2226](https://github.com/KIDult2226) · part of the [Y900 / TB522FU Linux porting hub](https://github.com/KIDult2226/y900-porting).
>
> **通用 / Universal**
> - DMS Network-panel Wi-Fi QR scanner daemon plugin (`wifi-qr-scanner` capability): shared-memory frame ring, `QQuickRhiItem` GPU preview, background Go/gozxing decoder (~4 fps), saved-network/password flows; PipeWire/libcamera or V4L2/GStreamer fallback for non-Braun cameras; architecture-matched `gpu-amd64`/`gpu-arm64` wrappers.
>
> **Y900 / 8E (SM8750) 专用 / specific**
> - Braun `org.braun.Camera1` capture through its calibrated Vulkan ISP; `rear` preference selects the `role=main` rear camera (OV13B10 on Y900) when both rear cameras exist; 816×612@30 fps Adreno shared-memory preview; measured on Y900.
>
> **Branch**: `main` (`ef8c4b4`) · **Distribution**: DMS plugin directory (`~/.config/dms/plugins/wifiQRScanner`); enable via Settings → Plugins or `dms ipc call plugins enable wifiQRScanner`; no standalone package release.

---

# Wi-Fi QR Scanner - DMS plugin

A DMS daemon plugin that scans Wi-Fi QR codes from the front or rear camera and connects through DMS's existing network service.

The scanner is invoked from the existing **Network** panel QR button, not from a separate widget or Control Center tile. The plugin registers the `wifi-qr-scanner` daemon capability; DMS's Network detail button calls `PluginService.invokeCapability("wifi-qr-scanner", "showScanner")` before falling back to the built-in scanner.

## Architecture

- **Camera capture**
  - **Y900 / TB522FU**: uses the Braun camera service (`org.braun.Camera1`) and its calibrated Vulkan ISP (debayer, shading, AWB/CCM, tone LUT, mirror, scaling) on the Adreno GPU. The helper reads the BGRA preview frames from Braun's shared-memory slots. On devices with both rear cameras, the `rear` preference selects the camera Braun marks `role=main` (OV13B10 on Y900) rather than relying on D-Bus order.
  - **Other Linux devices**: enumerates PipeWire/libcamera or V4L2 cameras and runs a `gst-launch-1.0` capture pipeline into raw RGBA frames.
- **GPU preview**
  - The helper publishes raw frames into a small shared-memory ring (`dms-wifi-qr-<uid>-<pid>.shm`, 3 slots, spinlock protected) and emits a `frames` JSON event with the file path and the architecture-matched `gpu-<arch>/GpuPreview.qml` wrapper.
  - The QML modal loads the native **`WifiQrGpuItem`** (`QQuickRhiItem`) from `gpu-amd64/libwifigpu.so` or `gpu-arm64/libwifigpu.so`. Its QRhi renderer uploads each frame as an RGBA8 texture and draws a textured quad through the active Qt Quick RHI backend (OpenGL on Y900/host). BGRA sources are swizzled in the fragment shader; no JPEG/MJPEG encoding or QtMultimedia decode is involved.
  - The shared ring is mapped read-only by the QML item for sequence polling and read-write by the renderer only for the spinlock; pixel data is never written by the QML side.
- **QR decoding**
  - A background Go worker runs gozxing at ~4 fps on a 640x480 downscaled frame, so decoding never blocks the 30fps preview path.
- **Connection**
  - Parsed Wi-Fi QR payloads use the existing DMS `NetworkService` and `PopoutService` flows, including saved-network handling, password prompts, and error toasts.

## Requirements

- Dux Shell / DMS with plugin capability support (`PluginService.invokeCapability`; included in the `KIDult2226/DankMaterialShell` fork).
- Qt 6.7+ with `QQuickRhiItem` (tested with Qt 6.12.1; Arch packages `qt6-base` + `qt6-declarative`).
- Go 1.26+ to rebuild the helper.
- `gst-launch-1.0` and `pw-dump` for non-Braun camera fallback (Y900 Braun path does not need them).
- Architecture-matched `gpu-<arch>/libwifigpu.so` shipped in the repository; on an unsupported architecture, build it with `gpu-src/build.sh` on that machine.

## Install

1. Copy or clone this repository directory to `~/.config/dms/plugins/wifiQRScanner`.
2. Enable the plugin:
   ```bash
   dms ipc call plugins enable wifiQRScanner
   ```
3. Open the DMS Control Center -> Network panel and click the QR icon in the header. Enable **Settings -> Plugins -> Wi-Fi QR Scanner** to choose front/rear/auto camera.
4. The plugin modal can also be controlled by IPC for automation:
   ```bash
   dms ipc call wifiQRScanner show
   dms ipc call wifiQRScanner hide
   dms ipc call wifiQRScanner status
   ```

No Control Center widget or tile is added. If the plugin is disabled, the core Network QR button falls back to the built-in QtMultimedia scanner.

## GPU / CPU notes

On Y900 the heavy camera image processing is already on the Adreno 830 GPU inside Braun (`preview.wgsl`: Bayer debayer, AWB/CCM, tone mapping, mirroring, preview scaling from the imported camera DMA-BUF). The DMS preview path is now also GPU-rendered through `QQuickRhiItem`; there is no MJPEG encoder/decoder or QtMultimedia `MediaPlayer`/`VideoOutput` in the loop.

Measured on Y900 at 816x612 source / 30fps:
- helper process (slot copy into shared ring + 4fps QR worker): ~4% one core
- DMS `qs` during preview: ~6.7% one core (idle ~0.5%), including the QRhi texture upload and textured-quad draw
- no GStreamer preview encoder child and no MJPEG stream

The remaining CPU cost is the CPU-visible Braun shared-memory read/copy and the Qt RHI texture upload. True zero-copy would require Braun to export a dma-buf directly into the Qt RHI texture (a native C++/Wayland bridge), which is outside this single-directory QML plugin.

## Distribution

The plugin is a single directory (QML + JS + translations + Go helper binaries + `gpu-amd64/` and `gpu-arm64/` native QML modules). It can be cloned/copied directly into `~/.config/dms/plugins/wifiQRScanner`, packaged as an archive, or submitted to the DMS plugin registry.

## Build

Helper binaries:
```bash
cd helper
./build.sh   # writes ../bin/wifi-qr-camera-linux-{amd64,arm64}
```

GPU QML module (run on each architecture):
```bash
cd gpu-src
./build.sh   # bakes shaders with qsb, builds libwifigpu.so into ../gpu-<arch>/
```

## License

MIT
