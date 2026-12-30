import Foundation

public enum Modifier: Hashable, Sendable { case command, control, option, shift }

public enum KeyAction: Equatable, Sendable {
    case move(Int), switchOrg(Int), switchView(Int), toggleAll, help, choose(Int)
    case primary, reject, comment, reply, snooze, brain, copy, openEvidence, redeliver
    case closeRequest, redeliverRequest, copyAttach, copyPlanPath
    case moveColumn(Int), boardEnter, boardEscape
}

public struct KeyContext: Sendable {
    public var view: AppView
    /// 文字の欄にフォーカスがある
    public var textFocused: Bool
    /// ボタンなどにフォーカスがある。Tab と Return は、ふつうのフォーカス移動と押下に回す
    public var controlFocused: Bool
    /// IME で変換中
    public var markedText: Bool
    public var modifiers: Set<Modifier>
    public var isRepeat: Bool
    public var modalOpen: Bool
    public var detail: ItemDetail?
    /// 出している詳細が、選んでいる項目の詳細か（設計 8.4 節）
    public var detailMatchesSelection: Bool
    /// 進行中で選んでいる依頼か、ボードで詳細を出している依頼
    public var request: RequestView?
    /// プランで選んでいるプラン
    public var plan: PlanView?
    /// ボードで選んでいるカードがある
    public var boardCard: Bool
    /// ボードで詳細を開いている
    public var boardOpen: Bool

    public init(view: AppView, textFocused: Bool = false, controlFocused: Bool = false,
                markedText: Bool = false, modifiers: Set<Modifier> = [], isRepeat: Bool = false,
                modalOpen: Bool = false, detail: ItemDetail? = nil, detailMatchesSelection: Bool = false,
                request: RequestView? = nil, plan: PlanView? = nil,
                boardCard: Bool = false, boardOpen: Bool = false) {
        self.view = view; self.textFocused = textFocused; self.controlFocused = controlFocused
        self.markedText = markedText; self.modifiers = modifiers; self.isRepeat = isRepeat
        self.modalOpen = modalOpen; self.detail = detail; self.detailMatchesSelection = detailMatchesSelection
        self.request = request; self.plan = plan; self.boardCard = boardCard; self.boardOpen = boardOpen
    }
}

/// 1 文字のキーを、動きに変える。nil は、そのまま流す（app.js:493-508、516-543）。
/// `key` は、Shift を反映した文字（"V"、"?"）か、"Tab"、"Return"、"Escape"。
public func keyAction(_ key: String, _ ctx: KeyContext) -> KeyAction? {
    // 文字の欄、変換中、シート・ダイアログの表示中は、裏の画面を操作しない（app.js:494、設計 8.5 節）
    if ctx.textFocused || ctx.markedText || ctx.modalOpen { return nil }
    // ⌘・Ctrl・Option 付きは、ショートカットなので 1 文字のキーに使わない（app.js:495）。Shift は文字に含まれる
    if !ctx.modifiers.isDisjoint(with: [.command, .control, .option]) { return nil }
    // ボタンにフォーカスがあるときの Tab と Return は、ふつうのフォーカス移動と押下に回す
    if ctx.controlFocused, key == "Tab" || key == "Return" { return nil }

    // 押しっぱなしで繰り返すのは、移動だけ。回答や切り替えが連続して起きるのを防ぐ
    if ctx.isRepeat {
        switch key {
        case "j": return .move(1)
        case "k": return .move(-1)
        case "h", "l": return ctx.view == .board ? boardKeyAction(key, ctx) : nil
        default: return nil
        }
    }

    switch key {
    case "j": return .move(1)
    case "k": return .move(-1)
    case "?": return .help
    case "]": return .switchOrg(1)
    case "[": return .switchOrg(-1)
    case "v": return .switchView(1)
    case "V": return .switchView(-1)
    case "Tab": return .toggleAll
    default: break
    }

    switch ctx.view {
    case .queue: return itemKeyAction(key, ctx)
    case .requests: return ctx.request.flatMap { requestKeyAction(key, $0) }
    case .plans: return key == "y" && ctx.plan != nil ? .copyPlanPath : nil
    case .board: return boardKeyAction(key, ctx)
    }
}

