import QtQuick
import qs.Common
import qs.Modals.Common

DModal {
    id: root

    visible: false
    layerNamespace: "dms:wifi-qr-scanner"

    property string helperPath: ""
    property string cameraPreference: "auto"
    signal cameraPreferenceRequested(string preference)

    modalWidth: 460
    modalHeight: Math.min(dialog.implicitHeight, screenHeight - Theme.spacingXL * 2)
    directContent: dialog

    onBackgroundClicked: hide()
    onDialogClosed: dialog.stopScanning()

    function show() {
        open();
    }

    function hide() {
        dialog.stopScanning();
        close();
    }

    WifiQRScannerDialog {
        id: dialog

        helperPath: root.helperPath
        cameraPreference: root.cameraPreference
        onRejected: root.hide()
        onDismissRequested: root.hide()
        onCameraPreferenceRequested: preference => root.cameraPreferenceRequested(preference)
    }

    onOpened: {
        Qt.callLater(() => dialog.forceActiveFocus());
        dialog.startScanning();
    }
}
