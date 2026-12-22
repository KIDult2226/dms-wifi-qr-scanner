pragma ComponentBehavior: Bound

import QtQuick
import Quickshell.Io
import qs.Modules.Plugins

PluginComponent {
    id: root

    visible: false

    readonly property string pluginDir: {
        let url = Qt.resolvedUrl("./").toString();
        if (url.startsWith("file://"))
            url = url.slice(7);
        try {
            url = decodeURIComponent(url);
        } catch (error) {
        }
        if (!url.endsWith("/"))
            url += "/";
        return url;
    }
    readonly property string helperPath: pluginDir + "bin/wifi-qr-camera"
    readonly property string cameraPreference: pluginData.cameraPreference || "auto"

    function showScanner() {
        modal.show();
    }

    function hideScanner() {
        modal.hide();
    }

    function toggleScanner() {
        if (modal.shouldBeVisible)
            modal.hide();
        else
            modal.show();
    }

    function setCameraPreference(value) {
        if (pluginService && pluginId)
            pluginService.savePluginData(pluginId, "cameraPreference", value);
    }

    WifiQRScannerModal {
        id: modal

        helperPath: root.helperPath
        cameraPreference: root.cameraPreference
        onCameraPreferenceRequested: preference => root.setCameraPreference(preference)
    }

    IpcHandler {
        target: "wifiQRScanner"

        function show(): string {
            root.showScanner();
            return "WIFI_QR_SCANNER_SHOW_SUCCESS";
        }

        function hide(): string {
            root.hideScanner();
            return "WIFI_QR_SCANNER_HIDE_SUCCESS";
        }

        function status(): string {
            return modal.shouldBeVisible ? "visible" : "hidden";
        }
    }
}
