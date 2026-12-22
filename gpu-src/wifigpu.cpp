#include "wifigpu.h"

#include <QFile>
#include <QMatrix4x4>
#include <QQuickRhiItem>
#include <QQuickRhiItemRenderer>
#include <QThread>

#include <rhi/qrhi.h>

#include <cstring>
#include <fcntl.h>
#include <memory>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

namespace {
constexpr quint32 kShmMagic = 0x57515246u;
constexpr quint32 kShmVersion = 1u;
constexpr int kShmHeaderSize = 4096;
constexpr int kOffMagic = 0;
constexpr int kOffVersion = 4;
constexpr int kOffWidth = 8;
constexpr int kOffHeight = 12;
constexpr int kOffFormat = 16;
constexpr int kOffSlots = 20;
constexpr int kOffSlotBytes = 24;
constexpr int kOffSeq = 28;
constexpr int kOffLock = 32;
constexpr quint32 kFormatBgra = 1;
constexpr quint32 kFormatRgba = 2;

constexpr float kVertexData[] = {
    -1.0f, -1.0f, 0.0f, 1.0f,
     1.0f, -1.0f, 1.0f, 1.0f,
    -1.0f,  1.0f, 0.0f, 0.0f,
     1.0f,  1.0f, 1.0f, 0.0f,
};

QShader loadShader(const QString &path)
{
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly))
        return QShader();
    return QShader::fromSerialized(file.readAll());
}

class WifiQrGpuRenderer : public QQuickRhiItemRenderer
{
public:
    ~WifiQrGpuRenderer() override { closeShm(); }

    void initialize(QRhiCommandBuffer *cb) override;
    void synchronize(QQuickRhiItem *item) override;
    void render(QRhiCommandBuffer *cb) override;

private:
    bool openShm(const QString &path);
    void closeShm();
    void lockShm();
    void unlockShm();
    quint32 readU32(int offset) const;
    void resetRhiResources();
    void ensureResources();

    QRhi *m_rhi = nullptr;
    std::unique_ptr<QRhiBuffer> m_vbuf;
    std::unique_ptr<QRhiBuffer> m_ubuf;
    std::unique_ptr<QRhiSampler> m_sampler;
    std::unique_ptr<QRhiTexture> m_texture;
    std::unique_ptr<QRhiShaderResourceBindings> m_srb;
    std::unique_ptr<QRhiGraphicsPipeline> m_pipelineRgba;
    std::unique_ptr<QRhiGraphicsPipeline> m_pipelineBgra;
    bool m_staticUploaded = false;
    bool m_pipelinesDirty = true;
    bool m_uploadPending = false;

    QString m_mappedPath;
    uchar *m_map = nullptr;
    qint64 m_mapSize = 0;
    quint32 m_lastSeq = 0;
    quint32 m_frameFormat = 0;
    int m_frameWidth = 0;
    int m_frameHeight = 0;
    QByteArray m_frame;
};

quint32 WifiQrGpuRenderer::readU32(int offset) const
{
    quint32 value = 0;
    if (m_map && offset >= 0 && qint64(offset + 4) <= m_mapSize)
        std::memcpy(&value, m_map + offset, sizeof(value));
    return value;
}

