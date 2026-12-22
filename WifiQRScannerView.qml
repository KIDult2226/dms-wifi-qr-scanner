import QtQuick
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
    property string cameraPreference: "auto"
    property bool scanning: false
    property bool _restartPending: false
    property string framesPath: ""
    property string gpuQml: ""
    property string statusText: defaultStatus
    property string activeCameraDescription: ""
    property string activeCameraFacing: ""
    property int cameraCount: 0
    property string lastRejectedText: ""

    readonly property bool previewActive: scanning && framesPath.length > 0 && previewLoader.status === Loader.Ready
    readonly property string defaultStatus: I18n.trFor("wifiQRScanner", "Point the camera at a Wi-Fi QR code")
    readonly property string cameraButtonLabel: {
        const facing = activeCameraFacing || (cameraPreference === "rear" ? "rear" : (cameraPreference === "front" ? "front" : ""));
        let label = facingText(facing);
        if (activeCameraDescription.length > 0)
            return label + " · " + activeCameraDescription;
        return label;
    }

    signal cameraPreferenceRequested(string preference)
    signal dismissRequested

    spacing: Theme.spacingM

    function facingText(facing) {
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
            statusText = I18n.trFor("wifiQRScanner", "Camera helper is unavailable");
            return;
        }
        lastRejectedText = "";
        statusText = defaultStatus;
        framesPath = "";
        gpuQml = "";
        scanning = true;
        statusResetTimer.stop();
        scanProcess.running = true;
    }

    function stopScanning() {
        statusResetTimer.stop();
        framesPath = "";
        gpuQml = "";
        if (scanProcess.running)
            scanProcess.running = false;
        scanning = false;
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
        if (_restartPending) {
            _restartPending = false;
            Qt.callLater(startScanning);
            return;
        }
        if (!scanning)
            return;
        scanning = false;
        framesPath = "";
        gpuQml = "";
        statusResetTimer.stop();
        if (statusText === defaultStatus || statusText.length === 0) {
            if (exitCode !== 0)
                statusText = I18n.trFor("wifiQRScanner", "Camera stopped");
        }
    }

    function handleHelperLine(line) {
        let message;
        try {
            message = JSON.parse(line);
        } catch (error) {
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
        } else if (message.event === "frames") {
            if (scanning) {
                framesPath = message.shm_path || "";
                gpuQml = message.gpu_qml || "";
                if (gpuQml.length === 0)
                    showTransientStatus(I18n.trFor("wifiQRScanner", "Camera preview unavailable"));
            }
        } else if (message.event === "qr") {
            handleDecodedText(message.text || "");
        } else if (message.event === "error") {
            scanProcess.running = false;
            stopScanning();
            statusText = message.message || I18n.trFor("wifiQRScanner", "Camera unavailable");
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

        lastRejectedText = "";
        const known = (NetworkService.wifiNetworks || []).find(network => network.ssid === parsed.ssid);
        const saved = known?.saved === true || (NetworkService.savedWifiNetworks || []).some(network => network.ssid === parsed.ssid);
        if (parsed.secured && !parsed.password && !saved) {
            stopScanning();
            dismissRequested();
            Qt.callLater(() => PopoutService.showWifiPasswordModal(parsed.ssid));
            return;
        }
        if (NetworkService.currentWifiSSID === parsed.ssid && NetworkService.wifiConnected) {
            stopScanning();
            ToastService.showInfo(I18n.trFor("wifiQRScanner", "Already connected to %1").arg(parsed.ssid));
            dismissRequested();
            return;
        }
        if (NetworkService.isWifiConnecting) {
            showTransientStatus(I18n.trFor("wifiQRScanner", "A Wi-Fi connection is already in progress"));
            return;
        }

        stopScanning();
        NetworkService.connectToWifi(parsed.ssid, parsed.password, WifiQRFormat.connectionOptions(parsed));
        ToastService.showInfo(I18n.trFor("wifiQRScanner", "Connecting to %1").arg(parsed.ssid));
        dismissRequested();
    }

    function cycleCamera() {
        const current = activeCameraFacing || (cameraPreference === "rear" ? "rear" : "front");
        const next = current === "front" ? "rear" : "front";
        cameraPreferenceRequested(next);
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
        if (active && scanning)
            restartScanning();
    }

    Component.onCompleted: {
        if (active)
            Qt.callLater(startScanning);
    }

    Component.onDestruction: {
        _restartPending = false;
        stopScanning();
    }

    Process {
        id: scanProcess

        command: [root.helperPath, "--scan", "--prefer", root.cameraPreference]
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

        width: root.width
        height: Math.min(Math.round(root.width * 0.75), 320)
        radius: Theme.cornerRadiusM
        color: Theme.surfaceContainerHighest
        clip: true

        Loader {
            id: previewLoader

            anchors.fill: parent
            source: root.gpuQml
            onStatusChanged: {
                if (status === Loader.Error && root.scanning && root.gpuQml.length > 0)
                    root.showTransientStatus(I18n.trFor("wifiQRScanner", "Camera preview unavailable"));
            }
        }

        Binding {
            target: previewLoader.item
            property: "shmPath"
            value: (root.scanning && root.framesPath.length > 0) ? root.framesPath : ""
            when: previewLoader.item !== null
        }

        DIcon {
            anchors.centerIn: parent
            name: "photo_camera"
            size: 48
            color: Theme.surfaceVariantText
            visible: !root.previewActive
        }

        Rectangle {
            anchors.centerIn: parent
            width: Math.round(parent.width * 0.52)
            height: width
            color: "transparent"
            border.width: 2
            border.color: Theme.primary
            radius: Theme.cornerRadiusM
            opacity: root.previewActive ? 0.9 : 0.35
        }
    }

    Row {
        width: parent.width
        spacing: Theme.spacingS

        DIcon {
            anchors.verticalCenter: parent.verticalCenter
            name: root.scanning ? "qr_code_scanner" : "info"
            size: 18
            color: Theme.surfaceVariantText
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
}
