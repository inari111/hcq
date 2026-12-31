import AppKit
import HcqKit
import SwiftUI

/// メインのウィンドウ（設計 8.1）。つながっていれば選んだ表示を出し、そうでなければつながりの状態を出す。
struct MainWindow: View {
    @Environment(AppEnvironment.self) private var env
    @State private var router = KeyRouter()
    @State private var watcher = VisibilityWatcher()

    var body: some View {
        @Bindable var router = router
        let app = env.app
        VStack(spacing: 0) {
            ConnectionBanner()
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
            if app.forbidden { forbiddenBanner }
            if env.api != nil {
                Toolbar()
                WaitStoppedBanner(orgs: app.queue.waitStopped)
                if app.view == .board {
                    BoardView()
                } else {
                    HSplitView {
                        list(app)
                            .frame(minWidth: 260, idealWidth: 360, maxWidth: 560)
                        detail(app)
                            .frame(minWidth: 380, maxWidth: .infinity)
                    }
                }
            } else {
                Text(verbatim: statusText)
                    .font(.headline)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .overlay(alignment: .bottom) { ToastView(toasts: app.toasts) }
        .frame(minWidth: 860, minHeight: 520)
        .environment(router)
        .background(WindowAccessor { window in attach(window) })
        .sheet(isPresented: $router.showingHelp) { QueueKeyHelp() }
        // 閉じるのは、確認を開いたときの依頼。出しているあいだに一覧が変わっても、対象は変わらない（設計 8.4）
        .confirmationDialog(router.closing.map(RequestLabels.closeConfirmation) ?? "",
                            isPresented: $router.confirmingClose, titleVisibility: .visible, presenting: router.closing) { r in
            Button("依頼を閉じる") { router.closeConfirmed(r) }
                .keyboardShortcut(.defaultAction)
            Button("キャンセル", role: .cancel) {}
        }
        .navigationTitle("hcq · \(app.org ?? "all")") // app.js:125
        .task { await poll() }
        .onAppear {
            // ⌘W で閉じて開き直したとき、ビューとウィンドウが使い回されると viewDidMoveToWindow が呼ばれない。
            // 閉じたときに外したキーの監視と見張りを、ここで付け直す。初めて出たときは、まだウィンドウを知らないので何もしない
            if let window = router.window { attach(window) }
        }
        .onDisappear {
            // ウィンドウを閉じたら、キーの監視と読み直しを止める
            router.detach()
            watcher.stop()
            app.visible = false
        }
    }

    @ViewBuilder
    private func list(_ app: AppModel) -> some View {
        switch app.view {
        case .queue: QueueListView()
        case .requests: RequestListView()
        case .plans: PlanListView()
        case .board: EmptyView() // BoardView が、一覧と詳細をまとめて出す
        }
    }

    @ViewBuilder
    private func detail(_ app: AppModel) -> some View {
        switch app.view {
        case .queue:
            ItemDetailView()
        case .requests:
            if let r = app.requests.selected {
                RequestDetailView(request: r, onOpenItem: { key in
                    guard let it = r.linkedItems.first(where: { $0.key == key }) else { return }
                    Task { await app.openItem(it) }
                })
                .id(r.key)
            } else {
                // 選べるものがあるときだけ、選ぶよう案内する（app.js:734、923）
                placeholder(app.requests.list.isEmpty ? "" : "依頼を選んでください")
            }
        case .plans:
            if let p = app.plans.selected {
                PlanDetailView(plan: p).id(p.path)
            } else {
                placeholder(app.plans.plans.isEmpty ? "" : "プランを選んでください")
            }
        case .board: EmptyView()
        }
    }

    private func placeholder(_ text: String) -> some View {
        Text(verbatim: text)
            .foregroundStyle(Tint.muted)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    /// キーの監視と、見えているかの見張りを付ける。2 回呼んでも、監視は 1 つのまま。
    private func attach(_ window: NSWindow) {
        router.attach(window: window, env: env)
        watcher.watch(window, app: env.app)
    }

    /// 403 は token か Origin か Host の誤り。つながりの不具合として、起動し直す案内を出す（設計 7.2）。
    private var forbiddenBanner: some View {
        HStack(spacing: 12) {
            Text("token か Origin か Host が合わない。hcq serve を起動し直す")
            Button("再起動") { Task { await env.serve.restart() } }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.red.opacity(0.15), in: RoundedRectangle(cornerRadius: 6))
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
    }

    /// 1 秒ごとに AppModel.tick を呼ぶ。読み込みの終わりは待たない。待つと、遅い読み込みのあいだ秒が進まず、
    /// 読み直しの間隔（PollPlan）がずれるため。重なった読み込みは LoadGate が飛ばす。
    private func poll() async {
        var second = 0
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(1))
            guard !Task.isCancelled else { return }
            // 終了の途中は読み直さない（設計 6.5）
            if env.isTerminating { continue }
            second += 1
            let now = second
            let app = env.app
            Task { await app.tick(second: now) }
        }
    }

    private var statusText: String {
        switch env.serve.state {
        case .idle: "待機中"
        case .starting: "hcq serve を起動しています"
        case .connected(let c): "hcq serve につながっている（port \(c.port)）"
        case .failed: "hcq serve につながっていない"
        case .stopping: "hcq serve を止めています"
        case .stopped: "hcq serve は止まっている"
        }
    }
}

/// ウィンドウが見えているかを見張り、AppModel に伝える（設計 8.7）。
/// 最小化、アプリを隠した、ほかのウィンドウに全部隠れたときは読まない。見えたら、次の回を待たずに 1 回読む。
@MainActor
private final class VisibilityWatcher {
    private var observers: [NSObjectProtocol] = []
    private var lastVisible: Bool?