bool WifiQrGpuRenderer::openShm(const QString &path)
{
    closeShm();
    if (path.isEmpty())
        return false;
    const QByteArray nativePath = QFile::encodeName(path);
    const int fd = ::open(nativePath.constData(), O_RDWR | O_CLOEXEC);
    if (fd < 0)
        return false;
    struct stat st {};
    if (::fstat(fd, &st) != 0 || st.st_size < kShmHeaderSize) {
        ::close(fd);
        return false;
    }
    void *mapped = ::mmap(nullptr, size_t(st.st_size), PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    ::close(fd);
    if (mapped == MAP_FAILED)
        return false;
    m_map = static_cast<uchar *>(mapped);
    m_mapSize = qint64(st.st_size);
    return true;
}

void WifiQrGpuRenderer::closeShm()
{
    if (m_map) {
        ::munmap(m_map, size_t(m_mapSize));
        m_map = nullptr;
        m_mapSize = 0;
    }
}

void WifiQrGpuRenderer::lockShm()
{
    auto *lock = reinterpret_cast<quint32 *>(m_map + kOffLock);
    for (;;) {
        quint32 expected = 0;
        if (__atomic_compare_exchange_n(lock, &expected, 1u, false, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED))
            return;
        QThread::yieldCurrentThread();
    }
}

void WifiQrGpuRenderer::unlockShm()
{
    auto *lock = reinterpret_cast<quint32 *>(m_map + kOffLock);
    __atomic_store_n(lock, 0u, __ATOMIC_RELEASE);
}

void WifiQrGpuRenderer::resetRhiResources()
{
    m_pipelineRgba.reset();
    m_pipelineBgra.reset();
    m_srb.reset();
    m_texture.reset();
    m_vbuf.reset();
    m_ubuf.reset();
    m_sampler.reset();
    m_staticUploaded = false;
    m_pipelinesDirty = true;
}

void WifiQrGpuRenderer::ensureResources()
{
    if (!m_rhi)
        return;
    if (!m_vbuf) {
        m_vbuf.reset(m_rhi->newBuffer(QRhiBuffer::Immutable, QRhiBuffer::VertexBuffer, sizeof(kVertexData)));
        m_vbuf->create();
        m_ubuf.reset(m_rhi->newBuffer(QRhiBuffer::Dynamic, QRhiBuffer::UniformBuffer, 64));
        m_ubuf->create();
        m_sampler.reset(m_rhi->newSampler(QRhiSampler::Linear, QRhiSampler::Linear, QRhiSampler::None,
                                          QRhiSampler::ClampToEdge, QRhiSampler::ClampToEdge,
                                          QRhiSampler::ClampToEdge));
        m_sampler->create();
        m_staticUploaded = false;
    }
    if (m_frameWidth > 0 && m_frameHeight > 0 && (!m_texture || m_texture->pixelSize() != QSize(m_frameWidth, m_frameHeight))) {
        m_texture.reset(m_rhi->newTexture(QRhiTexture::RGBA8, QSize(m_frameWidth, m_frameHeight), 1, {}));
        m_texture->create();
        m_pipelinesDirty = true;
    }
    if (!m_texture || !m_pipelinesDirty)
        return;

    m_pipelineRgba.reset();
    m_pipelineBgra.reset();
    m_srb.reset(m_rhi->newShaderResourceBindings());
    m_srb->setBindings({
        QRhiShaderResourceBinding::uniformBuffer(0, QRhiShaderResourceBinding::VertexStage, m_ubuf.get()),
        QRhiShaderResourceBinding::sampledTexture(1, QRhiShaderResourceBinding::FragmentStage, m_texture.get(), m_sampler.get()),
    });
    m_srb->create();

    const QShader vert = loadShader(QStringLiteral(":/wifgpu/camera.vert.qsb"));
    const QShader fragRgba = loadShader(QStringLiteral(":/wifgpu/camera.frag.qsb"));
    const QShader fragBgra = loadShader(QStringLiteral(":/wifgpu/camera_bgra.frag.qsb"));
    if (!vert.isValid() || !fragRgba.isValid() || !fragBgra.isValid())
        return;

    QRhiVertexInputLayout inputLayout;
    inputLayout.setBindings({ { 4 * sizeof(float) } });
    inputLayout.setAttributes({
        { 0, 0, QRhiVertexInputAttribute::Float2, 0 },
        { 0, 1, QRhiVertexInputAttribute::Float2, 2 * sizeof(float) },
    });

    auto makePipeline = [&](const QShader &frag) {
        auto pipeline = std::unique_ptr<QRhiGraphicsPipeline>(m_rhi->newGraphicsPipeline());
        pipeline->setShaderStages({
            { QRhiShaderStage::Vertex, vert },
            { QRhiShaderStage::Fragment, frag },
        });
        pipeline->setVertexInputLayout(inputLayout);
        pipeline->setShaderResourceBindings(m_srb.get());
        pipeline->setRenderPassDescriptor(renderTarget()->renderPassDescriptor());
        pipeline->setTopology(QRhiGraphicsPipeline::TriangleStrip);
        pipeline->setCullMode(QRhiGraphicsPipeline::None);
        pipeline->create();
        return pipeline;
    };
    m_pipelineRgba = makePipeline(fragRgba);
    m_pipelineBgra = makePipeline(fragBgra);
    m_pipelinesDirty = false;
}

void WifiQrGpuRenderer::initialize(QRhiCommandBuffer *cb)
{
    Q_UNUSED(cb);
    if (m_rhi != rhi()) {
        resetRhiResources();
        m_rhi = rhi();
    } else {
        // The item's color buffer/render target may have been rebuilt on resize.
        m_pipelinesDirty = true;
    }
}

void WifiQrGpuRenderer::synchronize(QQuickRhiItem *item)
{
    auto *gpuItem = static_cast<WifiQrGpuItem *>(item);
    const QString path = gpuItem->shmPath();
    if (path != m_mappedPath) {
        m_mappedPath = path;
        m_lastSeq = 0;
        if (!openShm(path))
            return;
    }
    if (!m_map)
        return;

    auto *seqPtr = reinterpret_cast<quint32 *>(m_map + kOffSeq);
    const quint32 seen = __atomic_load_n(seqPtr, __ATOMIC_ACQUIRE);
    if (seen == 0 || seen == m_lastSeq)
        return;

    lockShm();
    if (readU32(kOffMagic) != kShmMagic || readU32(kOffVersion) != kShmVersion) {
        unlockShm();
        return;
    }
    const quint32 width = readU32(kOffWidth);
    const quint32 height = readU32(kOffHeight);
    const quint32 format = readU32(kOffFormat);
    const quint32 slotCount = readU32(kOffSlots);
    const quint32 slotBytes = readU32(kOffSlotBytes);
    const quint32 seq = readU32(kOffSeq);
    if (seq == 0 || seq == m_lastSeq || width == 0 || height == 0 || width > 8192 || height > 8192
        || slotCount == 0 || slotCount > 16 || slotBytes < width * height * 4
        || (format != kFormatBgra && format != kFormatRgba)) {
        unlockShm();
        return;
    }
    const quint32 slot = (seq - 1) % slotCount;
    const quint64 offset = quint64(kShmHeaderSize) + quint64(slot) * quint64(slotBytes);
    const quint64 frameBytes = quint64(width) * quint64(height) * 4u;
    if (offset + frameBytes > quint64(m_mapSize)) {
        unlockShm();
        return;
    }
    m_frame.resize(int(frameBytes));
    std::memcpy(m_frame.data(), m_map + offset, size_t(frameBytes));
    m_frameWidth = int(width);
    m_frameHeight = int(height);
    m_frameFormat = format;
    m_lastSeq = seq;
    m_uploadPending = true;
    unlockShm();
}

void WifiQrGpuRenderer::render(QRhiCommandBuffer *cb)
{
    if (!m_rhi)
        return;
    ensureResources();
    QRhiResourceUpdateBatch *resourceUpdates = m_rhi->nextResourceUpdateBatch();
    if (!m_staticUploaded && m_vbuf) {
        resourceUpdates->uploadStaticBuffer(m_vbuf.get(), kVertexData);
        m_staticUploaded = true;
    }
    if (m_ubuf) {
        const QMatrix4x4 mvp = m_rhi->clipSpaceCorrMatrix();
        resourceUpdates->updateDynamicBuffer(m_ubuf.get(), 0, 64, mvp.constData());
    }
    if (m_uploadPending && m_texture) {
        QRhiTextureSubresourceUploadDescription subDesc(m_frame.constData(), quint32(m_frame.size()));
        subDesc.setDataStride(quint32(m_frameWidth * 4));
        subDesc.setSourceSize(QSize(m_frameWidth, m_frameHeight));
        resourceUpdates->uploadTexture(m_texture.get(),
                                       QRhiTextureUploadDescription(QRhiTextureUploadEntry(0, 0, subDesc)));
        m_uploadPending = false;
    }

    cb->beginPass(renderTarget(), QColor(0, 0, 0, 0), { 1.0f, 0 }, resourceUpdates);
    const bool havePipeline = m_texture && m_srb && m_pipelineRgba && m_pipelineBgra;
    if (havePipeline) {
        QRhiGraphicsPipeline *pipeline = (m_frameFormat == kFormatBgra) ? m_pipelineBgra.get() : m_pipelineRgba.get();
        cb->setGraphicsPipeline(pipeline);
        const QSize outputSize = renderTarget()->pixelSize();
        cb->setViewport(QRhiViewport(0, 0, outputSize.width(), outputSize.height()));
        cb->setShaderResources(m_srb.get());
        const QRhiCommandBuffer::VertexInput vbufBinding(m_vbuf.get(), 0);
        cb->setVertexInput(0, 1, &vbufBinding);
        cb->draw(4);
    }
    cb->endPass();
}

} // namespace

