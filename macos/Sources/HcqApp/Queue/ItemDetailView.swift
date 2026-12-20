import HcqKit
import SwiftUI

/// 項目の詳細（app.js:257-347、設計 8.2）。並びは Web 版と同じ。
/// 本文・summary・やり取りは、Markdown として描かず文字のまま出し、選んでコピーできるようにする（設計 8.2）。
struct ItemDetailView: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let queue = env.app.queue
        if let detail = queue.detail {
            VStack(spacing: 0) {
                ScrollView {
                    DetailContent(detail: detail, api: queue.api)
                        .padding(.horizontal, 22)
                        .padding(.vertical, 16)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                // コメント欄は詳細の下に固定する。詳細が長くても、開いた時点で見えるようにする（app.css:78-81）
                if detail.status == "open" {
                    Divider()
                    CommentBox(detail: detail)
                }
            }
            // 項目が替わったら、スクロールの位置とコメント欄を作り直す。同じ項目なら作り直さない（設計 8.5）
            .id(detail.key)
        } else {
            Text("項目を選んでください") // app.js:268
                .foregroundStyle(Tint.muted)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

private struct DetailContent: View {
    let detail: ItemDetail
    let api: (any HcqAPI)?

    var body: some View {
        let it = detail.item
        VStack(alignment: .leading, spacing: 10) {
            meta(it)
            Text(verbatim: it.title).font(.title2.bold())
            if !it.summary.isEmpty { Text(verbatim: it.summary) }
            if let a = it.answer { answer(a) }
            deliveryNote(it)
            if !it.thread.isEmpty { thread(it) }
            if !it.options.isEmpty { options(it) }
            if !it.copy.isEmpty { copyBlock(it.copy) }
            if !detail.body.isEmpty { Text(verbatim: detail.body).padding(12).frame(maxWidth: .infinity, alignment: .leading).card() }
            if !it.evidence.isEmpty { evidence(it) }
            if !it.links.isEmpty { links(it.links) }
            keyHints()
        }
        .textSelection(.enabled)
    }

    /// 優先度 org · 種類 · 領域 · from · 日時（app.js:269-270）。
    private func meta(_ it: Item) -> some View {
        let rest = " · \(it.type) · \(it.area) · from \(it.from.isEmpty ? "（なし）" : it.from) · \(JaDate.string(it.createdAt))"
        return Text("\(Text(verbatim: it.priority).bold().foregroundStyle(Tint.priority(it.priority))) \(Text(verbatim: it.org).bold())\(Text(verbatim: rest))")
            .font(.callout)
            .foregroundStyle(Tint.muted)
    }

    /// 回答: action choice — comment（via 日時）（app.js:274-277）。
    private func answer(_ a: ItemAnswer) -> some View {
        let choice = a.choice.isEmpty ? "" : " " + a.choice
        let comment = a.comment.isEmpty ? "" : " — " + a.comment
        return Text(verbatim: "回答: \(a.action)\(choice)\(comment)（\(a.via) \(JaDate.string(a.at))）")
            .foregroundStyle(Tint.okText)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Tint.okBackground, in: RoundedRectangle(cornerRadius: 8))
    }

    /// 届けの注記（app.js:172-177）。未配達と未読は赤い地、知らせる前は薄い字。
    @ViewBuilder
    private func deliveryNote(_ it: Item) -> some View {
        if let note = ItemLabels.deliveryNote(it) {
            if it.delivery?.state == "undelivered" || it.notice == "unread" {
                Text(verbatim: note)
                    .foregroundStyle(Tint.ngText)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Tint.ngBackground, in: RoundedRectangle(cornerRadius: 8))
            } else {
                Text(verbatim: note).font(.callout).foregroundStyle(Tint.muted)
            }
        }
    }

    /// やり取り（app.js:279-290）。
    private func thread(_ it: Item) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("やり取り").font(.headline)
            ForEach(Array(it.thread.enumerated()), id: \.offset) { _, e in
                let who = e.role == "agent" ? (e.from.isEmpty ? (it.from.isEmpty ? "AI" : it.from) : e.from) : "あなた"
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: "\(who) · \(JaDate.string(e.at))\(ItemLabels.changedNames(e.changed))")
                        .font(.caption)
                        .foregroundStyle(Tint.muted)
                    Text(verbatim: e.text)
                }
            }
            if it.turn == "agent" {
                Text("AI 対応中（返事を待っている）").font(.callout).foregroundStyle(Tint.muted)
            }
        }
        .padding(.leading, 10)
        .overlay(alignment: .leading) { Rectangle().fill(Tint.border).frame(width: 3) }
    }

    /// 選択肢。番号は 1〜9 のキー（app.js:292-299）。
    private func options(_ it: Item) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(Array(it.options.enumerated()), id: \.offset) { i, o in
                let recommended = o.recommended ? "（推奨）" : ""
                let prediction: String = {
                    guard let p = it.brainPrediction, p.choice == o.key else { return "" }
                    return "（brain 予測\(p.why.isEmpty ? "" : ": " + p.why)）"
                }()
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Kbd(String(i + 1))
                    Text(verbatim: "\(o.key): \(o.label)\(recommended)\(prediction)")
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(o.recommended ? AnyShapeStyle(Tint.accentSoft) : AnyShapeStyle(.clear), in: RoundedRectangle(cornerRadius: 8))
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(o.recommended ? AnyShapeStyle(Tint.accent) : AnyShapeStyle(Tint.border)))
            }
        }
    }

    /// コマンド・文案（app.js:301）。
    private func copyBlock(_ text: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("コマンド・文案（y でコピー）").font(.headline)
            Text(verbatim: text)
                .font(.system(.body, design: .monospaced))
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .card()
        }
    }

    /// 証跡（app.js:304-313）。
    private func evidence(_ it: Item) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("証跡").font(.headline)
            ForEach(it.evidence, id: \.self) { name in
                EvidenceView(name: name, url: api?.evidenceURL(it.key, name: name))
            }
        }
    }

    /// リンク。http と https で始まるものだけ押せる。ほかは文字のまま出す（app.js:315-322）。
    private func links(_ links: [String]) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("リンク").font(.headline)
            ForEach(Array(links.enumerated()), id: \.offset) { _, l in
                if l.hasPrefix("http://") || l.hasPrefix("https://"), let url = URL(string: l) {
                    Link(destination: url) { Text(verbatim: l) }
                } else {
                    Text(verbatim: l)
                }
            }
        }
    }

    /// 使えるキーの案内。回答済みの項目では出さない（app.js:325-330）。
    private func keyHints() -> some View {
        HStack(spacing: 14) {
            ForEach(ItemLabels.keyHints(detail), id: \.self) { hint in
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

private extension View {
    /// 本文とコマンドの地（app.css:68 の .body）。
    func card() -> some View {
        background(Tint.card, in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Tint.border))
    }
}
