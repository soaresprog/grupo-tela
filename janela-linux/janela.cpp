// go-nate-janela: janela do Go Nate no Linux.
// Usa o Qt WebEngine do sistema (o mesmo do KDE): tem WebRTC e captura a tela
// pelo portal (xdg-desktop-portal -> PipeWire), que mostra o seletor do KDE.
// Uso: go-nate-janela http://127.0.0.1:PORTA/?t=TOKEN
// Método de captura (variável GT_CAPTURA, escolhido nas Configurações do app):
//   auto   -> portal no Wayland, X11 numa sessão X11
//   portal -> xdg-desktop-portal + PipeWire (seletor do KDE)
//   x11    -> janela pelo XWayland; lista própria de telas e janelas X11
#include <QAction>
#include <QApplication>
#include <QDialog>
#include <QDialogButtonBox>
#include <QDir>
#include <QEvent>
#include <QIcon>
#include <QLabel>
#include <QListWidget>
#include <QMainWindow>
#include <QVBoxLayout>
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
#include <QPushButton>
#include <cstdio>

int main(int argc, char **argv) {
    if (argc < 2) {
        std::fprintf(stderr, "uso: %s URL\n", argv[0]);
        return 2;
    }
    const bool wayland = !qgetenv("WAYLAND_DISPLAY").isEmpty();
    QByteArray captura = qgetenv("GT_CAPTURA");
    if (qgetenv("GT_QPA_X11") == "1") captura = "x11";   // compatibilidade
    if (captura != "portal" && captura != "x11") captura = wayland ? "portal" : "x11";
    const bool x11 = captura == "x11";

    QByteArray flags = qgetenv("QTWEBENGINE_CHROMIUM_FLAGS");
    // Ao maximizar, a GPU não conseguia recriar a superfície de desenho
    // (eglSwapBuffers 0x3003 no log) e o processo morria. A composição por
    // software evita isso; o vídeo continua fluindo. GT_GPU=1 volta ao normal.
    if (qgetenv("GT_GPU") != "1") flags += " --disable-gpu-compositing";
    if (x11) {
        // Captura direta pelo X11: a janela precisa rodar no XWayland.
        flags += " --disable-features=WebRTCPipeWireCapturer";
        qputenv("QT_QPA_PLATFORM", "xcb");
    } else {
        // Portal + PipeWire. No Wayland força a janela nativa (mesmo se
        // QT_QPA_PLATFORM=xcb estiver no ambiente): assim a captura passa
        // pelo portal do KDE, que deixa a pessoa escolher a tela/janela.
        flags += " --enable-features=WebRTCPipeWireCapturer";
        if (wayland) qputenv("QT_QPA_PLATFORM", "wayland");
    }
    qputenv("QTWEBENGINE_CHROMIUM_FLAGS", flags);
    std::fprintf(stderr, "go-nate-janela: captura %s\n", captura.constData());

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
    // No modo X11 vêm as telas e as janelas X11: mostra uma lista para escolher.
    QObject::connect(pagina, &QWebEnginePage::desktopMediaRequested, [&janela](const QWebEngineDesktopMediaRequest &r) {
        auto *telas = r.screensModel();
        auto *janelas = r.windowsModel();
        const int nt = telas ? telas->rowCount() : 0, nj = janelas ? janelas->rowCount() : 0;
        if (nt + nj == 0) { r.cancel(); return; }
        if (nt == 1 && nj == 0) { r.selectScreen(telas->index(0)); return; }

        QDialog dlg(&janela);
        dlg.setWindowTitle("Go Nate — escolha o que compartilhar");
        dlg.resize(460, 420);
        auto *lay = new QVBoxLayout(&dlg);
        lay->addWidget(new QLabel("Escolha a tela ou a janela:"));
        auto *lista = new QListWidget(&dlg);
        lay->addWidget(lista);
        for (int i = 0; i < nt; ++i) {
            auto *it = new QListWidgetItem(QIcon::fromTheme("video-display"), "Tela: " + telas->index(i).data().toString(), lista);
            it->setData(Qt::UserRole, i);
        }
        for (int i = 0; i < nj; ++i) {
            auto *it = new QListWidgetItem(QIcon::fromTheme("window"), "Janela: " + janelas->index(i).data().toString(), lista);
            it->setData(Qt::UserRole, nt + i);
        }
        lista->setCurrentRow(0);
        auto *botoes = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel, &dlg);
        botoes->button(QDialogButtonBox::Ok)->setText("Compartilhar");
        botoes->button(QDialogButtonBox::Cancel)->setText("Cancelar");
        lay->addWidget(botoes);
        QObject::connect(botoes, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
        QObject::connect(botoes, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
        QObject::connect(lista, &QListWidget::itemDoubleClicked, &dlg, &QDialog::accept);
        if (dlg.exec() != QDialog::Accepted || !lista->currentItem()) { r.cancel(); return; }
        const int n = lista->currentItem()->data(Qt::UserRole).toInt();
        if (n < nt) r.selectScreen(telas->index(n));
        else r.selectWindow(janelas->index(n - nt));
    });

    // Tela cheia. A página pede (requestFullscreen / exitFullscreen) e a
    // janela acompanha; ao sair, volta como estava antes (maximizada ou não).
    // Se a janela sair da tela cheia por fora (atalho do KDE, Esc), a página
    // também sai, para os dois nunca ficarem desencontrados.
    struct EstadoCheia { bool pagina = false; bool maximizada = false; bool jaEstava = false; QByteArray geometria; };
    auto *cheia = new EstadoCheia;
    auto *sairCheia = new QAction(&janela);
    sairCheia->setShortcut(Qt::Key_Escape);
    sairCheia->setShortcutContext(Qt::WindowShortcut);
    sairCheia->setEnabled(false);
    janela.addAction(sairCheia);
    QObject::connect(sairCheia, &QAction::triggered, pagina, [pagina] { pagina->triggerAction(QWebEnginePage::ExitFullScreen); });

    QObject::connect(pagina, &QWebEnginePage::fullScreenRequested, &janela, [&janela, cheia, sairCheia](QWebEngineFullScreenRequest r) {
        r.accept();
        cheia->pagina = r.toggleOn();
        sairCheia->setEnabled(r.toggleOn());
        if (r.toggleOn()) {
            cheia->jaEstava = janela.isFullScreen();   // a pessoa já tinha posto a janela em tela cheia
            if (!cheia->jaEstava) {
                cheia->maximizada = janela.isMaximized();
                cheia->geometria = janela.saveGeometry();
                janela.showFullScreen();
            }
        } else if (janela.isFullScreen() && !cheia->jaEstava) {
            if (cheia->maximizada) janela.showMaximized();
            else {
                janela.showNormal();
                if (!cheia->geometria.isEmpty()) janela.restoreGeometry(cheia->geometria);
            }
        }
    });

    // Filtro de eventos: percebe quando o gerenciador de janelas tira a
    // janela da tela cheia sem a página pedir.
    struct FiltroCheia : QObject {
        QWebEnginePage *pagina; EstadoCheia *cheia;
        FiltroCheia(QObject *pai, QWebEnginePage *p, EstadoCheia *c) : QObject(pai), pagina(p), cheia(c) {}
        bool eventFilter(QObject *o, QEvent *e) override {
            if (e->type() == QEvent::WindowStateChange) {
                auto *w = static_cast<QWidget *>(o);
                if (!w->isFullScreen() && cheia->pagina) {
                    cheia->pagina = false;
                    pagina->triggerAction(QWebEnginePage::ExitFullScreen);
                }
            }
            return false;
        }
    };
    janela.installEventFilter(new FiltroCheia(&janela, pagina, cheia));
    // Links externos (README, ajuda) abrem no navegador padrão.
    QObject::connect(pagina, &QWebEnginePage::newWindowRequested, [](QWebEngineNewWindowRequest &r) {
        QDesktopServices::openUrl(r.requestedUrl());
    });
    QObject::connect(pagina, &QWebEnginePage::windowCloseRequested, &janela, &QMainWindow::close);

    view->load(url);
    janela.show();
    return app.exec();
}
