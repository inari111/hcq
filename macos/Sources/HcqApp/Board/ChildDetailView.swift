import HcqKit
import SwiftUI

/// 子と、待ち受けが動いていない org のカードの短い詳細（app.js:1287-1298）。
struct ChildDetailView: View {
    let card: BoardCard

    var body: some View {
        let kind = BoardLabels.kind(card).map { " · \($0)" } ?? ""
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                Text("\(Text(verbatim: card.org).bold())\(Text(verbatim: kind))")
                    .font(.callout)
                    .foregroundStyle(Tint.muted)
                Text(verbatim: card.title).font(.title2.bold())
                ForEach(Array(BoardLabels.otherDetail(card, now: .now).enumerated()), id: \.offset) { _, line in
                    Text(verbatim: line)
                }
            }
            .textSelection(.enabled)
            .padding(.horizontal, 22)
            .padding(.vertical, 16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}
