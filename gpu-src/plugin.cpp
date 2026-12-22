#include <QtQml/QQmlExtensionPlugin>
#include <QtQml/qqml.h>

#include "wifigpu.h"

class WifiQrGpuPlugin : public QQmlExtensionPlugin
{
    Q_OBJECT
    Q_PLUGIN_METADATA(IID QQmlExtensionInterface_iid)
public:
    void registerTypes(const char *uri) override
    {
        qmlRegisterType<WifiQrGpuItem>(uri, 1, 0, "WifiQrGpuItem");
    }
};

#include "plugin.moc"