    func watch(_ window: NSWindow, app: AppModel) {
        stop()
        // 今の値から始める。始めに見えていれば、つながったときの読み込みと重ねて読まない
        lastVisible = app.visible
        let center = NotificationCenter.default
        let watched: [(Notification.Name, AnyObject)] = [
            (NSWindow.didChangeOcclusionStateNotification, window),
            (NSWindow.didMiniaturizeNotification, window),
            (NSWindow.didDeminiaturizeNotification, window),
            (NSApplication.didHideNotification, NSApp),
            (NSApplication.didUnhideNotification, NSApp),
        ]
        for (name, object) in watched {
            observers.append(center.addObserver(forName: name, object: object, queue: .main) { [weak self, weak window] _ in
                MainActor.assumeIsolated { self?.update(window, app: app) }
            })
        }
        update(window, app: app)
    }

    func stop() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers = []
    }

    private func update(_ window: NSWindow?, app: AppModel) {
        guard let window else { return }
        let visible = !NSApp.isHidden && !window.isMiniaturized && window.occlusionState.contains(.visible)
        guard visible != lastVisible else { return }
        lastVisible = visible
        if visible {
            Task { await app.becameVisible() }
        } else {
            app.visible = false
        }
    }
}

/// SwiftUI のビューが載った NSWindow を知らせる。キーの監視と、見えているかの見張りに使う。
private struct WindowAccessor: NSViewRepresentable {
    let onWindow: @MainActor (NSWindow) -> Void

    func makeNSView(context: Context) -> NSView { ReportingView(onWindow: onWindow) }
    func updateNSView(_ view: NSView, context: Context) {}

    private final class ReportingView: NSView {
        let onWindow: @MainActor (NSWindow) -> Void

        init(onWindow: @escaping @MainActor (NSWindow) -> Void) {
            self.onWindow = onWindow
            super.init(frame: .zero)
        }

        required init?(coder: NSCoder) { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            // ビューを描いている途中に状態を変えないよう、次の回に回す
            Task { @MainActor in onWindow(window) }
        }
    }
}
