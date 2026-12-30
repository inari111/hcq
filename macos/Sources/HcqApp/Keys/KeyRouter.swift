import AppKit
import AVKit
import HcqKit
import Observation

/// メインのウィンドウの 1 文字のキーを、出している表示への操作に変える（設計 8.5）。
/// キー、「AI に返す」ボタン、コメント欄の Esc と ⌘/Ctrl+Return は、どれもここを通す。同じ確かめを受けさせるため。
@MainActor @Observable
final class KeyRouter {
    /// キー一覧のシートを出しているか
    var showingHelp = false
    /// 依頼を閉じる確認を出しているか
    var confirmingClose = false
    /// 確認を開いたときの依頼。閉じたあとも残し、ダイアログが消えるあいだの文を保つ
    private(set) var closing: RequestView?

    /// キーを受けるメインのウィンドウ。閉じて開き直したときに、監視を付け直すのに使う
    @ObservationIgnored private(set) weak var window: NSWindow?
    @ObservationIgnored private var monitor: Any?
    @ObservationIgnored private var mouseMonitor: Any?
    @ObservationIgnored private var env: AppEnvironment?
    @ObservationIgnored private var held = HeldKey()
    /// 今出しているコメント欄と、その欄がどの項目のものか。項目が変わると、新しい欄に入れ替わる
    @ObservationIgnored private(set) weak var commentView: NSTextView?
    @ObservationIgnored private var commentKey: ItemKey?
    /// カードのドラッグの終わりを見張る
    @ObservationIgnored private var dragWatch: Task<Void, Never>?

