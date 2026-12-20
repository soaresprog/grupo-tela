// go-nate-janela: janela do Go Nate no Linux.
// Usa o Qt WebEngine do sistema (o mesmo do KDE): tem WebRTC e captura a tela
// pelo portal (xdg-desktop-portal -> PipeWire), que mostra o seletor do KDE.
// Uso: go-nate-janela http://127.0.0.1:PORTA/?t=TOKEN
#include <QApplication>
#include <QDir>
#include <QIcon>
#include <QMainWindow>
#include <QStandardPaths>
#include <QWebEngineDesktopMediaRequest>
#include <QWebEngineFullScreenRequest>
#include <QWebEngineNewWindowRequest>
#include <QWebEnginePage>
#include <QWebEnginePermission>
#include <QWebEngineProfile>
#include <QWebEngineSettings>
#include <QWebEngineView>
#include <QDesktopServices>
#include <cstdio>

int main(int argc, char **argv) {
    if (argc < 2) {
        std::fprintf(stderr, "uso: %s URL\n", argv[0]);
        return 2;
    }
    // Captura de tela via PipeWire/portal (padrão no Wayland, mas garante).
    QByteArray flags = qgetenv("QTWEBENGINE_CHROMIUM_FLAGS");
    flags += " --enable-features=WebRTCPipeWireCapturer";
    qputenv("QTWEBENGINE_CHROMIUM_FLAGS", flags);

    // No Wayland, força a janela nativa (mesmo se QT_QPA_PLATFORM=xcb estiver
    // no ambiente): assim a captura passa pelo portal do KDE, que deixa a
    // pessoa escolher a tela/janela. Em XWayland o Chromium capturaria um
    // monitor direto, sem perguntar.
    if (!qgetenv("WAYLAND_DISPLAY").isEmpty() && qgetenv("GT_QPA_X11") != "1") qputenv("QT_QPA_PLATFORM", "wayland");

    QApplication::setApplicationName("go-nate");
    QApplication::setDesktopFileName("go-nate");
    QApplication app(argc, argv);
    const QUrl url(QString::fromLocal8Bit(argv[1]));
    const QUrl origem = url.adjusted(QUrl::RemovePath | QUrl::RemoveQuery | QUrl::RemoveFragment);

    // Perfil persistente (guarda o nome digitado) em ~/.local/share/go-nate
    QString dados = QStandardPaths::writableLocation(QStandardPaths::GenericDataLocation) + "/go-nate/webengine";
    QDir().mkpath(dados);
    auto *perfil = new QWebEngineProfile("go-nate", &app);
    perfil->setPersistentStoragePath(dados);
    perfil->setCachePath(dados + "/cache");
    perfil->settings()->setAttribute(QWebEngineSettings::ScreenCaptureEnabled, true);
    perfil->settings()->setAttribute(QWebEngineSettings::FullScreenSupportEnabled, true);
    perfil->settings()->setAttribute(QWebEngineSettings::PlaybackRequiresUserGesture, false);
    perfil->settings()->setAttribute(QWebEngineSettings::JavascriptCanAccessClipboard, true);
    perfil->settings()->setAttribute(QWebEngineSettings::JavascriptCanPaste, true);

    QMainWindow janela;
    janela.setWindowTitle("Go Nate");
    janela.setWindowIcon(QIcon::fromTheme("go-nate", QIcon::fromTheme("video-display")));
    janela.resize(1280, 800);
    janela.setMinimumSize(900, 560);

    auto *view = new QWebEngineView(&janela);
    auto *pagina = new QWebEnginePage(perfil, view);
    view->setPage(pagina);
    janela.setCentralWidget(view);

    // Libera câmera/microfone/tela só para a própria interface local.
    QObject::connect(pagina, &QWebEnginePage::permissionRequested, [origem](QWebEnginePermission p) {
        using T = QWebEnginePermission::PermissionType;
        const auto t = p.permissionType();
        const bool midia = t == T::MediaAudioCapture || t == T::MediaVideoCapture || t == T::MediaAudioVideoCapture ||
                           t == T::DesktopVideoCapture || t == T::DesktopAudioVideoCapture ||
                           t == T::ClipboardReadWrite;
        if (midia && p.origin().adjusted(QUrl::RemovePath) == origem.adjusted(QUrl::RemovePath)) p.grant();
        else p.deny();
    });
    // Com PipeWire a lista tem uma única "tela": escolhê-la abre o seletor do
    // KDE (portal), onde a pessoa escolhe a tela ou a janela de verdade.
    QObject::connect(pagina, &QWebEnginePage::desktopMediaRequested, [](const QWebEngineDesktopMediaRequest &r) {
        auto *telas = r.screensModel();
        if (telas && telas->rowCount() > 0) r.selectScreen(telas->index(0));
        else r.cancel();
    });
    QObject::connect(pagina, &QWebEnginePage::fullScreenRequested, [&janela](QWebEngineFullScreenRequest r) {
        r.accept();
        if (r.toggleOn()) janela.showFullScreen();
        else janela.showNormal();
    });
    // Links externos (README, ajuda) abrem no navegador padrão.
    QObject::connect(pagina, &QWebEnginePage::newWindowRequested, [](QWebEngineNewWindowRequest &r) {
        QDesktopServices::openUrl(r.requestedUrl());
    });
    QObject::connect(pagina, &QWebEnginePage::windowCloseRequested, &janela, &QMainWindow::close);

    view->load(url);
    janela.show();
    return app.exec();
}