WifiQrGpuItem::WifiQrGpuItem(QQuickItem *parent)
    : QQuickRhiItem(parent)
{
    setFlag(ItemHasContents, true);
    m_timer.setInterval(10);
    connect(&m_timer, &QTimer::timeout, this, &WifiQrGpuItem::pollSequence);
    m_timer.start();
}

WifiQrGpuItem::~WifiQrGpuItem()
{
    if (m_watchFd >= 0)
        ::close(m_watchFd);
}

QQuickRhiItemRenderer *WifiQrGpuItem::createRenderer()
{
    return new WifiQrGpuRenderer();
}

void WifiQrGpuItem::setShmPath(const QString &path)
{
    if (m_path == path)
        return;
    if (m_watchFd >= 0) {
        ::close(m_watchFd);
        m_watchFd = -1;
    }
    m_path = path;
    m_watchSeq = 0;
    if (!m_path.isEmpty()) {
        const QByteArray nativePath = QFile::encodeName(m_path);
        m_watchFd = ::open(nativePath.constData(), O_RDONLY | O_CLOEXEC);
    }
    emit shmPathChanged();
    update();
}

void WifiQrGpuItem::pollSequence()
{
    if (m_path.isEmpty())
        return;
    if (m_watchFd < 0) {
        const QByteArray nativePath = QFile::encodeName(m_path);
        m_watchFd = ::open(nativePath.constData(), O_RDONLY | O_CLOEXEC);
        if (m_watchFd < 0)
            return;
    }
    quint32 seq = 0;
    if (::pread(m_watchFd, &seq, sizeof(seq), kOffSeq) != ssize_t(sizeof(seq)))
        return;
    if (seq != 0 && seq != m_watchSeq) {
        m_watchSeq = seq;
        update();
    }
}
