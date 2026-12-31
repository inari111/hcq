import HcqKit
import SwiftUI

/// 依頼の出来事を新しい順に出す。多いときは新しい 10 件だけを出し、残りは押すと出す（app.js:795-823）。
struct TimelineView: View {
    let request: RequestView
    let expanded: Bool
    let onToggle: () -> Void
    let onOpenItem: (ItemKey) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text("タイムライン").font(.headline)
            ForEach(Array(RequestLabels.timeline(request, expanded: expanded).enumerated()), id: \.offset) { _, e in
                // 紐づいた項目の出来事は、押すとその項目を開く
                if !e.item.isEmpty, let it = request.linkedItems.first(where: { $0.id == e.item }) {
                    Button { onOpenItem(it.key) } label: { row(e).contentShape(Rectangle()) }
                        .buttonStyle(.plain)
                        .textSelection(.disabled)
                } else {
                    row(e)
                }
            }
            if let more = RequestLabels.timelineMore(request, expanded: expanded) {
                Button(more, action: onToggle).buttonStyle(.link)
            }
        }
    }

    private func row(_ e: TimelineEvent) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            dot(e)
            Text(verbatim: RequestLabels.timelineTime(e.at, now: .now))
                .font(.caption.monospacedDigit())
                .foregroundStyle(Tint.muted)
                .frame(minWidth: 46, alignment: .leading)
                .help(JaDate.string(e.at))
            Text(verbatim: RequestLabels.timelineKind(e.kind))
                .font(.caption)
                .foregroundStyle(Tint.muted)
                .frame(minWidth: 48, alignment: .leading)
            // 文が先に幅を取るので、縮まないようにする。縮むと、名前が 1 文字ずつ縦に割れる（app.css の .who の flex: none と同じ）
            if !e.who.isEmpty { Text(verbatim: e.who).fontWeight(.semibold).fixedSize() }
            Text(verbatim: e.text)
                .foregroundStyle(e.warn ? AnyShapeStyle(Tint.ngText) : AnyShapeStyle(.primary))
                .multilineTextAlignment(.leading)
                .layoutPriority(1)
            if !e.ref.isEmpty {
                Text(verbatim: e.ref).font(.caption).foregroundStyle(Tint.muted).lineLimit(1)
            }
        }
    }

    /// 種類の丸（app.css:131-138）。子の出来事は、子の状態で色を変える。
    private func dot(_ e: TimelineEvent) -> some View {
        let (color, filled): (Tint, Bool) = switch (e.warn, e.kind, e.kind == "child" ? e.text : "") {
        case (true, _, _), (_, "child", "error"): (Tint.ngText, true)
        case (_, "item", _): (Tint.priority("P1"), false)
        case (_, "comment", _): (Tint.accent, true)
        case (_, "reply", _): (Tint.accent, false)
        case (_, "answer", _), (_, "child", "working"): (Tint.okText, true)
        case (_, "child", "done"), (_, "child", "idle"): (Tint.priority("P2"), true)
        case (_, "child", "blocked"): (Tint.priority("P1"), true)
        default: (Tint.muted, false)
        }
        return Circle()
            .strokeBorder(color, lineWidth: 2)
            .background(Circle().fill(filled ? AnyShapeStyle(color) : AnyShapeStyle(.clear)))
            .frame(width: 10, height: 10)
    }
}
