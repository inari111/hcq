import AppKit
import HcqKit
import SwiftUI

/// 詳細の下に固定するコメント欄と「AI に返す」ボタン（app.js:331-347）。
/// 呼ぶ側は `.id(項目の key)` を付ける。同じ項目の読み直しでは作り直さず、変換中の文字と選んだ範囲を保つため（設計 8.5）。
struct CommentBox: View {
    let detail: ItemDetail
    @Environment(AppEnvironment.self) private var env
    @Environment(KeyRouter.self) private var router

    var body: some View {
        let queue = env.app.queue
        let key = detail.key
        VStack(alignment: .trailing, spacing: 8) {
            CommentTextArea(
                itemKey: key,
                text: queue.drafts[key] ?? "",
                placeholder: Self.placeholder(queue.comment.mode),
                onChange: { queue.drafts[key] = $0 },
                router: router)
                .frame(height: 96)
                .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Tint.accent))
            // Vimium などで m が届かない Web 版のために置いたボタン。アプリでも、キーを覚えていなくても返せるように置く（app.js:339-342）
            Button("AI に返す") { router.pressReplyButton() }
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 10)
    }

    /// ⌘+Return で何をするかごとに変える薄字（app.js:352-356）。
    static func placeholder(_ mode: CommentMode) -> String {
        switch mode {
        case .reject: "差し戻す理由（⌘+Enter で送る。Esc でキー操作に戻る）"
        case .reply: "AI に返すコメント（項目は開いたまま。⌘+Enter か「AI に返す」ボタンで送る。Esc でキー操作に戻る）"
        case .none: "コメント（次の回答に付く。回答せずに返すときは「AI に返す」。Esc でキー操作に戻る）"
        }
    }
}

/// NSTextView を包む。SwiftUI の TextEditor では、変換中かどうか（hasMarkedText）を読めず、Esc と ⌘+Return も先に取れないため。
private struct CommentTextArea: NSViewRepresentable {
    /// この欄がどの項目のものか。KeyRouter が、別の項目の欄に入ったり、別の項目の欄を出たりしないために使う
    let itemKey: ItemKey
    let text: String
    let placeholder: String
    let onChange: (String) -> Void
    let router: KeyRouter

    func makeCoordinator() -> Coordinator { Coordinator(onChange: onChange, router: router) }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = CommentTextView.scrollableTextView()
        scroll.drawsBackground = false
        scroll.borderType = .noBorder
        let view = scroll.documentView as! CommentTextView
        view.isRichText = false
        view.allowsUndo = true
        view.drawsBackground = false
        // 文字とカーソルの色を外観に合わせる。ダークモードで、暗い地に暗い文字にならないため
        view.textColor = .textColor
        view.insertionPointColor = .textColor
        view.font = .systemFont(ofSize: NSFont.systemFontSize + 1)
        view.textContainerInset = NSSize(width: 4, height: 6)
        // 引用符やダッシュを勝手に置き換えない。AI に渡すコマンドや識別子が変わるため
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isAutomaticDashSubstitutionEnabled = false
        view.string = text
        view.placeholder = placeholder
        view.delegate = context.coordinator
        view.onCommand = { [weak router] key, isRepeat in router?.comment(key, isRepeat: isRepeat) }
        view.onResign = { [weak router] in router?.commentLeft() }
        router.commentFieldAppeared(view, for: itemKey)
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let view = scroll.documentView as? CommentTextView else { return }
        context.coordinator.onChange = onChange
        // 変換中は触らない。同じ中身なら入れ直さない。入れ直すと、変換中の文字と選んだ範囲が消える（設計 8.5）
        if !view.hasMarkedText(), view.string != text { view.string = text }
        if view.placeholder != placeholder { view.placeholder = placeholder }
    }

    static func dismantleNSView(_ scroll: NSScrollView, coordinator: Coordinator) {
        if let view = scroll.documentView as? NSTextView {
            coordinator.router?.commentFieldRemoved(view)
        }
    }

    @MainActor
    final class Coordinator: NSObject, NSTextViewDelegate {
        var onChange: (String) -> Void
        weak var router: KeyRouter?

        init(onChange: @escaping (String) -> Void, router: KeyRouter) {
            self.onChange = onChange
            self.router = router
        }

        func textDidChange(_ notification: Notification) {
            guard let view = notification.object as? NSTextView else { return }
            onChange(view.string)
        }
    }
}

/// Esc と ⌘/Ctrl+Return を、変換中でないときだけ受ける。変換中は入力の側に渡す（app.js:473-491）。
private final class CommentTextView: NSTextView {
    var placeholder = "" { didSet { needsDisplay = true } }
    var onCommand: ((CommentKey, _ isRepeat: Bool) -> Void)?
    var onResign: (() -> Void)?

    override func keyDown(with event: NSEvent) {
        // 変換中の Esc は変換の取り消し、Return は確定に使う（app.js:474）
        if hasMarkedText() {
            super.keyDown(with: event)
            return
        }
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let isReturn = event.keyCode == 36 || event.keyCode == 76
        // 押しっぱなしの repeat も渡す。CommentController が 1 回目のあとを捨てる（設計 7.1）
        if event.keyCode == 53 {
            onCommand?(.escape, event.isARepeat)
        } else if isReturn, flags.contains(.command) {
            onCommand?(.commandReturn, event.isARepeat)
        } else if isReturn, flags.contains(.control) {
            onCommand?(.controlReturn, event.isARepeat)
        } else {
            super.keyDown(with: event)
        }
    }

    // Tab と Shift+Tab は、タブの文字を入れずにフォーカスを移す。欄の後ろのボタンへ移れるようにする（app.js:340、設計 8.5）
    override func insertTab(_ sender: Any?) {
        window?.selectNextKeyView(sender)
    }

    override func insertBacktab(_ sender: Any?) {
        window?.selectPreviousKeyView(sender)
    }

    override func becomeFirstResponder() -> Bool {
        let became = super.becomeFirstResponder()
        // クリックで欄に入ったときだけ、送り先を無しに戻す。r・m・c で入ったときの送り先は消さない（設計 8.5）。
        // 欄の中のクリックでは戻さない。Web 版も欄を出たときだけ戻す（app.js:384-388）
        if became, let event = NSApp.currentEvent, event.window === window,
           [.leftMouseDown, .rightMouseDown, .otherMouseDown].contains(event.type) {
            onCommand?(.click, false)
        }
        return became
    }

    override func resignFirstResponder() -> Bool {
        let resigned = super.resignFirstResponder()
        // Esc か、欄の外のクリックで出たら、送り先を無しに戻す。書いた文は残す（app.js:384-388）
        if resigned { onResign?() }
        return resigned
    }

    override func didChangeText() {
        super.didChangeText()
        needsDisplay = true
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        guard string.isEmpty, !placeholder.isEmpty else { return }
        let origin = textContainerOrigin
        let padding = textContainer?.lineFragmentPadding ?? 0
        let rect = NSRect(x: origin.x + padding, y: origin.y,
                          width: bounds.width - origin.x * 2 - padding * 2, height: bounds.height - origin.y)
        (placeholder as NSString).draw(in: rect, withAttributes: [
            .font: font ?? NSFont.systemFont(ofSize: NSFont.systemFontSize),
            .foregroundColor: NSColor.placeholderTextColor,
        ])
    }
}
