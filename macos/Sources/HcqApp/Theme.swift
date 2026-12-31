import HcqKit
import SwiftUI

/// Web 版の色（internal/web/static/app.css:1-14）。明るい外観と暗い外観で値を変える。
/// 外観は SwiftUI の環境から読む。暗いサイドバーは `.environment(\.colorScheme, .dark)` で暗い側の値になる。
struct Tint: ShapeStyle {
    let light: UInt32
    let dark: UInt32

    func resolve(in environment: EnvironmentValues) -> Color.Resolved {
        Color(hex: environment.colorScheme == .dark ? dark : light).resolve(in: environment)
    }

    static let accent = Tint(light: 0x196c60, dark: 0x89dac1)
    static let accentSoft = Tint(light: 0xe7f5ef, dark: 0x1b3834)
    static let selection = Tint(light: 0xddf1ea, dark: 0x24443e)
    static let card = Tint(light: 0xf6f7f9, dark: 0x1e2329)
    static let border = Tint(light: 0xd9dee3, dark: 0x3a4149)
    static let muted = Tint(light: 0x5b6570, dark: 0x9aa4ae)
    static let okBackground = Tint(light: 0xe6f4ea, dark: 0x16311f)
    static let okText = Tint(light: 0x1e7e34, dark: 0x6fce8b)
    static let ngBackground = Tint(light: 0xfdeaea, dark: 0x391d20)
    static let ngText = Tint(light: 0xb02a37, dark: 0xe58790)

    static func priority(_ p: String) -> Tint {
        switch p {
        case "P0": Tint(light: 0xb02a37, dark: 0xe58790)
        case "P1": Tint(light: 0x92600a, dark: 0xe2b45e)
        case "P2": Tint(light: 0x196c60, dark: 0x89dac1)
        default: Tint(light: 0x5b6570, dark: 0x9aa4ae)
        }
    }
}

/// ボードの色。
extension Tint {
    /// 列の色（app.css の .col の --tone）。
    static func column(_ col: BoardColumnID) -> Tint {
        switch col {
        case .yourTurn: accent
        case .check: ngText
        case .working: Tint(light: 0x6185df, dark: 0x6185df)
        case .done: muted
        }
    }

    /// org の印の色（app.css の .card .org b と .color-1〜4）。番号は BoardNav.orgColorIndex。
    static func org(_ index: Int) -> (background: Tint, text: Tint) {
        switch index {
        case 1: (Tint(light: 0xfce4d2, dark: 0xfce4d2), Tint(light: 0x984321, dark: 0x984321))
        case 2: (Tint(light: 0xe2e9ff, dark: 0xe2e9ff), Tint(light: 0x354ba3, dark: 0x354ba3))
        case 3: (Tint(light: 0xeae1ff, dark: 0xeae1ff), Tint(light: 0x6844a2, dark: 0x6844a2))
        case 4: (Tint(light: 0xffe1eb, dark: 0xffe1eb), Tint(light: 0x973364, dark: 0x973364))
        default: (accentSoft, accent)
        }
    }

    /// 子の状態の丸の色（app.css の .kid.s-*）。
    static func childStatus(_ status: String) -> Tint {
        switch status {
        case "working": okText
        case "done", "idle": priority("P2")
        case "blocked": priority("P1")
        case "error": ngText
        default: muted
        }
    }
}

extension Color {
    init(hex: UInt32) {
        self.init(.sRGB,
                  red: Double((hex >> 16) & 0xff) / 255,
                  green: Double((hex >> 8) & 0xff) / 255,
                  blue: Double(hex & 0xff) / 255)
    }

    /// Web 版の見出しの色（app.css:19）。一覧のサイドバーの地に使う。
    static let sidebar = Color(hex: 0x202628)
}

/// キーの印（app.css:40 の kbd）。
struct Kbd: View {
    let key: String
    init(_ key: String) { self.key = key }

    var body: some View {
        Text(verbatim: key)
            .font(.system(size: 11, weight: .bold, design: .monospaced))
            .padding(.horizontal, 5)
            .padding(.vertical, 1)
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Tint.border))
    }
}

/// 丸い印（app.css:61-63、89、93 の tag）。
struct Tag: View {
    let text: String
    var kind: TagStyle = .plain

    init(text: String, kind: TagStyle = .plain) {
        self.text = text
        self.kind = kind
    }

    init(_ tag: (text: String, style: TagStyle)) { self.init(text: tag.text, kind: tag.style) }

    var body: some View {
        Text(verbatim: text)
            .font(.caption)
            .padding(.horizontal, 6)
            .foregroundStyle(foreground)
            .background(background, in: Capsule())
            .overlay(Capsule().strokeBorder(kind == .plain || kind == .queued ? AnyShapeStyle(Tint.border) : AnyShapeStyle(.clear)))
    }

    private var foreground: AnyShapeStyle {
        switch kind {
        case .warn: AnyShapeStyle(Tint.ngText)
        case .ok: AnyShapeStyle(Tint.okText)
        case .accent: AnyShapeStyle(Tint.accent)
        case .queued: AnyShapeStyle(Tint.muted)
        case .plain: AnyShapeStyle(.primary)
        }
    }

    private var background: AnyShapeStyle {
        switch kind {
        case .warn: AnyShapeStyle(Tint.ngBackground)
        case .ok: AnyShapeStyle(Tint.okBackground)
        case .accent: AnyShapeStyle(Tint.accentSoft)
        case .plain, .queued: AnyShapeStyle(.clear)
        }
    }
}

/// 赤い地の注記（app.css:91 の undelivered）。
struct WarningText: View {
    let text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Text(verbatim: text)
            .foregroundStyle(Tint.ngText)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Tint.ngBackground, in: RoundedRectangle(cornerRadius: 8))
    }
}

/// 使えるキーの案内。「キー 説明」の形の文を、最初の空白で分けて出す（app.js:325-330、783-787）。
struct KeyHints: View {
    let hints: [String]

    var body: some View {
        HStack(spacing: 14) {
            ForEach(hints, id: \.self) { hint in
                let space = hint.firstIndex(of: " ") ?? hint.endIndex
                HStack(spacing: 4) {
                    Kbd(String(hint[..<space]))
                    Text(verbatim: String(hint[space...]).trimmingCharacters(in: .whitespaces))
                }
            }
        }
        .font(.callout)
        .foregroundStyle(Tint.muted)
    }
}

/// 横に並べ、入りきらなければ折り返す。一覧の行の印は数が変わるため（app.css:56 の flex-wrap）。
struct FlowLayout: Layout {
    var spacing: CGFloat = 6
    var lineSpacing: CGFloat = 2

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        var x: CGFloat = 0, y: CGFloat = 0, lineHeight: CGFloat = 0, widest: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            if x > 0, x + size.width > width {
                y += lineHeight + lineSpacing
                x = 0
                lineHeight = 0
            }
            x += size.width + spacing
            widest = max(widest, x - spacing)
            lineHeight = max(lineHeight, size.height)
        }
        return CGSize(width: min(widest, width), height: y + lineHeight)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX, y = bounds.minY, lineHeight: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            if x > bounds.minX, x + size.width > bounds.maxX {
                y += lineHeight + lineSpacing
                x = bounds.minX
                lineHeight = 0
            }
            s.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
            x += size.width + spacing
            lineHeight = max(lineHeight, size.height)
        }
    }
}
