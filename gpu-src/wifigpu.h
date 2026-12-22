#pragma once

#include <QQuickRhiItem>
#include <QString>
#include <QTimer>

class WifiQrGpuItem : public QQuickRhiItem
{
    Q_OBJECT
    Q_PROPERTY(QString shmPath READ shmPath WRITE setShmPath NOTIFY shmPathChanged)

public:
    explicit WifiQrGpuItem(QQuickItem *parent = nullptr);
    ~WifiQrGpuItem() override;

    QString shmPath() const { return m_path; }
    void setShmPath(const QString &path);

signals:
    void shmPathChanged();

protected:
    QQuickRhiItemRenderer *createRenderer() override;

private slots:
    void pollSequence();

private:
    QString m_path;
    int m_watchFd = -1;
    quint32 m_watchSeq = 0;
    QTimer m_timer;
};
