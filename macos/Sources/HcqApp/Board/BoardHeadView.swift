import HcqKit
import SwiftUI

/// ボードの詳細の上の欄。カードの列・理由・すること。依頼の中で開いた項目なら、依頼に戻るボタンも出す（app.js:1256-1268）。
struct BoardHeadView: View {
    let card: BoardCard
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let board = env.app.board
        let inRequest = board.openedItem != nil
        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline) {
                if inRequest {
                    link(BoardLabels.backToRequest(card)) { board.escape() }
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }
                Spacer()
                link("閉じる") { board.closeDetail() }
            }
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Tag(BoardLabels.columnTag(card))
                Text(verbatim: card.reason).fixedSize(horizontal: false, vertical: true)
            }
            if let todo = BoardLabels.todo(card) { Text(verbatim: todo).font(.callout) }
            if !inRequest, let hint = BoardLabels.enterHint(card) { KeyHints(hints: [hint]) }
        }
        .padding(.horizontal, 22)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func link(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(verbatim: title).font(.callout).foregroundStyle(Tint.accent).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}
