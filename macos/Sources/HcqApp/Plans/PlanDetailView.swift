import HcqKit
import SwiftUI

/// プランの詳細（app.js:919-941）。読むだけで、TODO の印は画面からは付けない（設計 8.2）。
/// 呼ぶ側は `.id(md のパス)` を付ける。プランが替わったら、スクロールの位置を初めに戻すため。
struct PlanDetailView: View {
    let plan: PlanView

    var body: some View {
        let p = plan
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                Text("\(Text(verbatim: p.org).bold())\(Text(verbatim: " · \(PlanLabels.place(p, showOrg: false))\(p.registered ? " · 登録したプラン" : "")"))")
                    .font(.callout)
                    .foregroundStyle(Tint.muted)
                Text(verbatim: p.name).font(.title2.bold())
                if !p.state.isEmpty { Text(verbatim: "状態: \(p.state)") }
                if p.missing { WarningText("ファイルが見つからない（登録は残っている。hcq plan rm で外す）") }
                if !p.error.isEmpty { WarningText("読めない: \(p.error)") }
                if p.hasTodo {
                    Text("\(Text(verbatim: RequestLabels.bar(done: p.done, total: p.total)).monospaced())\(Text(verbatim: PlanLabels.tooManyNote(p)))")
                    ForEach(Array(p.todos.enumerated()), id: \.offset) { _, t in todo(t) }
                } else if !p.missing, p.error.isEmpty {
                    Text(verbatim: "## TODO 節が無い").font(.callout).foregroundStyle(Tint.muted)
                }
                Text(verbatim: p.path).font(.system(.callout, design: .monospaced))
                Text("y パスをコピー · TODO は md を直す（実装した子が [x] にする）") // app.js:940
                    .font(.callout)
                    .foregroundStyle(Tint.muted)
            }
            .textSelection(.enabled)
            .padding(.horizontal, 22)
            .padding(.vertical, 16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func todo(_ t: PlanTodo) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: t.done ? "checkmark.square" : "square")
                .foregroundStyle(Tint.muted)
                .accessibilityLabel(t.done ? "済み" : "まだ")
            Text(verbatim: t.text)
                .strikethrough(t.done)
                .foregroundStyle(t.done ? AnyShapeStyle(Tint.muted) : AnyShapeStyle(.primary))
        }
    }
}
