import HcqKit
import SwiftUI
import UniformTypeIdentifiers

/// ボードの 1 列。見出し、カード、畳んだ後回し（app.js:1179-1197）。
struct BoardColumnView: View {
    let column: BoardColumnID
    let now: Date
    @Environment(AppEnvironment.self) private var env
    @Environment(KeyRouter.self) private var router
    @State private var dropTargeted = false

    var body: some View {
        if column == .done {
            content
                .frame(maxHeight: .infinity, alignment: .top)
                .contentShape(Rectangle())
                .background(dropTargeted ? AnyShapeStyle(Tint.okBackground) : AnyShapeStyle(.clear))
                .overlay {
                    if env.app.board.dragging != nil {
                        Rectangle()
                            .strokeBorder(Tint.okText, style: StrokeStyle(lineWidth: 2, dash: [6, 4]))
                            .padding(-6)
                            .allowsHitTesting(false)
                    }
                }
                .onDrop(of: [.text], delegate: DoneDrop(router: router, targeted: $dropTargeted))
        } else {
            content
        }
    }

    private var content: some View {
        let board = env.app.board
        let cards = BoardNav.column(board.cards, column, foldOpen: true)
        let shown = cards.filter { !$0.folded }
        let folded = cards.filter(\.folded)
        return VStack(alignment: .leading, spacing: 14) {
            // あなたの番は、依頼の中の項目も 1 件ずつ数える。表示のボタンの件数とそろえる
            head(count: column == .yourTurn ? BoardNav.yourTurnCount(board.cards) : shown.count)
            if column == .done, board.dragging != nil {
                Text("ここに落とすと、依頼を閉じて司令塔に知らせる") // app.js:1187
                    .font(.callout)
                    .foregroundStyle(Tint.okText)
            }
            ForEach(shown, id: \.key) { card($0) }
            if !folded.isEmpty {
                Button { board.toggleFold() } label: {
                    Text(verbatim: BoardLabels.fold(count: folded.count, open: board.foldOpen))
                        .font(.callout)
                        .foregroundStyle(Tint.muted)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                if board.foldOpen { ForEach(folded, id: \.key) { card($0) } }
            }
            if let note = BoardLabels.columnFootnote(column, isEmpty: cards.isEmpty, hiddenDone: board.hiddenDone) {
                Text(verbatim: note)
                    .font(.caption)
                    .foregroundStyle(Tint.muted)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 26)
                    .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Tint.border, style: StrokeStyle(dash: [4, 3])))
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func head(count: Int) -> some View {
        let tone = Tint.column(column)
        return HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 8) {
                    Circle().strokeBorder(tone, lineWidth: 2).frame(width: 9, height: 9)
                    Text(verbatim: BoardLabels.columnTitle(column)).font(.headline)
                }
                Text(verbatim: BoardLabels.columnNote(column)).font(.caption).foregroundStyle(Tint.muted)
            }
            Spacer()
            Text(verbatim: String(count))
                .font(.callout.bold().monospacedDigit())
                .foregroundStyle(tone)
                .padding(.horizontal, 8)
                .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
        }
        .padding(.bottom, 12)
        .overlay(alignment: .bottom) { Rectangle().fill(tone.opacity(0.32)).frame(height: 2) }
    }

    @ViewBuilder
    private func card(_ c: BoardCard) -> some View {
        let board = env.app.board
        let view = CardView(card: c, now: now, selected: c.key == board.selection, dragged: c.key == board.dragging)
        if BoardNav.closable(c) {
            view.onDrag {
                // 見た目は、ドラッグの絵を作り終えてから変える。先に変えると、薄いカードの絵になるため（app.js:1229-1234）
                Task { router.beginDrag(c.key) }
                return NSItemProvider(object: c.title as NSString)
            }
            .id(c.key)
        } else {
            view.id(c.key)
        }
    }
}

/// 完了の列に、依頼のカードを落とすと閉じる（app.js:1152-1170）。
/// 落とせるのは、ボードでドラッグしている依頼だけ。ほかのアプリから文字を落としても、何もしない。
private struct DoneDrop: DropDelegate {
    let router: KeyRouter
    @Binding var targeted: Bool

    func validateDrop(info: DropInfo) -> Bool { router.isDraggingCard }
    func dropEntered(info: DropInfo) { targeted = true }
    func dropExited(info: DropInfo) { targeted = false }
    func dropUpdated(info: DropInfo) -> DropProposal? { DropProposal(operation: router.isDraggingCard ? .move : .forbidden) }

    func performDrop(info: DropInfo) -> Bool {
        targeted = false
        return router.dropOnDone()
    }
}
