import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.DCommon.Widgets
import qs.Services
import qs.Widgets
import "WifiQRFormat.js" as WifiQRFormat

Column {
    id: root

    property bool active: false
    property string helperPath: ""
    property string previewPath: ""
    property string cameraPreference: "auto"
    property bool scanning: false
    property bool _restartPending: false
    property string statusText: defaultStatus
    property string activeCameraDescription: ""
    property string activeCameraFacing: ""
    property int cameraCount: 0
    property int previewRevision: 0
    property string lastRejectedText: ""
    property string _cleanupPath: ""

    readonly property string defaultStatus: I18n.trFor("wifiQRScanner", "Point the camera at a Wi-Fi QR code")
    readonly property string cameraButtonLabel: {
        let facing = activeCameraFacing;
        if (!facing && cameraPreference !== "auto")
            facing = cameraPreference;
        let label = facingLabel(facing);
        if (activeCameraDescription.length > 0)
            return label + " · " + activeCameraDescription;
        return label;
    }

    signal cameraPreferenceRequested(string preference)

    spacing: Theme.spacingS

    function facingLabel(facing) {
        if (facing === "front")
            return I18n.trFor("wifiQRScanner", "Front camera");
        if (facing === "rear")
            return I18n.trFor("wifiQRScanner", "Rear camera");
        return I18n.trFor("wifiQRScanner", "Camera");
    }

    function showTransientStatus(message) {
        statusText = message;
        if (scanning)
            statusResetTimer.restart();
    }

    function cycleCamera() {
        const current = activeCameraFacing || (cameraPreference === "rear" ? "rear" : "front");
        const next = current === "front" ? "rear" : "front";
        cameraPreferenceRequested(next);
    }

    function startScanning() {
        if (!active || scanning)
            return;
        if (!NetworkService.networkAvailable) {
            statusText = I18n.trFor("wifiQRScanner", "Network service is unavailable");
            return;
        }
        if (!NetworkService.wifiEnabled) {
            statusText = I18n.trFor("wifiQRScanner", "Wi-Fi is disabled");
            return;
        }
        if (helperPath.length === 0) {
            statusText = I18n.trFor("wifiQRScanner", "Camera unavailable");
            return;
        }
        lastRejectedText = "";
        activeCameraDescription = "";
        activeCameraFacing = "";
        cameraCount = 0;
        previewRevision = 0;
        statusText = defaultStatus;
        scanning = true;
        previewTimer.stop();
        scanProcess.running = true;
    }

    function cleanupPreview() {
        const path = _cleanupPath.length > 0 ? _cleanupPath : previewPath;
        if (path.length === 0)
            return;
        Quickshell.execDetached(["/usr/bin/rm", "-f", path, path + ".tmp"]);
        Quickshell.execDetached(["/bin/sh", "-c", "sleep 0.35; /usr/bin/rm -f -- \"$@\"", "sh", path, path + ".tmp"]);
    }

    function startPreview() {
        if (!scanning || previewRevision > 0)
            return;
        previewRevision = 1;
    }

    function stopScanning() {
        previewTimer.stop();
        previewStartTimer.stop();
        statusResetTimer.stop();
        if (scanProcess.running)
            scanProcess.running = false;
        scanning = false;
        previewRevision = 0;
        cleanupPreview();
    }

    function restartScanning() {
        if (!active)
            return;
        if (scanProcess.running) {
            _restartPending = true;
            stopScanning();
        } else {
            startScanning();
        }
    }

    function handleProcessExit(exitCode) {
        cleanupPreview();
        if (_restartPending) {
            _restartPending = false;
            Qt.callLater(() => startScanning());
            return;
        }
        if (!scanning)
            return;
        scanning = false;
        previewTimer.stop();
        statusResetTimer.stop();
        previewRevision = 0;
        if (statusText === defaultStatus || statusText.length === 0) {
            if (exitCode !== 0)
                statusText = I18n.trFor("wifiQRScanner", "Camera stopped");
        }
    }

    function handleHelperLine(line) {
        let message;
        try {
            message = JSON.parse(line);
        } catch (e) {
            console.warn("wifi-qr-camera: invalid output:", line);
            return;
        }
        if (!message || typeof message !== "object")
            return;
        if (message.event === "ready") {
            const camera = message.camera || null;
            activeCameraDescription = camera?.description || "";
            activeCameraFacing = camera?.facing || "";
            cameraCount = message.count || 0;
            if (scanning)
                statusText = defaultStatus;
        } else if (message.event === "preview") {
            if (scanning) {
                previewTimer.stop();
                previewStartTimer.restart();
            }
        } else if (message.event === "qr") {
            handleDecodedText(message.text || "");
        } else if (message.event === "error") {
            scanProcess.running = false;
            stopScanning();
            statusText = message.message || I18n.trFor("wifiQRScanner", "Camera unavailable");
            if (statusText.indexOf("camera stream ended") >= 0)
                statusText = I18n.trFor("wifiQRScanner", "Camera unavailable");
        }
    }

    function handleDecodedText(text) {
        if (typeof text !== "string" || text.length === 0)
            return;
        const parsed = WifiQRFormat.parse(text);
        if (!parsed) {
            if (text !== lastRejectedText) {
                lastRejectedText = text;
                showTransientStatus(I18n.trFor("wifiQRScanner", "Not a Wi-Fi QR code"));
            }
            return;
        }
        if (parsed.security === "wep") {
            if (text !== lastRejectedText) {
                lastRejectedText = text;
                showTransientStatus(I18n.trFor("wifiQRScanner", "WEP networks are not supported"));
            }
            return;
        }
        if (parsed.enterprise) {
            if (text !== lastRejectedText) {
                lastRejectedText = text;
                showTransientStatus(I18n.trFor("wifiQRScanner", "Enterprise Wi-Fi QR codes need manual setup"));
            }
            return;
        }
        if (parsed.security === "unknown") {
            if (text !== lastRejectedText) {
                lastRejectedText = text;
                showTransientStatus(I18n.trFor("wifiQRScanner", "Unsupported Wi-Fi QR code"));
            }
            return;
        }
        if (NetworkService.isWifiConnecting) {
            showTransientStatus(I18n.trFor("wifiQRScanner", "A Wi-Fi connection is already in progress"));
            return;
        }
        lastRejectedText = "";
        const known = (NetworkService.wifiNetworks || []).find(item => item.ssid === parsed.ssid);
        const saved = (known?.saved ?? false) || (NetworkService.savedWifiNetworks || []).some(item => item.ssid === parsed.ssid);
        if (parsed.secured && !parsed.password && !saved) {
            stopScanning();
            statusText = I18n.trFor("wifiQRScanner", "Password required for %1").arg(parsed.ssid);
            if (typeof PopoutService !== "undefined" && PopoutService && typeof PopoutService.showWifiPasswordModal === "function")
                PopoutService.showWifiPasswordModal(parsed.ssid);
            return;
        }
        if (NetworkService.currentWifiSSID === parsed.ssid && NetworkService.wifiConnected) {
            stopScanning();
            statusText = I18n.trFor("wifiQRScanner", "Already connected to %1").arg(parsed.ssid);
            ToastService.showInfo(statusText);
            return;
        }
        stopScanning();
        statusText = I18n.trFor("wifiQRScanner", "Connecting to %1").arg(parsed.ssid);
        NetworkService.connectToWifi(parsed.ssid, parsed.password, WifiQRFormat.connectionOptions(parsed));
        ToastService.showInfo(statusText);
    }

    onActiveChanged: {
        if (active) {
            Qt.callLater(startScanning);
        } else {
            _restartPending = false;
            stopScanning();
        }
    }

    onCameraPreferenceChanged: {
        if (active) {
            if (scanning)
                restartScanning();
        }
    }

    onPreviewPathChanged: _cleanupPath = previewPath

    Component.onCompleted: {
        _cleanupPath = previewPath;
        if (active)
            Qt.callLater(startScanning);
    }

    Component.onDestruction: {
        _restartPending = false;
        stopScanning();
    }

    Process {
        id: scanProcess

        command: [root.helperPath, "--scan", "--prefer", root.cameraPreference, "--preview", root.previewPath]

        stdout: SplitParser {
            onRead: line => root.handleHelperLine(line)
        }

        stderr: SplitParser {
            onRead: line => {
                if (line.trim().length > 0)
                    console.warn("wifi-qr-camera:", line);
            }
        }

        onExited: exitCode => root.handleProcessExit(exitCode)
    }

    Timer {
        id: previewStartTimer

        interval: 120
        repeat: false
        onTriggered: root.startPreview()
    }

    Timer {
        id: previewTimer

        interval: 250
        repeat: false
        onTriggered: root.previewRevision++
    }

    Timer {
        id: statusResetTimer

        interval: 2500
        repeat: false
        onTriggered: {
            if (root.scanning)
                root.statusText = root.defaultStatus;
        }
    }

    Rectangle {
        id: previewBox

        width: parent.width
        height: Math.min(Math.round(width * 0.68), 250)
        radius: Theme.cornerRadius
        color: Theme.surfaceContainerHigh
        clip: true

        Image {
            id: previewImage

            anchors.fill: parent
            asynchronous: true
            cache: false
            fillMode: Image.PreserveAspectCrop
            smooth: true
            visible: root.scanning && root.previewRevision > 0
            source: {
                if (root.previewRevision <= 0 || root.previewPath.length === 0)
                    return "";
                return "file://" + root.previewPath + "?v=" + root.previewRevision;
            }
            onStatusChanged: {
                if (root.scanning && (status === Image.Ready || status === Image.Error))
                    previewTimer.restart();
            }
        }

        DIcon {
            anchors.centerIn: parent
            name: "photo_camera"
            size: 48
            color: Theme.surfaceVariantText
            visible: !previewImage.visible
        }

        Rectangle {
            anchors.centerIn: parent
            width: Math.round(Math.min(parent.width, parent.height) * 0.62)
            height: width
            color: "transparent"
            radius: Theme.cornerRadius
            border.width: 2
            border.color: Theme.primary
            opacity: previewImage.visible ? 0.88 : 0.35
        }
    }

    Row {
        width: parent.width
        spacing: Theme.spacingS

        DIcon {
            name: root.scanning ? "qr_code_scanner" : "info"
            size: 18
            color: Theme.surfaceVariantText
            anchors.verticalCenter: parent.verticalCenter
        }

        StyledText {
            width: parent.width - 26
            text: root.statusText
            color: Theme.surfaceVariantText
            font.pixelSize: Theme.fontSizeSmall
            wrapMode: Text.Wrap
            anchors.verticalCenter: parent.verticalCenter
        }
    }

    Row {
        width: parent.width
        spacing: Theme.spacingS
        visible: root.cameraCount > 1

        DButton {
            text: root.cameraButtonLabel
            iconName: "cameraswitch"
            variant: "tonal"
            maximumWidth: root.width
            onClicked: root.cycleCamera()
        }
    }
}
