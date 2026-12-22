pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Modules.Plugins

PluginComponent {
    id: root

    property var popoutService: null

    readonly property string pluginDir: {
        let url = Qt.resolvedUrl("./").toString();
        if (url.startsWith("file://"))
            url = url.slice(7);
        try {
            url = decodeURIComponent(url);
        } catch (e) {
        }
        if (!url.endsWith("/"))
            url += "/";
        return url;
    }

    readonly property string helperPath: pluginDir + "bin/wifi-qr-camera"
    readonly property string instanceToken: String(Quickshell.processId) + "-" + Math.floor(Math.random() * 1000000000)
    readonly property string previewPath: (Quickshell.env("XDG_RUNTIME_DIR") || "/tmp") + "/dms-wifi-qr-preview-" + instanceToken + ".jpg"
    readonly property string cameraPreference: pluginData.cameraPreference || "auto"

    function cameraShortLabel() {
        if (cameraPreference === "front")
            return I18n.trFor("wifiQRScanner", "Front camera");
        if (cameraPreference === "rear")
            return I18n.trFor("wifiQRScanner", "Rear camera");
        return I18n.trFor("wifiQRScanner", "Auto camera");
    }

    function setCameraPreference(value) {
        if (pluginService && pluginId)
            pluginService.savePluginData(pluginId, "cameraPreference", value);
    }

    pillIcon: "qr_code_scanner"
    popoutWidth: 440
    popoutHeight: 500

    popoutContent: Component {
        PopoutComponent {
            id: popoutRoot

            headerText: I18n.trFor("wifiQRScanner", "Scan Wi-Fi QR code")
            detailsText: I18n.trFor("wifiQRScanner", "Point the camera at a Wi-Fi QR code")

            WifiQRScannerView {
                width: parent.width
                active: true
                helperPath: root.helperPath
                previewPath: root.previewPath
                cameraPreference: root.cameraPreference
                onCameraPreferenceRequested: preference => root.setCameraPreference(preference)
            }
        }
    }

    ccWidgetIcon: "qr_code_scanner"
    ccWidgetPrimaryText: I18n.trFor("wifiQRScanner", "Wi-Fi QR Scanner")
    ccWidgetSecondaryText: root.cameraShortLabel()
    ccWidgetIsActive: false
    ccWidgetIsToggle: false
    ccWidgetToggleOnTap: false
    ccDetailHeight: 410

    ccDetailContent: Component {
        Rectangle {
            anchors.fill: parent
            radius: Theme.cornerRadius
            color: Theme.cardSurface

            WifiQRScannerView {
                anchors.fill: parent
                anchors.margins: Theme.spacingM
                active: true
                helperPath: root.helperPath
                previewPath: root.previewPath
                cameraPreference: root.cameraPreference
                onCameraPreferenceRequested: preference => root.setCameraPreference(preference)
            }
        }
    }
}
