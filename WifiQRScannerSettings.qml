import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Modules.Plugins

PluginSettings {
    id: root

    pluginId: "wifiQRScanner"

    SelectionSetting {
        settingKey: "cameraPreference"
        label: I18n.trFor("wifiQRScanner", "Scanner camera")
        description: I18n.trFor("wifiQRScanner", "Choose front, rear, or automatic camera selection")
        options: [
            {
                label: I18n.trFor("wifiQRScanner", "Auto camera"),
                value: "auto"
            },
            {
                label: I18n.trFor("wifiQRScanner", "Front camera"),
                value: "front"
            },
            {
                label: I18n.trFor("wifiQRScanner", "Rear camera"),
                value: "rear"
            }
        ]
        defaultValue: "auto"
    }

    StyledText {
        width: parent.width
        wrapMode: Text.Wrap
        text: I18n.trFor("wifiQRScanner", "Uses Braun GPU ISP on Y900, otherwise GStreamer/libcamera or V4L2; the preview is rendered directly through a Qt Quick RHI GPU texture.")
        color: Theme.surfaceVariantText
        font.pixelSize: Theme.fontSizeSmall
    }
}
