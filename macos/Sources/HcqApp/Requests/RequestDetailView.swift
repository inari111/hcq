import HcqKit
import SwiftUI

/// 依頼の詳細（app.js:729-789、設計 8.2）。並びは Web 版と同じ。ボードで開いた依頼でも使う。
/// 呼ぶ側は `.id(依頼の key)` を付ける。依頼が替わったら、スクロールの位置を初めに戻すため。
struct RequestDetailView: View {
    let request: RequestView
    /// 状態の印の代わりに出す印。ボードは、カードの列の印を渡す
    var columnTag: (text: String, style: TagStyle)?
    let onOpenItem: (ItemKey) -> Void
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let r = request
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                Text("\(Text(verbatim: r.org).bold())\(Text(verbatim: " · 依頼 \(r.id) · \(JaDate.string(r.createdAt)) から"))")
                    .font(.callout)
                    .foregroundStyle(Tint.muted)
                Text(verbatim: r.title).font(.title2.bold())
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Tag(columnTag ?? RequestLabels.viewTag(r))
                    Text(verbatim: "記録した状態: \(r.state)（\(JaDate.string(r.updatedAt)) に更新）")
                }
                if !r.summary.isEmpty { Text(verbatim: r.summary) }
                if let note = RequestLabels.closeNote(r) {
                    if RequestLabels.closeNoteWarns(r) { WarningText(note) } else { mutedText(note) }
                }
                children
                linkedItems
                plan
                notes
                KeyHints(hints: RequestLabels.keyHints(r))
                if !r.timeline.isEmpty {
                    TimelineView(request: r, expanded: env.app.requests.timelineExpanded.contains(r.key),
                                 onToggle: { env.app.requests.toggleTimeline(r.key) }, onOpenItem: onOpenItem)
                }
            }
            .textSelection(.enabled)
            .padding(.horizontal, 22)
            .padding(.vertical, 16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func mutedText(_ s: String) -> some View {
        Text(verbatim: s).font(.callout).foregroundStyle(Tint.muted)
    }

    /// 子（app.js:744-754）。読めなかったときは、理由だけを出す。
    @ViewBuilder
    private var children: some View {
        Text("子").font(.headline)
        if let note = RequestLabels.childrenNote(request) { mutedText(note) }
        if request.childrenError.isEmpty {
            ForEach(Array(request.children.enumerated()), id: \.offset) { _, c in
                Text(verbatim: "• \(RequestLabels.childLine(c))")
            }
        }
    }

    /// 紐づいた項目。押すと、その項目を開く（app.js:756-765）。
    @ViewBuilder
    private var linkedItems: some View {
        Text("キュー").font(.headline)
        if request.linkedItems.isEmpty { mutedText("なし") }
        ForEach(request.linkedItems, id: \.key) { it in
            Button { onOpenItem(it.key) } label: {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(verbatim: it.priority).bold().foregroundStyle(Tint.priority(it.priority))
                    Text(verbatim: it.title).multilineTextAlignment(.leading)
                    Tag(RequestLabels.linkedItemTag(it))
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            // 文字を選べるようにすると、文字の上のクリックがボタンに届かない
            .textSelection(.disabled)
        }
    }

    /// プランの進み具合（app.js:767-773）。
    @ViewBuilder
    private var plan: some View {
        if !request.plan.isEmpty {
            Text("プラン").font(.headline)
            if let p = request.planProgress {
                if p.missing {
                    mutedText("見つからない: \(request.plan)")
                } else {
                    let next = p.next.isEmpty ? "" : "  次: \(p.next)"
                    Text("\(Text(verbatim: "\(p.name)  "))\(Text(verbatim: RequestLabels.bar(done: p.done, total: p.total)).monospaced())\(Text(verbatim: next))")
                }
            } else {
                Text(verbatim: request.plan).font(.system(.callout, design: .monospaced))
            }
        }
    }

    /// メモ（app.js:776-781）。
    @ViewBuilder
    private var notes: some View {
        if !request.notes.isEmpty {
            Text("メモ").font(.headline)
            ForEach(Array(request.notes.enumerated()), id: \.offset) { _, n in
                Text("\(Text(verbatim: JaDate.string(n.at)).font(.caption).foregroundStyle(Tint.muted))  \(Text(verbatim: n.text))")
            }
        }
    }
}
