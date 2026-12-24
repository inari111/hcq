import HcqKit
import SwiftUI

/// ボードの表示。4 つの列を横に並べ、カードを開いたときだけ、右に詳細を出す（app.js:990-999、app.css の main.board-view）。
struct BoardView: View {
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let board = env.app.board
        GeometryReader { geometry in
            // 詳細を開け閉めしても、列の側のスクロールの位置を保つ。そのため、列の側は条件の外に置く
            HStack(spacing: 0) {
                BoardColumns()
                    .frame(maxWidth: .infinity)
                if board.open, let card = board.selected {
                    Divider()
                    BoardDetailView(card: card)
                        .frame(width: max(340, geometry.size.width * 0.36))
                }
            }
        }
    }
}

/// 4 つの列。
private struct BoardColumns: View {
    /// 選んだカードが見えるように動かすのは、これが変わったときだけ。読み直しだけでは動かさない（app.js:240-250、設計 8.7）。
    private struct RevealKey: Equatable {
        let org: String?
        let selection: String?
        let foldOpen: Bool
        let open: Bool
    }

    @Environment(AppEnvironment.self) private var env
    @State private var revealed: RevealKey?

    private static let spacing: CGFloat = 19
    private static let padding: CGFloat = 22
    private static let minColumnWidth: CGFloat = 210

    var body: some View {
        let board = env.app.board
        let key = RevealKey(org: env.app.org, selection: board.selection, foldOpen: board.foldOpen, open: board.open)
        Group {
            if let error = board.loadError {
                message(error)
            } else if !board.loaded {
                message("読み込み中…") // app.js:1177
            } else {
                GeometryReader { geometry in
                    ScrollViewReader { proxy in
                        ScrollView([.horizontal, .vertical]) {
                            columns(board, in: geometry.size)
                        }
                        .onChange(of: key, initial: true) { reveal(key, proxy) }
                        .onChange(of: board.cards.map(\.key)) { reveal(key, proxy) }
                    }
                }
            }
        }
        .background(Tint.card)
    }

    private func columns(_ board: BoardModel, in size: CGSize) -> some View {
        let ids = BoardColumnID.allCases
        let free = size.width - Self.padding * 2 - Self.spacing * CGFloat(ids.count - 1)
        let width = max(Self.minColumnWidth, free / CGFloat(ids.count))
        // 「N 分前」を読み直しのたびに進めるため、今の時刻をここで読んで渡す。カードの中で読むと、中身が同じカードは描き直されない
        let now = Date.now
        return HStack(alignment: .top, spacing: Self.spacing) {
            ForEach(ids, id: \.self) { col in
                BoardColumnView(column: col, now: now)
                    .frame(width: width)
                    .frame(maxHeight: .infinity, alignment: .top)
            }
        }
        .padding(Self.padding)
        // 列の高さを、いちばん長い列か画面の下までそろえる。短い完了の列でも、広い範囲に落とせるようにするため
        .frame(minHeight: size.height, alignment: .top)
        .fixedSize(horizontal: false, vertical: true)
    }

    private func reveal(_ key: RevealKey, _ proxy: ScrollViewProxy) {
        guard key != revealed, let sel = key.selection, env.app.board.cards.contains(where: { $0.key == sel }) else { return }
        revealed = key
        // 詳細を開け閉めすると列の幅とカードの高さが変わるので、並べ直したあとに動かす
        Task { proxy.scrollTo(sel) }
    }

    private func message(_ text: String) -> some View {
        Text(verbatim: text)
            .foregroundStyle(Tint.muted)
            .padding(16)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// ボードの右の詳細。上の欄の下に、項目・依頼・そのほかのカードの詳細を出す（app.js:1244-1254）。
private struct BoardDetailView: View {
    let card: BoardCard
    @Environment(AppEnvironment.self) private var env

    var body: some View {
        let app = env.app
        VStack(spacing: 0) {
            BoardHeadView(card: card)
            Divider()
            if app.board.shownItem != nil {
                if app.shownDetail != nil {
                    ItemDetailView()
                } else {
                    Text("読み込み中…") // app.js:1250
                        .foregroundStyle(Tint.muted)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else if let request = app.board.shownRequest {
                RequestDetailView(request: request, columnTag: BoardLabels.columnTag(card)) { app.board.openItem($0) }
                    .id(request.key)
            } else {
                ChildDetailView(card: card)
            }
        }
        .frame(maxHeight: .infinity, alignment: .top)
    }
}
