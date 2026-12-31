import HcqKit
import SwiftUI

/// 進行中とプランの一覧の枠。暗いサイドバーに行を縦に並べる。
/// 選んだ行が見えるように動かすのは、revealKey が変わったときだけ。読み直しだけでは動かさない（app.js:240-250、設計 8.7）。
struct SidebarList<Rows: View>: View {
    struct RevealKey: Equatable {
        let view: AppView
        let org: String?
        let selection: String?
        let showAll: Bool
    }

    let revealKey: RevealKey
    /// 今ある行。選んだ行がまだ無ければ、行がそろうまで動かすのを待つ
    let ids: [String]
    @ViewBuilder let rows: Rows
    @State private var revealed: RevealKey?

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 0) { rows }
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .onChange(of: revealKey, initial: true) { reveal(proxy) }
            .onChange(of: ids) { reveal(proxy) }
        }
        .background(Color.sidebar)
        // 地が暗いので、外観にかかわらず暗い側の色で描く
        .environment(\.colorScheme, .dark)
    }

    private func reveal(_ proxy: ScrollViewProxy) {
        guard revealKey != revealed, let sel = revealKey.selection, ids.contains(sel) else { return }
        revealed = revealKey
        proxy.scrollTo(sel)
    }
}

/// 一覧の 1 行。上から、印の並び、題、補足（app.css:54-58、112）。
struct SidebarRow<Meta: View>: View {
    let title: String
    let sub: String
    let faded: Bool
    let selected: Bool
    @ViewBuilder let meta: Meta

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            FlowLayout(spacing: 6) { meta }.font(.caption)
            Text(verbatim: title)
                .foregroundStyle(faded ? AnyShapeStyle(Tint.muted) : AnyShapeStyle(.primary))
            if !sub.isEmpty { Text(verbatim: sub).font(.caption).foregroundStyle(Tint.muted) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12)
        .padding(.vertical, 7)
        .background(selected ? AnyShapeStyle(Tint.selection) : AnyShapeStyle(.clear))
        .overlay(alignment: .bottom) { Rectangle().fill(Tint.border).frame(height: 1) }
        .contentShape(Rectangle())
    }
}
