pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets

DDialog {
    id: root

    signal dismissRequested
    signal cameraPreferenceRequested(string preference)

    property string helperPath: ""
    property string cameraPreference: "auto"
    property bool scanning: false

    maximumWidth: 460
    title: I18n.trFor("wifiQRScanner", "Scan Wi-Fi QR code")
    supportingText: view.statusText
    contentSpacing: Theme.spacingM

    function startScanning() {
        if (scanning)
            return;
        scanning = true;
        view.active = true;
    }

    function stopScanning() {
        scanning = false;
        view.active = false;
    }

    WifiQRScannerView {
        id: view

        width: parent.width
        active: root.scanning
        helperPath: root.helperPath
        cameraPreference: root.cameraPreference
        onCameraPreferenceRequested: preference => root.cameraPreferenceRequested(preference)
        onDismissRequested: root.dismissRequested()
    }

    headerActions: [
        DActionButton {
            visible: view.cameraCount > 1
            iconName: "cameraswitch"
            Accessible.name: I18n.trFor("wifiQRScanner", "Switch camera")
            tooltipText: I18n.trFor("wifiQRScanner", "Switch camera")
            iconSize: Theme.iconSize - 4
            iconColor: Theme.surfaceText
            onClicked: view.cycleCamera()
        }
    ]

    actions: [
        DButton {
            text: I18n.trFor("wifiQRScanner", "Cancel")
            variant: "text"
            onClicked: root.rejected()
        }
    ]
}
