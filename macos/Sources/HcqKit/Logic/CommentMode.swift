import CoreGraphics
import Foundation

/// ⌘+Return で何をするか（app.js:352-366）。none は、次の回答に付く下書きにする。
public enum CommentMode: Equatable, Sendable { case none, reject, reply }

public enum CommentKey: Equatable, Sendable {
    case r, m, replyButton, c, click, commandReturn, controlReturn, escape
}

public enum CommentEffect: Equatable, Sendable {
    case focus
    case answer(action: String)
    case reply
    /// 欄を出て、下書きは残す。toast が true なら「コメントを下書きにした。次の回答に付く」を出す
    case leaveKeepingDraft(toast: Bool)
    case leave
    case none
}

public struct CommentController: Equatable, Sendable {
    public var mode: CommentMode
    public init(mode: CommentMode = .none) { self.mode = mode }

    /// 送り先は、欄に入ったキーで決まる。戻さないと、あとで欄をクリックして書いた ⌘+Return が、
    /// 気づかずに差し戻しか AI への返事になる（app.js:352-366）。
    public mutating func onKey(_ k: CommentKey, draft: String, negativeAction: String?, isRepeat: Bool = false) -> CommentEffect {
        // 押しっぱなしは 1 回として扱う。最初の POST がすぐ失敗して送り先が残っていても、
        // 続く repeat で送り直さないため（設計 7.1）
        if isRepeat { return .none }
        let hasDraft = !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let negative = (negativeAction?.isEmpty ?? true) ? nil : negativeAction
        switch k {
        case .r:
            // app.js:523-526。下書きがあればすぐ差し戻し、無ければ理由を書く欄に移る
            guard let negative else { return .none }
            if hasDraft { return .answer(action: negative) }
            mode = .reject
            return .focus
        case .m, .replyButton:
            // app.js:436-439。下書きがあればすぐ AI に返し、無ければ返事を書く欄に移る
            if hasDraft { return .reply }
            mode = .reply
            return .focus
        case .c:
            mode = .none
            return .focus
        case .click:
            mode = .none
            return .none
        case .escape:
            leave()
            return .leave
        case .commandReturn, .controlReturn:
            // app.js:481-490
            if mode == .reject, let negative { return .answer(action: negative) }
            if mode == .reply { return .reply }
            leave()
            return .leaveKeepingDraft(toast: hasDraft)
        }
    }

    /// 欄を出たとき（Esc、欄の外のクリック、項目や表示の切り替え）。書いた文は消さない。
    public mutating func leave() { mode = .none }

    /// 欄にフォーカスがあり、欄の外をクリックしたら、欄を出る（設計 8.5）。
    /// fieldFrame と click は、同じ座標（ウィンドウの座標）で渡す。
    public static func clickLeavesField(fieldFocused: Bool, fieldFrame: CGRect, click: CGPoint) -> Bool {
        fieldFocused && !fieldFrame.contains(click)
    }

    /// 回答か返事を送れたあとに、欄を出るか。出るのは、フォーカスのある欄が、送った項目の欄のときだけ。
    /// 応答を待つ間に別の項目の欄で書き始めていたら、そのまま書かせる。フォーカスを外すと、
    /// 続けて打った文字が 1 文字のキーとして効き、その項目に回答が送られる（app.js:262-263）。
    public static func leavesFieldAfterPost(fieldFocused: Bool, fieldItem: ItemKey?, posted: ItemKey) -> Bool {
        fieldFocused && fieldItem == posted
    }
}