    func attach(window: NSWindow, env: AppEnvironment) {
        self.window = window
        self.env = env
        guard monitor == nil else { return }
        // onKeyPress ではなくイベントの監視で受ける。SwiftUI は Tab をフォーカスの移動に取りやすいため（設計 8.5）
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            let consumed = MainActor.assumeIsolated { self?.keyDown(event) ?? false }
            return consumed ? nil : event
        }
        // クリックは消費しない。押したボタンや行は、そのまま動く
        mouseMonitor = NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] event in
            MainActor.assumeIsolated { self?.mouseDown(event) }
            return event
        }
    }

    func detach() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        if let mouseMonitor { NSEvent.removeMonitor(mouseMonitor) }
        monitor = nil
        mouseMonitor = nil
    }

    // MARK: キー

    private func keyDown(_ event: NSEvent) -> Bool {
        if held.swallows(event.keyCode, isRepeat: event.isARepeat, modalOpen: event.window !== window || modalOpen) { return true }
        let consumed = handle(event)
        if !event.isARepeat { held.pressed(event.keyCode, handled: consumed) }
        return consumed
    }

    /// 確認かシートを出しているか。状態を変えてから画面に出るまでに間があるので、状態も見る。
    private var modalOpen: Bool {
        confirmingClose || showingHelp || window?.attachedSheet != nil || NSApp.modalWindow != nil
    }

    /// 処理したら true。true のときだけイベントを消費し、それ以外はそのまま流す（設計 8.5）。
    private func handle(_ event: NSEvent) -> Bool {
        // メインのウィンドウのキーだけを受ける。シートや確認のダイアログが前にあるあいだは、裏の画面を操作しない
        guard let env, let window, event.window === window, window.isKeyWindow,
              !env.isTerminating, !env.app.stopped else { return false }
        let responder = window.firstResponder
        let textView = responder as? NSTextView
        let marked = textView?.hasMarkedText() ?? false
        // 変換中は、Esc と ⌘/Ctrl+Return も含めて、全部を入力の側に渡す（app.js:474、設計 8.5）
        if marked { return false }
        guard let key = Self.keyName(event) else { return false }
        let app = env.app
        let ctx = KeyContext(
            view: app.view,
            textFocused: textView?.isEditable ?? false,
            controlFocused: responder is NSControl && !Self.isInVideo(responder),
            markedText: marked,
            modifiers: Self.modifiers(event.modifierFlags),
            // 押しっぱなしは 1 回として扱う。回答や切り替えが続けて起きないようにする（設計 7.1）
            isRepeat: event.isARepeat,
            modalOpen: modalOpen,
            detail: app.shownDetail,
            detailMatchesSelection: app.shownDetail != nil,
            request: app.shownRequest,
            plan: app.plans.selected,
            boardCard: app.board.selected != nil,
            boardOpen: app.board.open)
        // 押しっぱなしの 2 回目からは、1 回目なら処理するキーを、何もせずに消費する
        guard let action = keyAction(key, ctx) else { return swallowsRepeat(key, ctx) }
        perform(action)
        return true
    }

    /// KeyMap に渡す名前。文字は Shift を反映したもの（"V"、"?"）。Shift+Tab も "Tab" にする（app.js:504 の ev.key と同じ）。
    private static func keyName(_ event: NSEvent) -> String? {
        switch event.keyCode {
        case 48: return "Tab"
        case 36, 76: return "Return"
        case 53: return "Escape"
        default:
            guard let c = event.charactersIgnoringModifiers, !c.isEmpty else { return nil }
            return c
        }
    }

    /// 動画の再生の部品の中か。部品は、画面に出たときに自分のボタンへフォーカスを取る。ユーザーが選んだボタンではないので、
    /// ふつうのボタンと同じに扱うと、動画の付いた項目でだけ Tab が「…も表示」を切り替えなくなる。
    private static func isInVideo(_ responder: NSResponder?) -> Bool {
        var view = responder as? NSView
        while let v = view {
            if v is AVPlayerView { return true }
            view = v.superview
        }
        return false
    }

    private static func modifiers(_ flags: NSEvent.ModifierFlags) -> Set<Modifier> {
        var s: Set<Modifier> = []
        if flags.contains(.command) { s.insert(.command) }
        if flags.contains(.control) { s.insert(.control) }
        if flags.contains(.option) { s.insert(.option) }
        if flags.contains(.shift) { s.insert(.shift) }
        return s
    }

    // MARK: 操作

    func perform(_ action: KeyAction) {
        guard let app = env?.app else { return }
        // 押したときに出ていた詳細。項目への操作は、これにだけ効かせる（設計 8.4）
        let shown = app.shownDetail
        switch action {
        case .move(let delta): app.move(delta)
        case .switchOrg(let delta): Task { await app.switchOrg(delta) }
        case .switchView(let delta): Task { await app.switchView(delta) }
        case .toggleAll: Task { await app.toggleShowAll() }
        case .help: showingHelp = true
        case .choose(let n):
            guard let shown, n <= shown.options.count else { return }
            let choice = shown.options[n - 1].key
            act(shown) { await $0.answer(action: "choose", choice: choice) }
        case .primary:
            guard let shown else { return }
            let action = shown.primaryAction
            act(shown) { await $0.answer(action: action, choice: nil) }
        case .reject: comment(.r)
        case .comment: comment(.c)
        case .reply: comment(.m)
        case .snooze: if let shown { act(shown) { await $0.snooze() } }
        case .brain: if let shown { act(shown) { await $0.toggleBrain() } }
        case .redeliver: if let shown { act(shown) { await $0.redeliver() } }
        case .copy: copy()
        case .openEvidence: if let shown { openEvidence(shown) }
        case .closeRequest: if let r = app.shownRequest { askToClose(r) }
        case .redeliverRequest:
            // 対象は、押したときに出ていた依頼。Task が動くまでに選び直しても変えない（設計 8.4）
            if let r = app.shownRequest { sendRequest { await $0.redeliver(r) } }
        case .copyAttach:
            guard let r = app.shownRequest else { return }
            let text = RequestLabels.attachCommand(r)
            app.requests.copyFinished(text: text, error: text.flatMap(Self.writeToPasteboard))
        case .moveColumn(let delta): app.board.moveColumn(delta)
        case .boardEnter: app.board.enter()
        case .boardEscape: app.board.escape()
        case .copyPlanPath:
            guard let p = app.plans.selected else { return }
            app.plans.copyFinished(error: Self.writeToPasteboard(p.path))
        }
    }

    // MARK: 依頼

    /// 閉じる前に確かめる。画面からは開き直せないため（app.js:843-846）。
    /// x、カードの「完了」ボタン、完了の列へのドラッグは、どれもここを通す。送り中や閉じた直後の依頼では、確認を出さない。
    func askToClose(_ r: RequestView) {
        guard let env, !env.isTerminating, !env.app.stopped, !confirmingClose, env.app.requests.canClose(r) else { return }
        closing = r
        confirmingClose = true
    }

    func closeConfirmed(_ r: RequestView) { sendRequest { await $0.close(r) } }

    // MARK: 完了の列へのドラッグ

    var isDraggingCard: Bool { env?.app.board.dragging != nil }

    /// カードのドラッグを始めた。SwiftUI は、列の外で放したときや Esc でやめたときに知らせないので、マウスのボタンを見て終わりを決める。
    /// 終わりを見落とすと、ボードを読み直しても描き直さないままになる。
    func beginDrag(_ key: String) {
        guard let board = env?.app.board else { return }
        board.beginDrag(key)
        guard board.dragging == key else { return }
        dragWatch?.cancel()
        dragWatch = Task {
            var released = 0
            // 放した直後は、完了の列が受け取るのを待つ
            while released < 4 {
                try? await Task.sleep(for: .milliseconds(100))
                guard !Task.isCancelled, board.dragging == key else { return }
                released = NSEvent.pressedMouseButtons & 1 == 0 ? released + 1 : 0
            }
            board.endDrag()
        }
    }

    /// 完了の列に落とした。まだ閉じられる依頼なら、確認を出す。
    func dropOnDone() -> Bool {
        guard let board = env?.app.board, let key = board.dragging, let request = board.dropOnDone(key)?.request else { return false }
        // ドロップを終えてから確かめる。途中で確認を出すと、ドラッグの絵が残ったままになるため（app.js:1167）
        Task { askToClose(request) }
        return true
    }

    private func sendRequest(_ op: @escaping @MainActor (RequestsModel) async -> Void) {
        guard let app = env?.app else { return }
        Task {
            guard !app.stopped else { return }
            await op(app.requests)
        }
    }

    /// 「AI に返す」ボタン。m と同じ確かめを通す（app.js:342、436-439、528-531）。
    func pressReplyButton() {
        guard let env, !env.isTerminating, !env.app.stopped else { return }
        let shown = env.app.shownDetail
        let ctx = KeyContext(view: env.app.view, detail: shown, detailMatchesSelection: shown != nil)
        guard keyAction("m", ctx) == .reply else { return }
        comment(.replyButton)
    }

    /// 送り先を決めるキー（r・m・c・「AI に返す」・クリック・欄の中の Esc と ⌘/Ctrl+Return）を、CommentController に通す。
    func comment(_ key: CommentKey, isRepeat: Bool = false) {
        guard let app = env?.app, let shown = app.shownDetail else {
            // 選び直して詳細が替わる途中でも、Esc で欄は出られるようにする
            if key == .escape, !isRepeat { leaveComment() }
            return
        }
        let queue = app.queue
        let draft = queue.drafts[shown.key] ?? ""
        switch queue.comment.onKey(key, draft: draft, negativeAction: shown.negativeAction, isRepeat: isRepeat) {
        case .focus:
            focusComment(shown.key)
        case .answer(let action):
            // 送れたら欄を出る。残ると、続けて押した j などが欄に入る（app.js:452-453）
            act(shown) { [weak self] q in
                if await q.answer(action: action, choice: nil) { self?.leaveComment(afterPosting: shown.key) }
            }
        case .reply:
            act(shown) { [weak self] q in if await q.reply() { self?.leaveComment(afterPosting: shown.key) } }
        case .leaveKeepingDraft(let toast):
            leaveComment()
            if toast { app.toasts.show("コメントを下書きにした。次の回答に付く") } // app.js:488
        case .leave:
            leaveComment()
        case .none:
            break
        }
    }

    /// 押したときに出ていた詳細にだけ効かせる。Task が動くまでに詳細が替わっていたら、何もしない（設計 8.4）。
    private func act(_ shown: ItemDetail, _ op: @escaping @MainActor (QueueModel) async -> Void) {
        guard let app = env?.app else { return }
        Task {
            guard !app.stopped, app.shownDetail == shown else { return }
            await op(app.queue)
        }
    }

    private func copy() {
        guard let queue = env?.app.queue, let text = queue.copyText() else { return }
        queue.copyFinished(error: Self.writeToPasteboard(text))
    }

    /// クリップボードに書く。書けなければ、その理由を返す。
    private static func writeToPasteboard(_ text: String) -> String? {
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        return pasteboard.setString(text, forType: .string) ? nil : "クリップボードに書けない"
    }

    /// 最初の証跡を、既定のブラウザで開く（app.js:539、設計 8.6）。
    private func openEvidence(_ shown: ItemDetail) {
        guard let api = env?.app.queue.api, let name = shown.evidence.first else { return }
        NSWorkspace.shared.open(api.evidenceURL(shown.key, name: name))
    }

    // MARK: コメント欄のフォーカス

    /// 項目のコメント欄が出た。`.id(項目の key)` で項目ごとに作るので、欄と項目の組は欄が消えるまで変わらない。
    func commentFieldAppeared(_ view: NSTextView, for key: ItemKey) {
        commentView = view
        commentKey = key
    }

    func commentFieldRemoved(_ view: NSTextView) {
        guard commentView === view else { return }
        commentView = nil
        commentKey = nil
    }

    /// 押したときの項目の欄にだけ入る。描き替えの前で前の項目の欄が残っていると、書いた文がその項目の下書きになるため。
    func focusComment(_ key: ItemKey) {
        guard let view = commentView, commentKey == key, let window = view.window else { return }
        window.makeFirstResponder(view)
    }

    /// 回答か返事を送れたあとに、送った項目の欄を出る。応答を待つ間に別の項目の欄で書き始めていたら、フォーカスを外さない。
    private func leaveComment(afterPosting posted: ItemKey) {
        guard let view = commentView, let window = view.window,
              CommentController.leavesFieldAfterPost(
                fieldFocused: window.firstResponder === view, fieldItem: commentKey, posted: posted) else { return }
        window.makeFirstResponder(nil)
    }

    /// 欄からフォーカスが外れた。送り先を無しに戻す。書いた文は残す（app.js:384-388）。
    func commentLeft() {
        env?.app.queue.comment.leave()
    }

    func leaveComment() {
        guard let view = commentView, let window = view.window, window.firstResponder === view else { return }
        window.makeFirstResponder(nil)
    }

    /// 欄の外のクリックで欄を出る（設計 8.5）。SwiftUI の画面の多くはクリックでフォーカスを取らないので、
    /// 放っておくと欄にフォーカスが残り、次に押した j や a が欄に入る。
    private func mouseDown(_ event: NSEvent) {
        guard let window, event.window === window, let view = commentView, view.window === window else { return }
        // 枠とスクロールバーも欄に含める。欄の中のクリックは AppKit に任せる
        let field = view.enclosingScrollView ?? view
        let frame = field.convert(field.bounds, to: nil)
        if CommentController.clickLeavesField(
            fieldFocused: window.firstResponder === view, fieldFrame: frame, click: event.locationInWindow) {
            leaveComment()
        }
    }
}