/// 進行中の依頼への操作（app.js:862-876）。
private func requestKeyAction(_ key: String, _ r: RequestView) -> KeyAction? {
    switch key {
    case "x": return r.isClosed ? nil : .closeRequest
    case "d": return r.delivery?.state == "undelivered" ? .redeliverRequest : nil
    // 生きている子が無くても受ける。無いことを知らせるため（app.js:872）
    case "y": return .copyAttach
    default: return nil
    }
}

/// ボードのキー（app.js:1300-1320）。カードに効くキーは、詳細を開いているときだけ受ける。見えていないものに効かせないため。
private func boardKeyAction(_ key: String, _ ctx: KeyContext) -> KeyAction? {
    switch key {
    case "h": return .moveColumn(-1)
    case "l": return .moveColumn(1)
    case "Return": return ctx.boardCard ? .boardEnter : nil
    case "Escape": return ctx.boardOpen ? .boardEscape : nil
    default: return ctx.request.map { requestKeyAction(key, $0) } ?? itemKeyAction(key, ctx)
    }
}

/// キューの詳細への操作。別の項目の詳細が出ているあいだは受けない（設計 8.4 節）。
private func itemKeyAction(_ key: String, _ ctx: KeyContext) -> KeyAction? {
    guard ctx.detailMatchesSelection, let d = ctx.detail else { return nil }
    let open = d.status == "open"
    if key.count == 1, let n = Int(key), (1...9).contains(n) {
        // app.js:518-519。選択肢が無い番号は何もしない
        // answer() は open でない項目を断る（app.js:410）
        return d.type == "decision" && open && n <= d.options.count ? .choose(n) : nil
    }
    switch key {
    case "a": return d.primaryAction.isEmpty || !open ? nil : .primary
    case "r": return !d.negativeAction.isEmpty && open ? .reject : nil
    case "c": return open ? .comment : nil
    case "m": return open ? .reply : nil
    case "s": return open ? .snooze : nil
    case "b": return .brain
    case "y": return d.copy.isEmpty ? nil : .copy
    case "o": return d.evidence.isEmpty ? nil : .openEvidence
    case "d": return d.delivery?.state == "undelivered" ? .redeliver : nil
    default: return nil
    }
}

/// メインのウィンドウで処理したキーを、押し続けているあいだ覚える。
/// 確認やシートを出すキーを押し続けると、2 回目からは確認やシートに届く。受け手が無いので、流すとビープが鳴り続ける。
/// 押し直した Return と Esc は 1 回目として届くので、確認やシートはふつうに受け取れる。
public struct HeldKey: Sendable {
    private var code: UInt16?

    public init() {}

    /// 押した 1 回目を覚える。メインのウィンドウで処理しなかったキーは、続きも流すので覚えない。
    public mutating func pressed(_ code: UInt16, handled: Bool) { self.code = handled ? code : nil }

    /// 確認やシートに届いた続きを、消費するか。
    public func swallows(_ code: UInt16, isRepeat: Bool, modalOpen: Bool) -> Bool {
        isRepeat && modalOpen && self.code == code
    }
}

/// 押しっぱなしの 2 回目からを、何もせずに消費するか。消費するのは、1 回目なら処理するキーだけ（設計 8.5）。
/// 流すと、受け手が無いのでビープが鳴り、Tab はフォーカスを動かす。1 回目でも処理しないキーと、
/// 文字の欄・変換中・シートのときのキーは、入力の側に渡すため流す。
public func swallowsRepeat(_ key: String, _ ctx: KeyContext) -> Bool {
    guard ctx.isRepeat, keyAction(key, ctx) == nil else { return false }
    var first = ctx
    first.isRepeat = false
    return keyAction(key, first) != nil
}
